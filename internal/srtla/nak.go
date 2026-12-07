package srtla

// Reordering across links and the "loss reports" it causes.
//
// The links of a bonded sender have different delays: a cellular link is
// often 30-150 ms slower than WiFi. Packets sent over the slow link therefore
// arrive after packets with higher sequence numbers that took the fast link.
// The SRT server sees a gap and reports the "missing" packets in a NAK at
// once, although they are only a few milliseconds late.
//
// Senders like Moblin and BELABOX lower the score of the link a NAKed packet
// was sent on. Every one of these false reports therefore punishes the slow
// link, which ends up carrying almost nothing, and the sender retransmits
// packets that were never lost.
//
// To prevent that, NAKs from the SRT server are held back for as long as the
// links are apart (measured continuously), and every packet that arrived in
// the meantime is removed from the report. Only packets that are really
// missing reach the sender.

import (
	"encoding/binary"
	"math"
	"net/netip"
	"sync/atomic"
	"time"
)

const (
	ringBits = 15
	ringSize = 1 << ringBits
	ringMask = ringSize - 1

	seqMask = 0x7fffffff

	holdMin     = 20 * time.Millisecond
	holdMax     = 400 * time.Millisecond
	holdDefault = 60 * time.Millisecond // until the link delays are known
	holdMargin  = 15 * time.Millisecond
)

// seqRing remembers which SRT data packets passed through recently.
type seqRing struct {
	slots [ringSize]atomic.Uint32
}

func (r *seqRing) add(seq uint32) {
	r.slots[seq&ringMask].Store(seq | 1<<31)
}

func (r *seqRing) has(seq uint32) bool {
	return r.slots[seq&ringMask].Load() == seq|1<<31
}

func seqNext(s uint32) uint32 { return (s + 1) & seqMask }

// seqDiff returns a-b in sequence space (positive if a is newer).
func seqDiff(a, b uint32) int32 {
	d := (a - b) & seqMask
	if d > seqMask/2 {
		return int32(d) - int32(seqMask) - 1
	}
	return int32(d)
}

// filterNAK removes all sequence numbers for which received returns true from
// an SRT NAK packet. It returns nil if nothing is left. kept and removed
// count the sequence numbers.
func filterNAK(p []byte, received func(uint32) bool) (out []byte, kept, removed int) {
	if len(p) < srtHeaderLen+4 {
		return p, 0, 0
	}
	type rng struct{ from, to uint32 }
	var in []rng
	cif := p[srtHeaderLen:]
	for i := 0; i+4 <= len(cif); i += 4 {
		w := binary.BigEndian.Uint32(cif[i:])
		if w&(1<<31) != 0 && i+8 <= len(cif) {
			in = append(in, rng{w & seqMask, binary.BigEndian.Uint32(cif[i+4:]) & seqMask})
			i += 4
		} else {
			in = append(in, rng{w & seqMask, w & seqMask})
		}
	}

	var outR []rng
	for _, r := range in {
		n := seqDiff(r.to, r.from)
		if n < 0 || n > 4096 {
			// implausible or huge range: pass it on unchanged
			outR = append(outR, r)
			kept += int(max(n, 0)) + 1
			continue
		}
		runOpen := false
		var cur rng
		for s, i := r.from, int32(0); i <= n; s, i = seqNext(s), i+1 {
			if received(s) {
				removed++
				if runOpen {
					outR = append(outR, cur)
					runOpen = false
				}
				continue
			}
			kept++
			if runOpen {
				cur.to = s
			} else {
				cur, runOpen = rng{s, s}, true
			}
		}
		if runOpen {
			outR = append(outR, cur)
		}
	}
	if len(outR) == 0 {
		return nil, 0, removed
	}
	if removed == 0 {
		return p, kept, 0
	}

	out = make([]byte, srtHeaderLen, srtHeaderLen+8*len(outR))
	copy(out, p[:srtHeaderLen])
	for _, r := range outR {
		if r.from == r.to {
			out = binary.BigEndian.AppendUint32(out, r.from)
		} else {
			out = binary.BigEndian.AppendUint32(out, r.from|1<<31)
			out = binary.BigEndian.AppendUint32(out, r.to)
		}
	}
	return out, kept, removed
}

type heldNAK struct {
	due time.Time
	pkt []byte
}

// nakReleaser sends held NAKs once they are due, minus everything that
// arrived in the meantime.
func (r *Receiver) nakReleaser(g *group) {
	var targets []netip.AddrPort
	for {
		var h heldNAK
		select {
		case <-g.done:
			return
		case h = <-g.naks:
		}
		if d := time.Until(h.due); d > 0 {
			select {
			case <-g.done:
				return
			case <-time.After(d):
			}
		}
		out, kept, removed := filterNAK(h.pkt, g.recv.has)
		g.nakKept.Add(uint64(kept))
		g.nakRemoved.Add(uint64(removed))
		if out == nil {
			continue
		}
		targets = targets[:0]
		r.mu.Lock()
		for a := range g.links {
			targets = append(targets, a)
		}
		r.mu.Unlock()
		for _, a := range targets {
			r.send(out, a)
		}
	}
}

// holdTime returns how long NAKs are held for a group.
func (r *Receiver) holdTime(g *group) time.Duration {
	switch {
	case r.cfg.NAKHold < 0:
		return 0
	case r.cfg.NAKHold > 0:
		return r.cfg.NAKHold
	}
	if us := g.autoHoldUs.Load(); us > 0 {
		return time.Duration(us) * time.Microsecond
	}
	return holdDefault
}

// trackDelay updates the link's transit time estimate from an SRT data
// packet. The SRT timestamp is the sender's clock, so the absolute value
// includes an unknown clock offset; only the difference between the links of
// a group matters.
func (g *group) trackDelay(l *link, pkt []byte, nowUs uint32) {
	if len(pkt) < srtHeaderLen || pkt[4]&0x04 != 0 {
		return // retransmissions keep their original timestamp
	}
	d := nowUs - binary.BigEndian.Uint32(pkt[8:12])
	if !g.baseSet {
		g.base, g.baseSet = d, true
	}
	rel := float64(int32(d - g.base))
	if l.samples == 0 {
		l.delay = rel
	} else {
		dev := math.Abs(rel - l.delay)
		l.delay += (rel - l.delay) / 16
		l.jitter += (dev - l.jitter) / 16
	}
	l.samples++
	l.delayUs.Store(int64(l.delay))
	l.jitterUs.Store(int64(l.jitter))
}

// updateHold recalculates the automatic hold time from the links' delays.
// Caller holds Receiver.mu.
func (g *group) updateHold(now time.Time) {
	minD, maxD := math.Inf(1), math.Inf(-1)
	active := 0
	for _, l := range g.links {
		ld := l.lastData.Load()
		if ld == 0 || now.Sub(time.Unix(0, ld)) > 3*time.Second {
			continue
		}
		active++
		d := float64(l.delayUs.Load())
		minD = math.Min(minD, d)
		maxD = math.Max(maxD, d+3*float64(l.jitterUs.Load()))
	}
	if active == 0 {
		return
	}
	hold := time.Duration(maxD-minD)*time.Microsecond + holdMargin
	hold = min(max(hold, holdMin), holdMax)
	g.autoHoldUs.Store(hold.Microseconds())
	g.minDelayUs.Store(int64(minD))
}

// countMissing counts packets that never arrived, not even as a
// retransmission. Packets are checked once they are older than 8 seconds,
// which is longer than any sensible SRT latency. Caller holds Receiver.mu.
func (g *group) countMissing() {
	if !g.haveSeq.Load() {
		return
	}
	newest := g.maxSeq.Load()
	// look at packets about 6 seconds old (by packet rate), but never so old
	// that their ring slot could already be reused
	age := min(max(uint32(g.pps*6), 500), ringSize/2)
	if !g.checkedSet {
		// start with the packets arriving from now on; older sequence
		// numbers may predate the stream
		g.checked = newest
		g.checkedSet = true
		return
	}
	limit := (newest - age) & seqMask
	n := 0
	for s := seqNext(g.checked); seqDiff(limit, s) >= 0 && n < ringSize/2; s = seqNext(s) {
		if !g.recv.has(s) {
			g.missing.Add(1)
		}
		g.checked = s
		n++
	}
}
