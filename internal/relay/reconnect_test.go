package relay

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	srt "github.com/datarhei/gosrt"

	"github.com/Pirato-ttv/NXRLS-Relay/internal/store"
)

// pipe forwards UDP between SRT clients and the relay. Like a bonding group it
// reaches the relay from one fixed address, whichever client is behind it.
type pipe struct {
	front, back *net.UDPConn

	mu         sync.Mutex
	client     *net.UDPAddr // the client the relay's answers go to
	banned     string       // address of a client that is cut off
	blocked    bool
	conclusion []byte // last conclusion handshake sent by a client
}

func newPipe(t *testing.T, to string) *pipe {
	t.Helper()
	dst, err := net.ResolveUDPAddr("udp", to)
	if err != nil {
		t.Fatal(err)
	}
	front, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	back, err := net.DialUDP("udp", nil, dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { front.Close(); back.Close() })
	p := &pipe{front: front, back: back}
	go p.toRelay()
	go p.toClient()
	return p
}

func (p *pipe) toRelay() {
	buf := make([]byte, 2048)
	for {
		n, from, err := p.front.ReadFromUDP(buf)
		if err != nil {
			return
		}
		b := buf[:n]
		p.mu.Lock()
		pass := !p.blocked && from.String() != p.banned
		if pass {
			p.client = from
		}
		// control packet, handshake; type -1 follows 20 bytes after the header
		if pass && n >= 40 && binary.BigEndian.Uint16(b) == 0x8000 && binary.BigEndian.Uint32(b[36:]) == 0xffffffff {
			p.conclusion = append([]byte(nil), b...)
		}
		p.mu.Unlock()
		if pass {
			p.back.Write(b)
		}
	}
}

func (p *pipe) toClient() {
	buf := make([]byte, 2048)
	for {
		n, err := p.back.Read(buf)
		if err != nil {
			return
		}
		p.mu.Lock()
		to, blocked := p.client, p.blocked
		p.mu.Unlock()
		if to != nil && !blocked {
			p.front.WriteToUDP(buf[:n], to)
		}
	}
}

func (p *pipe) setBlocked(b bool) {
	p.mu.Lock()
	p.blocked = b
	p.mu.Unlock()
}

// cutOff silences the current client for good, without a goodbye.
func (p *pipe) cutOff() {
	p.mu.Lock()
	p.banned = p.client.String()
	p.mu.Unlock()
}

func freeAddr(t *testing.T) string {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().String()
}

func startRelay(t *testing.T) (*Relay, store.Stream, *pipe) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "streams.json"))
	if err != nil {
		t.Fatal(err)
	}
	stream, err := st.Create("test")
	if err != nil {
		t.Fatal(err)
	}
	pub := freeAddr(t)
	r := New(Config{PublishAddr: pub, PlayAddr: freeAddr(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, st)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	time.Sleep(100 * time.Millisecond) // listener up
	return r, stream, newPipe(t, pub)
}

// publish connects a sender that delivers data until the test ends.
func publish(t *testing.T, p *pipe, key string) {
	t.Helper()
	cfg := srt.DefaultConfig()
	cfg.StreamId = key
	cfg.PeerIdleTimeout = 30 * time.Second // only the relay's timeout is tested
	cfg.ConnectionTimeout = 2 * time.Second
	c, err := srt.Dial("srt", p.front.LocalAddr().String(), cfg)
	if err != nil {
		t.Fatalf("sender cannot connect: %v", err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if _, err := c.Write(make([]byte, 1316)); err != nil {
					return
				}
			}
		}
	}()
	t.Cleanup(func() { close(stop); wg.Wait(); c.Close() })
}

func (r *Relay) current(id string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[id]
}

func waitSession(t *testing.T, r *Relay, id string, not *session) *session {
	t.Helper()
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if s := r.current(id); s != nil && s != not {
			return s
		}
	}
	t.Fatal("sender did not take over the stream")
	return nil
}

func TestRadioGapKeepsConnection(t *testing.T) {
	t.Parallel()
	r, st, p := startRelay(t)
	publish(t, p, st.PublishKey)
	s := waitSession(t, r, st.ID, nil)

	p.setBlocked(true)
	time.Sleep(4 * time.Second)
	if r.current(st.ID) != s {
		t.Fatal("connection dropped during a 4 s gap")
	}
	p.setBlocked(false)
	back := time.Now()
	time.Sleep(2500 * time.Millisecond)
	if r.current(st.ID) != s || !s.lastData().After(back) {
		t.Fatal("stream did not continue on the same connection after the gap")
	}
}

func TestSilentConnectionTimesOut(t *testing.T) {
	t.Parallel()
	r, st, p := startRelay(t)
	publish(t, p, st.PublishKey)
	waitSession(t, r, st.ID, nil)

	p.setBlocked(true)
	time.Sleep(peerIdleTimeout + time.Second)
	if r.current(st.ID) != nil {
		t.Fatal("dead connection still listed")
	}
}

// The sender starts over while the relay still holds its old connection.
func TestReconnectFromSameAddress(t *testing.T) {
	t.Parallel()
	for name, gap := range map[string]time.Duration{"at once": 0, "after 5 s": 5 * time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, st, p := startRelay(t)
			publish(t, p, st.PublishKey)
			old := waitSession(t, r, st.ID, nil)

			p.cutOff()
			time.Sleep(gap)
			if r.current(st.ID) != old {
				t.Fatal("old connection should still be there")
			}
			publish(t, p, st.PublishKey)
			now := waitSession(t, r, st.ID, old)
			if now.remote != old.remote {
				t.Fatalf("not the same address: %s, %s", old.remote, now.remote)
			}
		})
	}
}

// A repeated handshake of the running connection must not replace it.
func TestLateDuplicateHandshakeIgnored(t *testing.T) {
	t.Parallel()
	r, st, p := startRelay(t)
	publish(t, p, st.PublishKey)
	s := waitSession(t, r, st.ID, nil)

	p.mu.Lock()
	hs := p.conclusion
	p.mu.Unlock()
	if hs == nil {
		t.Fatal("handshake not captured")
	}
	p.back.Write(hs)
	time.Sleep(300 * time.Millisecond)
	if r.current(st.ID) != s {
		t.Fatal("duplicate handshake replaced the running connection")
	}
}
