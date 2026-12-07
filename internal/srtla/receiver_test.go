package srtla

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type fakeLink struct {
	t *testing.T
	c *net.UDPConn
}

func dialLink(t *testing.T, to net.Addr) *fakeLink {
	c, err := net.DialUDP("udp", nil, to.(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &fakeLink{t, c}
}

func (l *fakeLink) send(b []byte) {
	if _, err := l.c.Write(b); err != nil {
		l.t.Fatal(err)
	}
}

func (l *fakeLink) recv() []byte {
	l.t.Helper()
	l.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, err := l.c.Read(buf)
	if err != nil {
		l.t.Fatalf("no answer: %v", err)
	}
	return buf[:n]
}

func srtData(seq uint32) []byte {
	b := make([]byte, 64)
	binary.BigEndian.PutUint32(b, seq&0x7fffffff)
	return b
}

func setup(t *testing.T) (*Receiver, *net.UDPConn) {
	srv, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	r, err := New(Config{ListenAddr: "127.0.0.1:0", SRTAddr: srv.LocalAddr().String(), Logger: quietLogger()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.Run(ctx)
	return r, srv
}

func register(t *testing.T, r *Receiver, n int) []*fakeLink {
	first := dialLink(t, r.Addr())
	reg1 := make([]byte, 2+IDLen)
	binary.BigEndian.PutUint16(reg1, typeReg1)
	for i := 2; i < len(reg1); i++ {
		reg1[i] = byte(i)
	}
	first.send(reg1)
	ans := first.recv()
	if pktType(ans) != typeReg2 || len(ans) != 2+IDLen {
		t.Fatalf("expected REG2, got %x", ans[:2])
	}
	for i := 0; i < IDLen/2; i++ {
		if ans[2+i] != reg1[2+i] {
			t.Fatal("first half of the id must be the sender's")
		}
	}
	links := []*fakeLink{first}
	for i := 1; i < n; i++ {
		links = append(links, dialLink(t, r.Addr()))
	}
	for _, l := range links {
		l.send(ans) // REG2 with the full id
		if got := pktType(l.recv()); got != typeReg3 {
			t.Fatalf("expected REG3, got %04x", got)
		}
	}
	return links
}

func TestRegistrationAndForwarding(t *testing.T) {
	r, srv := setup(t)
	links := register(t, r, 2)

	// keepalives are echoed unchanged, including extension bytes
	ka := []byte{0x90, 0x00, 1, 2, 3, 4, 5, 6, 7, 8}
	links[1].send(ka)
	if got := links[1].recv(); string(got) != string(ka) {
		t.Fatalf("keepalive not echoed: %x", got)
	}

	// data from both links reaches the SRT server
	for i := uint32(0); i < 10; i++ {
		links[int(i)%2].send(srtData(100 + i))
	}
	buf := make([]byte, 2048)
	var from *net.UDPAddr
	for i := 0; i < 10; i++ {
		srv.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, a, err := srv.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("SRT server got %d of 10 packets: %v", i, err)
		}
		if n != 64 {
			t.Fatalf("packet changed in transit (%d bytes)", n)
		}
		if from != nil && a.String() != from.String() {
			t.Fatal("all links of a group must reach SRT from one socket")
		}
		from = a
	}

	// each link gets an SRTLA ACK after 10 data packets on that link
	for i := uint32(0); i < 10; i++ {
		links[0].send(srtData(200 + i))
	}
	ack := links[0].recv()
	if pktType(ack) != typeAck || len(ack) != 4+4*ackEvery {
		t.Fatalf("expected SRTLA ACK, got %x (%d bytes)", ack[:2], len(ack))
	}
	// link 0 already delivered 100,102,104,106,108 above, the ACK covers
	// exactly the packets that came in over this link, in order
	want := []uint32{100, 102, 104, 106, 108, 200, 201, 202, 203, 204}
	for i, w := range want {
		if got := binary.BigEndian.Uint32(ack[4+4*i:]); got != w {
			t.Fatalf("ACK entry %d = %d, want %d", i, got, w)
		}
	}

	// an SRT ACK from the server goes out on every link
	srtAck := make([]byte, 44)
	binary.BigEndian.PutUint16(srtAck, srtCtrlACK)
	srv.WriteToUDP(srtAck, from)
	for i, l := range links {
		if got := pktType(l.recv()); got != srtCtrlACK {
			t.Fatalf("link %d: expected SRT ACK, got %04x", i, got)
		}
	}

	// other server packets go to the most recently active link only
	links[1].send(srtData(300))
	for { // skip the packets of the ACK check above until seq 300 arrived
		srv.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, _, err := srv.ReadFromUDP(buf)
		if err != nil {
			t.Fatal("seq 300 never reached SRT")
		}
		if n >= 4 && binary.BigEndian.Uint32(buf) == 300 {
			break
		}
	}
	other := make([]byte, 16)
	binary.BigEndian.PutUint16(other, 0x8001) // keepalive control
	srv.WriteToUDP(other, from)
	if got := pktType(links[1].recv()); got != 0x8001 {
		t.Fatalf("expected forwarded control packet, got %04x", got)
	}

	st := r.Stats()
	if len(st) != 1 || len(st[0].Links) != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestUnknownGroup(t *testing.T) {
	r, _ := setup(t)
	l := dialLink(t, r.Addr())
	reg2 := make([]byte, 2+IDLen)
	binary.BigEndian.PutUint16(reg2, typeReg2)
	l.send(reg2)
	if got := pktType(l.recv()); got != typeRegNGP {
		t.Fatalf("expected REG_NGP, got %04x", got)
	}
}

func TestUnregisteredTrafficIgnored(t *testing.T) {
	r, srv := setup(t)
	l := dialLink(t, r.Addr())
	l.send(srtData(1))
	srv.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, _, err := srv.ReadFromUDP(make([]byte, 100)); err == nil {
		t.Fatal("traffic from unregistered senders must not reach SRT")
	}
}

func TestSRTLAControlNotForwarded(t *testing.T) {
	r, srv := setup(t)
	links := register(t, r, 1)
	links[0].send([]byte{0xA0, 0x00}) // some SRTLA extension we do not know
	srv.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, _, err := srv.ReadFromUDP(make([]byte, 100)); err == nil {
		t.Fatal("SRTLA control packets must not reach SRT")
	}
}

func TestLinkTimeout(t *testing.T) {
	r, _ := setup(t)
	register(t, r, 2)
	r.sweep(time.Now().Add(11 * time.Second))
	if st := r.Stats(); len(st) != 1 || len(st[0].Links) != 0 {
		t.Fatalf("links should have timed out: %+v", st)
	}
	r.sweep(time.Now().Add(22 * time.Second))
	if st := r.Stats(); len(st) != 0 {
		t.Fatal("empty group should be removed")
	}
}

func nakPacket(words ...uint32) []byte {
	b := make([]byte, srtHeaderLen)
	binary.BigEndian.PutUint16(b, srtCtrlNAK)
	for _, w := range words {
		b = binary.BigEndian.AppendUint32(b, w)
	}
	return b
}

func TestFilterNAK(t *testing.T) {
	got := map[uint32]bool{101: true, 103: true, 104: true}
	has := func(s uint32) bool { return got[s] }

	// range 100-105, of which 101,103,104 arrived -> 100, 102, 105
	out, kept, removed := filterNAK(nakPacket(100|1<<31, 105), has)
	if kept != 3 || removed != 3 {
		t.Fatalf("kept %d removed %d", kept, removed)
	}
	want := nakPacket(100, 102, 105)
	if string(out) != string(want) {
		t.Fatalf("got %x want %x", out, want)
	}

	// everything arrived -> no NAK at all
	if out, _, _ := filterNAK(nakPacket(103|1<<31, 104), has); out != nil {
		t.Fatal("NAK with only late packets must be dropped")
	}

	// nothing arrived -> unchanged
	p := nakPacket(200|1<<31, 210, 300)
	if out, _, _ := filterNAK(p, has); string(out) != string(p) {
		t.Fatal("NAK must stay unchanged")
	}

	// wrap-around of the sequence space
	got = map[uint32]bool{seqMask: true}
	out, _, _ = filterNAK(nakPacket((seqMask-1)|1<<31, 1), func(s uint32) bool { return got[s] })
	want = nakPacket(seqMask-1, 0|1<<31, 1)
	if string(out) != string(want) {
		t.Fatalf("wrap: got %x want %x", out, want)
	}
}

func TestNAKHeldAndFiltered(t *testing.T) {
	srv, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	r, err := New(Config{ListenAddr: "127.0.0.1:0", SRTAddr: srv.LocalAddr().String(), Logger: quietLogger(), NAKHold: 80 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	links := register(t, r, 1)

	links[0].send(srtData(10))
	buf := make([]byte, 2048)
	srv.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, from, err := srv.ReadFromUDP(buf)
	if err != nil {
		t.Fatal(err)
	}
	// server reports 8 and 9 as lost; 9 arrives "late" within the hold time
	srv.WriteToUDP(nakPacket(8|1<<31, 9), from)
	time.Sleep(20 * time.Millisecond)
	links[0].send(srtData(9))

	start := time.Now()
	for {
		ans := links[0].recv()
		if pktType(ans) != srtCtrlNAK {
			continue // e.g. SRTLA ACK
		}
		if time.Since(start) < 40*time.Millisecond {
			t.Fatal("NAK was not held back")
		}
		if want := nakPacket(8); string(ans) != string(want) {
			t.Fatalf("got %x, want only seq 8", ans)
		}
		break
	}
}
