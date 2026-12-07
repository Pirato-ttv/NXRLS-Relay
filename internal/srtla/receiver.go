package srtla

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Config configures a Receiver.
type Config struct {
	// ListenAddr is the UDP address the senders connect to, e.g. ":5000".
	ListenAddr string
	// SRTAddr is the SRT server that receives the merged stream, e.g. "127.0.0.1:4001".
	SRTAddr string

	MaxGroups        int           // default 200
	MaxLinksPerGroup int           // default 16
	LinkTimeout      time.Duration // default 10s without any packet
	GroupTimeout     time.Duration // default 10s without any link

	// NAKHold controls how long loss reports of the SRT server are held
	// back to filter out packets that were only late (see nak.go):
	// 0 = automatic from the measured link delays, >0 = fixed, <0 = off.
	NAKHold time.Duration

	Logger *slog.Logger
}

func (c *Config) defaults() {
	if c.MaxGroups <= 0 {
		c.MaxGroups = 200
	}
	if c.MaxLinksPerGroup <= 0 {
		c.MaxLinksPerGroup = 16
	}
	if c.LinkTimeout <= 0 {
		c.LinkTimeout = 10 * time.Second
	}
	if c.GroupTimeout <= 0 {
		c.GroupTimeout = 10 * time.Second
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
}

// Receiver is an SRTLA receiver.
type Receiver struct {
	cfg     Config
	conn    *net.UDPConn
	srtAddr *net.UDPAddr
	log     *slog.Logger

	mu     sync.Mutex
	groups map[[IDLen]byte]*group
	links  map[netip.AddrPort]*link

	epoch time.Time
}

type group struct {
	id      [IDLen]byte
	created time.Time

	// guarded by Receiver.mu
	links    map[netip.AddrPort]*link
	last     netip.AddrPort // link that delivered the most recent packet
	emptyAt  time.Time      // when the group lost its last link
	srt      *net.UDPConn   // towards the SRT server, opened on first data
	srtPort  uint16
	closed   bool
	srtBytes atomic.Uint64

	done chan struct{}
	naks chan heldNAK
	recv seqRing

	// written by the read loop only
	base       uint32
	baseSet    bool
	maxSeq     atomic.Uint32
	haveSeq    atomic.Bool
	dataPkts   atomic.Uint64
	autoHoldUs atomic.Int64
	minDelayUs atomic.Int64
	nakKept    atomic.Uint64
	nakRemoved atomic.Uint64
	missing    atomic.Uint64

	// guarded by Receiver.mu (sweep)
	checked    uint32
	checkedSet bool
	prevPkts   uint64
	pps        float64
}

type link struct {
	addr    netip.AddrPort
	g       *group
	created time.Time

	lastSeen atomic.Int64 // unix nano
	bytes    atomic.Uint64
	packets  atomic.Uint64

	// only touched by the read loop
	ackSeqs []uint32
	samples int
	delay   float64 // µs, relative within the group
	jitter  float64

	lastData atomic.Int64 // unix nano of the last SRT data packet
	delayUs  atomic.Int64
	jitterUs atomic.Int64

	// stats sampling, guarded by Receiver.mu
	prevBytes uint64
	kbps      float64
}

// New creates a Receiver. Call Run to start it.
func New(cfg Config) (*Receiver, error) {
	cfg.defaults()
	srtAddr, err := net.ResolveUDPAddr("udp", cfg.SRTAddr)
	if err != nil {
		return nil, err
	}
	laddr, err := net.ResolveUDPAddr("udp", cfg.ListenAddr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetReadBuffer(8 << 20)
	_ = conn.SetWriteBuffer(8 << 20)
	return &Receiver{
		cfg:     cfg,
		conn:    conn,
		srtAddr: srtAddr,
		log:     cfg.Logger.With("component", "srtla"),
		groups:  make(map[[IDLen]byte]*group),
		links:   make(map[netip.AddrPort]*link),
		epoch:   time.Now(),
	}, nil
}

// Addr returns the local listening address.
func (r *Receiver) Addr() net.Addr { return r.conn.LocalAddr() }

// Run processes packets until ctx is cancelled.
func (r *Receiver) Run(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		r.conn.Close()
	}()
	go r.housekeeping(ctx)

	r.log.Info("SRTla receiver listening", "addr", r.conn.LocalAddr().String(), "srt", r.srtAddr.String())
	buf := make([]byte, 2048)
	for {
		n, addr, err := r.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				r.shutdown()
				return nil
			}
			r.log.Warn("read failed", "err", err)
			continue
		}
		r.handle(buf[:n], unmap(addr))
	}
}

func unmap(a netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
}

func (r *Receiver) send(b []byte, to netip.AddrPort) {
	if _, err := r.conn.WriteToUDPAddrPort(b, to); err != nil {
		r.log.Debug("send failed", "to", to.String(), "err", err)
	}
}

func (r *Receiver) handle(b []byte, from netip.AddrPort) {
	t := pktType(b)
	switch {
	case t == typeReg1:
		r.handleReg1(b, from)
		return
	case t == typeReg2:
		r.handleReg2(b, from)
		return
	}

	r.mu.Lock()
	l := r.links[from]
	r.mu.Unlock()
	if l == nil {
		// Unknown sender. Ignore it; a sender that lost its registration
		// notices the missing keepalive answers and registers again.
		return
	}
	now := time.Now()
	l.lastSeen.Store(now.UnixNano())
	l.bytes.Add(uint64(len(b)))
	l.packets.Add(1)

	if t == typeKeepalive {
		r.send(b, from) // echo, the sender measures the link with it
		return
	}
	if isSRTLAControl(t) {
		return // unknown SRTLA extension, never forward to SRT
	}

	g := l.g
	if isSRTData(b) {
		seq := binary.BigEndian.Uint32(b)
		g.recv.add(seq)
		g.dataPkts.Add(1)
		if !g.haveSeq.Load() || seqDiff(seq, g.maxSeq.Load()) > 0 {
			g.maxSeq.Store(seq)
			g.haveSeq.Store(true)
		}
		l.lastData.Store(now.UnixNano())
		g.trackDelay(l, b, uint32(now.Sub(r.epoch).Microseconds()))

		l.ackSeqs = append(l.ackSeqs, seq)
		if len(l.ackSeqs) >= ackEvery {
			r.send(makeAck(l.ackSeqs), from)
			l.ackSeqs = l.ackSeqs[:0]
		}
	}

	r.mu.Lock()
	if g.closed {
		r.mu.Unlock()
		return
	}
	g.last = from
	srt := g.srt
	if srt == nil {
		var err error
		srt, err = r.openSRT(g)
		if err != nil {
			r.mu.Unlock()
			r.log.Error("cannot reach SRT server", "err", err)
			return
		}
	}
	r.mu.Unlock()

	if _, err := srt.Write(b); err != nil {
		r.log.Debug("forward to SRT failed", "err", err)
	}
}

// openSRT opens the group's socket towards the SRT server. Caller holds r.mu.
func (r *Receiver) openSRT(g *group) (*net.UDPConn, error) {
	c, err := net.DialUDP("udp", nil, r.srtAddr)
	if err != nil {
		return nil, err
	}
	_ = c.SetReadBuffer(4 << 20)
	_ = c.SetWriteBuffer(4 << 20)
	g.srt = c
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		g.srtPort = uint16(a.Port)
	}
	go r.srtReader(g, c)
	go r.nakReleaser(g)
	return c, nil
}

// srtReader returns the SRT server's packets to the sender. ACKs and NAKs go
// out over every link, so the sender gets the feedback it needs to balance
// the links even when some of them are lossy; everything else takes the link
// that was active most recently.
func (r *Receiver) srtReader(g *group, c *net.UDPConn) {
	buf := make([]byte, 2048)
	var targets []netip.AddrPort
	for {
		n, err := c.Read(buf)
		if err != nil {
			r.mu.Lock()
			closed := g.closed
			r.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return
			}
			// e.g. ICMP port unreachable while the SRT server restarts
			time.Sleep(50 * time.Millisecond)
			continue
		}
		b := buf[:n]
		g.srtBytes.Add(uint64(n))
		t := pktType(b)

		if t == srtCtrlNAK {
			if hold := r.holdTime(g); hold > 0 {
				select {
				case g.naks <- heldNAK{due: time.Now().Add(hold), pkt: append([]byte(nil), b...)}:
					continue
				default: // queue full: send right away
				}
			}
		}

		targets = targets[:0]
		r.mu.Lock()
		if t == srtCtrlACK || t == srtCtrlNAK {
			for a := range g.links {
				targets = append(targets, a)
			}
		} else if g.last.IsValid() {
			targets = append(targets, g.last)
		}
		r.mu.Unlock()
		for _, a := range targets {
			r.send(b, a)
		}
	}
}

func (r *Receiver) handleReg1(b []byte, from netip.AddrPort) {
	if len(b) != 2+IDLen {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, taken := r.links[from]; taken {
		r.send(makeCtrl(typeRegErr), from)
		return
	}
	if len(r.groups) >= r.cfg.MaxGroups {
		r.log.Warn("group limit reached, refusing sender", "from", from.String())
		r.send(makeCtrl(typeRegErr), from)
		return
	}

	g := &group{
		created: time.Now(),
		links:   make(map[netip.AddrPort]*link),
		done:    make(chan struct{}),
		naks:    make(chan heldNAK, 1024),
	}
	g.emptyAt = g.created
	// first half chosen by the sender, second half by us
	copy(g.id[:IDLen/2], b[2:2+IDLen/2])
	if _, err := rand.Read(g.id[IDLen/2:]); err != nil {
		r.send(makeCtrl(typeRegErr), from)
		return
	}
	if _, dup := r.groups[g.id]; dup {
		r.send(makeCtrl(typeRegErr), from)
		return
	}
	r.groups[g.id] = g
	r.log.Info("group created", "group", shortID(&g.id), "from", from.String())
	r.send(makeReg2(&g.id), from)
}

func (r *Receiver) handleReg2(b []byte, from netip.AddrPort) {
	if len(b) != 2+IDLen {
		return
	}
	var id [IDLen]byte
	copy(id[:], b[2:])

	r.mu.Lock()
	defer r.mu.Unlock()

	g := r.groups[id]
	if g == nil {
		r.send(makeCtrl(typeRegNGP), from)
		return
	}
	if l, ok := r.links[from]; ok {
		if l.g == g {
			l.lastSeen.Store(time.Now().UnixNano())
			r.send(makeCtrl(typeReg3), from) // repeated registration
		} else {
			r.send(makeCtrl(typeRegErr), from)
		}
		return
	}
	if len(g.links) >= r.cfg.MaxLinksPerGroup {
		r.send(makeCtrl(typeRegErr), from)
		return
	}
	l := &link{addr: from, g: g, created: time.Now(), ackSeqs: make([]uint32, 0, ackEvery)}
	l.lastSeen.Store(l.created.UnixNano())
	g.links[from] = l
	r.links[from] = l
	if !g.last.IsValid() {
		g.last = from
	}
	r.log.Info("link added", "group", shortID(&g.id), "link", from.String(), "links", len(g.links))
	r.send(makeCtrl(typeReg3), from)
}

func (r *Receiver) housekeeping(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			r.sweep(now)
		}
	}
}

func (r *Receiver) sweep(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, g := range r.groups {
		for a, l := range g.links {
			// throughput per link, sampled once per second
			cur := l.bytes.Load()
			l.kbps = float64(cur-l.prevBytes) * 8 / 1000
			l.prevBytes = cur

			if now.Sub(time.Unix(0, l.lastSeen.Load())) > r.cfg.LinkTimeout {
				delete(g.links, a)
				delete(r.links, a)
				if g.last == a {
					g.last = netip.AddrPort{}
					for other := range g.links {
						g.last = other
						break
					}
				}
				if len(g.links) == 0 {
					g.emptyAt = now
				}
				r.log.Info("link timed out", "group", shortID(&g.id), "link", a.String(), "links", len(g.links))
			}
		}
		cur := g.dataPkts.Load()
		g.pps = 0.7*g.pps + 0.3*float64(cur-g.prevPkts)
		g.prevPkts = cur
		g.updateHold(now)
		g.countMissing()

		if len(g.links) == 0 && now.Sub(g.emptyAt) > r.cfg.GroupTimeout {
			r.closeGroup(g)
			r.log.Info("group removed", "group", shortID(&g.id))
		}
	}
}

// closeGroup removes a group. Caller holds r.mu.
func (r *Receiver) closeGroup(g *group) {
	if !g.closed {
		close(g.done)
	}
	g.closed = true
	for a := range g.links {
		delete(r.links, a)
	}
	if g.srt != nil {
		g.srt.Close()
	}
	delete(r.groups, g.id)
}

func (r *Receiver) shutdown() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, g := range r.groups {
		r.closeGroup(g)
	}
}

func shortID(id *[IDLen]byte) string {
	return hex.EncodeToString(id[IDLen/2 : IDLen/2+4])
}

// LinkStats describes one network link of a bonded sender.
type LinkStats struct {
	Addr        string    `json:"addr"`
	ConnectedAt time.Time `json:"connected_at"`
	LastSeenMs  int64     `json:"last_seen_ms"`
	Kbps        float64   `json:"kbps"`
	Bytes       uint64    `json:"bytes"`
	Packets     uint64    `json:"packets"`
	Share       float64   `json:"share"`     // part of the group's current throughput, 0..1
	DelayMs     float64   `json:"delay_ms"`  // how much later than the fastest link packets arrive
	JitterMs    float64   `json:"jitter_ms"` // variation of the delay
}

// GroupStats describes one bonded sender.
type GroupStats struct {
	ID          string      `json:"id"`
	CreatedAt   time.Time   `json:"created_at"`
	SRTPort     uint16      `json:"-"` // local port towards the SRT server
	Kbps        float64     `json:"kbps"`
	Links       []LinkStats `json:"links"`
	ActiveLinks int         `json:"active_links"`
	HoldMs      float64     `json:"nak_hold_ms"`   // current hold time for loss reports
	NAKKept     uint64      `json:"nak_forwarded"` // reported as lost to the sender
	NAKRemoved  uint64      `json:"nak_filtered"`  // only late, not reported
	Missing     uint64      `json:"missing_pkts"`  // never arrived at all
}

// Stats returns a snapshot of all groups.
func (r *Receiver) Stats() []GroupStats {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]GroupStats, 0, len(r.groups))
	for _, g := range r.groups {
		gs := GroupStats{
			ID: shortID(&g.id), CreatedAt: g.created, SRTPort: g.srtPort,
			HoldMs:     float64(r.holdTime(g).Microseconds()) / 1000,
			NAKKept:    g.nakKept.Load(),
			NAKRemoved: g.nakRemoved.Load(),
			Missing:    g.missing.Load(),
		}
		// fastest active link right now as reference
		minD, haveMin := int64(0), false
		for _, l := range g.links {
			if ld := l.lastData.Load(); ld != 0 && now.Sub(time.Unix(0, ld)) < 3*time.Second {
				if d := l.delayUs.Load(); !haveMin || d < minD {
					minD, haveMin = d, true
				}
			}
		}
		for _, l := range g.links {
			last := now.Sub(time.Unix(0, l.lastSeen.Load())).Milliseconds()
			var delayMs float64
			if haveMin && l.lastData.Load() != 0 {
				delayMs = math.Max(0, float64(l.delayUs.Load()-minD)/1000)
			}
			gs.Links = append(gs.Links, LinkStats{
				DelayMs:     delayMs,
				JitterMs:    float64(l.jitterUs.Load()) / 1000,
				Addr:        l.addr.String(),
				ConnectedAt: l.created,
				LastSeenMs:  last,
				Kbps:        l.kbps,
				Bytes:       l.bytes.Load(),
				Packets:     l.packets.Load(),
			})
			gs.Kbps += l.kbps
			if last < 2000 {
				gs.ActiveLinks++
			}
		}
		if gs.Kbps > 0 {
			for i := range gs.Links {
				gs.Links[i].Share = gs.Links[i].Kbps / gs.Kbps
			}
		}
		sort.Slice(gs.Links, func(i, j int) bool { return gs.Links[i].ConnectedAt.Before(gs.Links[j].ConnectedAt) })
		out = append(out, gs)
	}
	return out
}

// GroupBySRTPort finds the bonded sender whose merged stream reaches the SRT
// server from the given local port.
func (r *Receiver) GroupBySRTPort(port uint16) (GroupStats, bool) {
	for _, g := range r.Stats() {
		if g.SRTPort == port && port != 0 {
			return g, true
		}
	}
	return GroupStats{}, false
}
