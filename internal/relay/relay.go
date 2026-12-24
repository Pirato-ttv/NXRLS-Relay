// Package relay is the SRT server: senders publish with their live_ key,
// players (OBS, vMix, …) pull with the matching play_ key.
package relay

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"sync"
	"time"

	srt "github.com/datarhei/gosrt"

	"github.com/Pirato-ttv/NXRLS-Relay/internal/store"
)

type Config struct {
	PublishAddr string        // e.g. ":4001"
	PlayAddr    string        // e.g. ":4000"
	Latency     time.Duration // minimum receive latency, the sender may ask for more
	Logger      *slog.Logger
}

// peerIdleTimeout is how long a connection may stay silent before it is
// dropped. The gosrt default of 2 s would end a stream on every short radio gap.
const peerIdleTimeout = 8 * time.Second

// Relay accepts publishers and players.
type Relay struct {
	cfg   Config
	store *store.Store
	log   *slog.Logger

	mu       sync.Mutex
	sessions map[string]*session // by stream ID
}

type session struct {
	streamID string
	conn     srt.Conn
	pubsub   srt.PubSub
	started  time.Time
	remote   string

	mu      sync.Mutex
	players map[uint32]srt.Conn
	sample  Sample
	prev    srt.Statistics
	hasPrev bool

	seenPkts uint64 // for detecting a stalled publisher
	seenAt   time.Time
}

// Sample holds the publisher's numbers, refreshed once per second.
type Sample struct {
	Kbps        float64 `json:"kbps"`
	RTTMs       float64 `json:"rtt_ms"`
	BufferMs    uint64  `json:"buffer_ms"`
	LatencyMs   uint64  `json:"latency_ms"`
	LossPkts    uint64  `json:"loss_pkts"`    // in the last second
	DropPkts    uint64  `json:"drop_pkts"`    // in the last second
	RetransPkts uint64  `json:"retrans_pkts"` // in the last second
	TotalDrop   uint64  `json:"total_drop_pkts"`
	TotalLoss   uint64  `json:"total_loss_pkts"`
}

// Live describes a stream that is currently being published.
type Live struct {
	StreamID string    `json:"stream_id"`
	Since    time.Time `json:"since"`
	Remote   string    `json:"remote"`
	Players  int       `json:"players"`
	Sample   Sample    `json:"stats"`
}

func New(cfg Config, st *store.Store) *Relay {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Relay{cfg: cfg, store: st, log: cfg.Logger.With("component", "srt"), sessions: map[string]*session{}}
}

func (r *Relay) srtConfig() srt.Config {
	c := srt.DefaultConfig()
	c.PeerIdleTimeout = peerIdleTimeout
	if r.cfg.Latency > 0 {
		c.ReceiverLatency = r.cfg.Latency
		c.PeerLatency = r.cfg.Latency
	}
	return c
}

// Run starts both listeners and blocks until ctx is cancelled.
func (r *Relay) Run(ctx context.Context) error {
	pub, err := srt.Listen("srt", r.cfg.PublishAddr, r.srtConfig())
	if err != nil {
		return err
	}
	play, err := srt.Listen("srt", r.cfg.PlayAddr, r.srtConfig())
	if err != nil {
		pub.Close()
		return err
	}
	r.log.Info("SRT listening", "publish", r.cfg.PublishAddr, "play", r.cfg.PlayAddr)

	go func() {
		<-ctx.Done()
		pub.Close()
		play.Close()
	}()
	go r.sampler(ctx)
	go r.acceptLoop(ctx, play, r.handlePlay)
	r.acceptLoop(ctx, pub, r.handlePublish)
	return nil
}

func (r *Relay) acceptLoop(ctx context.Context, ln srt.Listener, h func(srt.ConnRequest)) {
	for {
		req, err := ln.Accept2()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, srt.ErrListenerClosed) {
				return
			}
			r.log.Debug("accept failed", "err", err)
			continue
		}
		go h(req)
	}
}

// ParseKey extracts the key from a stream id. Besides the plain key
// ("live_…") the SRT access-control form ("#!::r=live_…,m=publish") and
// "publish:live_…" / "read:play_…" are understood.
func ParseKey(streamID string) string {
	s := strings.TrimSpace(streamID)
	if strings.HasPrefix(s, "#!::") {
		for _, kv := range strings.Split(s[4:], ",") {
			k, v, ok := strings.Cut(kv, "=")
			if ok && strings.TrimSpace(k) == "r" {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	if i := strings.LastIndex(s, ":"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func (r *Relay) handlePublish(req srt.ConnRequest) {
	key := ParseKey(req.StreamId())
	st, ok := r.store.ByPublishKey(key)
	if !ok {
		r.log.Warn("publish refused: unknown key", "remote", req.RemoteAddr().String())
		req.Reject(srt.REJX_UNAUTHORIZED)
		return
	}
	if req.IsEncrypted() {
		r.log.Warn("publish refused: encryption is not configured", "stream", st.Name)
		req.Reject(srt.REJ_UNSECURE)
		return
	}
	if r.isDuplicate(st.ID, req) {
		// A handshake retransmission that arrived late, typically over a slow
		// bonding link, after the connection was already set up. Answering
		// it would replace the running connection, so it is ignored.
		r.log.Debug("late duplicate handshake ignored", "stream", st.Name)
		return
	}
	conn, err := req.Accept()
	if err != nil {
		r.log.Warn("publish accept failed", "err", err)
		return
	}

	s := &session{
		streamID: st.ID,
		conn:     conn,
		pubsub:   srt.NewPubSub(srt.PubSubConfig{}),
		started:  time.Now(),
		remote:   conn.RemoteAddr().String(),
		players:  map[uint32]srt.Conn{},
	}

	r.mu.Lock()
	old := r.sessions[st.ID]
	r.sessions[st.ID] = s
	r.mu.Unlock()
	if old != nil {
		// the sender reconnected (e.g. after a network change): the new
		// connection takes over, the stale one is dropped
		r.log.Info("publisher replaced", "stream", st.Name)
		old.close()
	}

	r.log.Info("publisher connected", "stream", st.Name, "remote", s.remote)
	err = s.pubsub.Publish(conn)
	r.log.Info("publisher disconnected", "stream", st.Name, "reason", errString(err))

	r.mu.Lock()
	if r.sessions[st.ID] == s {
		delete(r.sessions, st.ID)
	}
	r.mu.Unlock()
	s.close()
}

func (r *Relay) handlePlay(req srt.ConnRequest) {
	key := ParseKey(req.StreamId())
	st, ok := r.store.ByPlayKey(key)
	if !ok {
		r.log.Warn("play refused: unknown key", "remote", req.RemoteAddr().String())
		req.Reject(srt.REJX_UNAUTHORIZED)
		return
	}
	r.mu.Lock()
	s := r.sessions[st.ID]
	r.mu.Unlock()
	if s == nil {
		req.Reject(srt.REJX_NOTFOUND) // not live right now, the player retries
		return
	}
	if req.IsEncrypted() {
		req.Reject(srt.REJ_UNSECURE)
		return
	}
	remote := req.RemoteAddr().String()
	s.mu.Lock()
	for _, p := range s.players {
		if p.RemoteAddr().String() == remote && sameSocket(req, p) {
			s.mu.Unlock()
			return // late duplicate handshake of a running player
		}
	}
	s.mu.Unlock()
	conn, err := req.Accept()
	if err != nil {
		return
	}
	s.mu.Lock()
	s.players[conn.SocketId()] = conn
	s.mu.Unlock()
	r.log.Info("player connected", "stream", st.Name, "remote", conn.RemoteAddr().String())

	err = s.pubsub.Subscribe(conn)

	s.mu.Lock()
	delete(s.players, conn.SocketId())
	s.mu.Unlock()
	conn.Close()
	r.log.Info("player disconnected", "stream", st.Name, "reason", errString(err))
}

// isDuplicate reports whether a publish request is a repeated handshake of the
// connection that is already publishing this stream and still delivering data.
// A sender that starts over from the same address (e.g. behind a bonding group
// that stayed up) uses a new socket ID and is let in right away.
func (r *Relay) isDuplicate(streamID string, req srt.ConnRequest) bool {
	r.mu.Lock()
	s := r.sessions[streamID]
	r.mu.Unlock()
	if s == nil || s.remote != req.RemoteAddr().String() || !sameSocket(req, s.conn) {
		return false
	}
	return time.Since(s.lastData()) < 3*time.Second
}

// sameSocket reports whether a request was sent by the SRT socket at the other
// end of conn. gosrt does not export the socket ID of a request, so it is read
// by reflection; if a later version renames the field, the address alone decides.
func sameSocket(req srt.ConnRequest, conn srt.Conn) bool {
	v := reflect.Indirect(reflect.ValueOf(req))
	if v.Kind() != reflect.Struct {
		return true
	}
	id := v.FieldByName("socketId")
	if !id.IsValid() || id.Kind() != reflect.Uint32 {
		return true
	}
	return uint32(id.Uint()) == conn.PeerSocketId()
}

// lastData is when the publisher last delivered packets (sampled once per second).
func (s *session) lastData() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seenAt.IsZero() {
		return s.started
	}
	return s.seenAt
}

func (s *session) close() {
	s.conn.Close()
	s.mu.Lock()
	for _, p := range s.players {
		p.Close()
	}
	s.mu.Unlock()
}

// Kick disconnects the publisher and all players of a stream.
func (r *Relay) Kick(streamID string) {
	r.mu.Lock()
	s := r.sessions[streamID]
	delete(r.sessions, streamID)
	r.mu.Unlock()
	if s != nil {
		s.close()
	}
}

func (r *Relay) sampler(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		r.mu.Lock()
		list := make([]*session, 0, len(r.sessions))
		for _, s := range r.sessions {
			list = append(list, s)
		}
		r.mu.Unlock()
		for _, s := range list {
			s.takeSample()
		}
	}
}

func (s *session) takeSample() {
	var cur srt.Statistics
	s.conn.Stats(&cur)
	s.mu.Lock()
	defer s.mu.Unlock()
	smp := Sample{
		RTTMs:     cur.Instantaneous.MsRTT,
		BufferMs:  cur.Instantaneous.MsRecvBuf,
		LatencyMs: cur.Instantaneous.MsRecvTsbPdDelay,
		TotalDrop: cur.Accumulated.PktRecvDrop,
		TotalLoss: cur.Accumulated.PktRecvLoss,
	}
	if s.hasPrev {
		dt := float64(cur.MsTimeStamp-s.prev.MsTimeStamp) / 1000
		if dt > 0 {
			smp.Kbps = float64(cur.Accumulated.ByteRecvUnique-s.prev.Accumulated.ByteRecvUnique) * 8 / 1000 / dt
		}
		smp.LossPkts = sub(cur.Accumulated.PktRecvLoss, s.prev.Accumulated.PktRecvLoss)
		smp.DropPkts = sub(cur.Accumulated.PktRecvDrop, s.prev.Accumulated.PktRecvDrop)
		smp.RetransPkts = sub(cur.Accumulated.PktRecvRetrans, s.prev.Accumulated.PktRecvRetrans)
	}
	if cur.Accumulated.PktRecv != s.seenPkts {
		s.seenPkts = cur.Accumulated.PktRecv
		s.seenAt = time.Now()
	}
	s.prev, s.hasPrev = cur, true
	s.sample = smp
}

func sub(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// LiveStreams lists all streams that are currently published.
func (r *Relay) LiveStreams() map[string]Live {
	r.mu.Lock()
	list := make([]*session, 0, len(r.sessions))
	for _, s := range r.sessions {
		list = append(list, s)
	}
	r.mu.Unlock()
	out := make(map[string]Live, len(list))
	for _, s := range list {
		s.mu.Lock()
		out[s.streamID] = Live{
			StreamID: s.streamID,
			Since:    s.started,
			Remote:   s.remote,
			Players:  len(s.players),
			Sample:   s.sample,
		}
		s.mu.Unlock()
	}
	return out
}

// RemotePort returns the port part of an address string.
func RemotePort(addr string) (uint16, bool) {
	ap, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return 0, false
	}
	return uint16(ap.Port), ap.IP.IsLoopback()
}

func errString(err error) string {
	if err == nil {
		return "closed"
	}
	return err.Error()
}
