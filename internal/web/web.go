// Package web serves the management UI, its JSON API and the public
// statistics endpoint for NOALBS.
package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Pirato-ttv/NXRLS-Relay/internal/relay"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/srtla"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/store"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/third_party/qrcode"
)

//go:embed ui
var uiFiles embed.FS

type Ports struct {
	SRTLA   int `json:"srtla"`
	Publish int `json:"srt_publish"`
	Play    int `json:"srt_play"`
	Stats   int `json:"stats"`
}

type Config struct {
	Password   string
	Secret     []byte // signs the login cookie
	PublicHost string // optional, otherwise the browser's host is used
	Ports      Ports
	Version    string
	Logger     *slog.Logger
}

type Server struct {
	cfg   Config
	store *store.Store
	relay *relay.Relay
	srtla *srtla.Receiver
	log   *slog.Logger
}

func New(cfg Config, st *store.Store, rl *relay.Relay, rc *srtla.Receiver) *Server {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Server{cfg: cfg, store: st, relay: rl, srtla: rc, log: cfg.Logger.With("component", "web")}
}

// AdminHandler serves the UI and the API.
func (s *Server) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(uiFiles, "ui")
	mux.Handle("GET /", noCache(http.FileServer(http.FS(sub))))

	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.auth(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": true}) }))
	mux.HandleFunc("GET /api/config", s.auth(s.getConfig))
	mux.HandleFunc("GET /api/streams", s.auth(s.listStreams))
	mux.HandleFunc("POST /api/streams", s.auth(s.createStream))
	mux.HandleFunc("PATCH /api/streams/{id}", s.auth(s.renameStream))
	mux.HandleFunc("POST /api/streams/{id}/regenerate", s.auth(s.regenerate))
	mux.HandleFunc("POST /api/streams/{id}/kick", s.auth(s.kick))
	mux.HandleFunc("POST /api/streams/{id}/lock", s.auth(s.lock))
	mux.HandleFunc("DELETE /api/streams/{id}", s.auth(s.deleteStream))
	mux.HandleFunc("POST /api/qr", s.auth(s.qr))
	mux.HandleFunc("GET /stats/{key}", s.stats)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	return securityHeaders(mux)
}

// StatsHandler is the public endpoint for NOALBS: /stats/<play key>.
func (s *Server) StatsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stats/{key}", s.stats)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	return mux
}

// ---------- auth ----------

const cookieName = "nxrls_session"
const sessionTTL = 30 * 24 * time.Hour

func (s *Server) sign(exp int64) string {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(exp))
	m := hmac.New(sha256.New, s.cfg.Secret)
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) valid(tok string) bool {
	p, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || len(b) != 8 {
		return false
	}
	want := s.sign(int64(binary.BigEndian.Uint64(b)))
	_, wantSig, _ := strings.Cut(want, ".")
	if subtle.ConstantTimeCompare([]byte(sig), []byte(wantSig)) != 1 {
		return false
	}
	return time.Now().Unix() < int64(binary.BigEndian.Uint64(b))
}

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !s.valid(c.Value) {
			writeJSON(w, 401, map[string]string{"error": "Nicht angemeldet"})
			return
		}
		h(w, r)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Ungültige Anfrage"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.cfg.Password)) != 1 {
		time.Sleep(time.Second) // slows down guessing
		s.log.Warn("failed login", "remote", r.RemoteAddr)
		writeJSON(w, 401, map[string]string{"error": "Falsches Passwort"})
		return
	}
	exp := time.Now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: s.sign(exp.Unix()), Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---------- API ----------

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"public_host": s.cfg.PublicHost,
		"ports":       s.cfg.Ports,
		"version":     s.cfg.Version,
	})
}

type streamView struct {
	store.Stream
	Live    *relay.Live       `json:"live"`
	Bonding *srtla.GroupStats `json:"bonding"`
}

func (s *Server) view(st store.Stream, live map[string]relay.Live) streamView {
	v := streamView{Stream: st}
	if l, ok := live[st.ID]; ok {
		v.Live = &l
		if port, loop := relay.RemotePort(l.Remote); loop && s.srtla != nil {
			if g, ok := s.srtla.GroupBySRTPort(port); ok {
				v.Bonding = &g
			}
		}
	}
	return v
}

func (s *Server) listStreams(w http.ResponseWriter, r *http.Request) {
	live := s.relay.LiveStreams()
	list := s.store.List()
	out := make([]streamView, 0, len(list))
	for _, st := range list {
		out = append(out, s.view(st, live))
	}
	writeJSON(w, 200, out)
}

func readName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, 400, map[string]string{"error": "Ungültige Anfrage"})
		return "", false
	}
	return body.Name, true
}

func (s *Server) createStream(w http.ResponseWriter, r *http.Request) {
	name, ok := readName(w, r)
	if !ok {
		return
	}
	st, err := s.store.Create(name)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.log.Info("stream created", "name", st.Name)
	writeJSON(w, 201, s.view(st, nil))
}

func (s *Server) renameStream(w http.ResponseWriter, r *http.Request) {
	name, ok := readName(w, r)
	if !ok {
		return
	}
	st, err := s.store.Rename(r.PathValue("id"), name)
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "Stream nicht gefunden"})
		return
	}
	writeJSON(w, 200, s.view(st, s.relay.LiveStreams()))
}

func (s *Server) regenerate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, err := s.store.RegenerateKeys(id)
	if err != nil {
		storeError(w, err)
		return
	}
	s.relay.Kick(id) // old keys must not keep streaming
	s.log.Info("keys regenerated", "name", st.Name)
	writeJSON(w, 200, s.view(st, nil))
}

func (s *Server) lock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Locked bool `json:"locked"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Ungültige Anfrage"})
		return
	}
	st, err := s.store.SetLocked(r.PathValue("id"), body.Locked)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, s.view(st, s.relay.LiveStreams()))
}

func storeError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrLocked) {
		writeJSON(w, 423, map[string]string{"error": "Der Stream ist gesperrt. Erst entsperren."})
		return
	}
	writeJSON(w, 404, map[string]string{"error": "Stream nicht gefunden"})
}

func (s *Server) kick(w http.ResponseWriter, r *http.Request) {
	s.relay.Kick(r.PathValue("id"))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) deleteStream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.Delete(id); err != nil {
		storeError(w, err)
		return
	}
	s.relay.Kick(id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---------- stats for NOALBS ----------

// stats answers /stats/<play key> for NOALBS. The response carries both
// formats NOALBS can read, so one URL works with either server type:
//   - "SrtLiveServer" reads publishers.<publisher> (publisher: "live")
//   - "OpenIRL" reads publisher
//
// For SrtLiveServer every field of its Stat struct must be present, or
// NOALBS discards the answer and treats the stream as offline.
func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	st, ok := s.store.ByPlayKey(r.PathValue("key"))
	if !ok {
		writeJSON(w, 404, map[string]string{"status": "error", "message": "Invalid player key"})
		return
	}
	resp := map[string]any{"status": "ok", "publishers": map[string]any{}}
	live, ok := s.relay.LiveStreams()[st.ID]
	if !ok {
		resp["message"] = "Publisher is currently not streaming"
		writeJSON(w, 200, resp)
		return
	}
	v := s.view(st, map[string]relay.Live{st.ID: live})
	smp := live.Sample
	// The SRT library also counts harmless duplicates as dropped. For SRTla
	// senders the number of packets that never arrived is known exactly.
	dropped := smp.TotalDrop
	if v.Bonding != nil {
		dropped = v.Bonding.Missing
	}
	uptime := int64(time.Since(live.Since).Seconds())
	addStats(resp, smp, uptime, dropped, v.Bonding)
	writeJSON(w, 200, resp)
}

// addStats fills both NOALBS formats into resp.
func addStats(resp map[string]any, smp relay.Sample, uptime int64, dropped uint64, bonding *srtla.GroupStats) {
	kbps := int64(smp.Kbps)
	resp["publishers"] = map[string]any{"live": map[string]any{
		"bitrate":       kbps,
		"rtt":           smp.RTTMs,
		"msRcvBuf":      smp.BufferMs,
		"pktRcvLoss":    smp.RetransPkts, // packets the sender had to resend in the last second
		"pktRcvDrop":    dropped,
		"bytesRcvLoss":  smp.RetransPkts * 1316,
		"bytesRcvDrop":  dropped * 1316,
		"mbpsRecvRate":  smp.Kbps / 1000,
		"mbpsBandwidth": smp.Kbps / 1000,
		"uptime":        uptime,
		"latency":       smp.LatencyMs,
	}}

	pub := map[string]any{
		"bitrate":      kbps,
		"rtt":          smp.RTTMs,
		"buffer":       smp.BufferMs,
		"dropped_pkts": dropped,
		"uptime":       uptime,
		"latency":      smp.LatencyMs,
	}
	if bonding != nil {
		peers := make([]map[string]any, 0, len(bonding.Links))
		for _, l := range bonding.Links {
			peers = append(peers, map[string]any{
				"addr":    l.Addr,
				"bitrate": int64(l.Kbps),
				"share":   l.Share,
				"delay":   l.DelayMs,
				"uptime":  int64(time.Since(l.ConnectedAt).Seconds()),
			})
		}
		pub["peers"] = peers
	}
	resp["publisher"] = pub
}

// ---------- QR code ----------

// qr renders the posted text as an SVG QR code. It is generated here on the
// server so stream keys never leave it.
func (s *Server) qr(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil || body.Text == "" || len(body.Text) > 2000 {
		writeJSON(w, 400, map[string]string{"error": "Ungültiger Text"})
		return
	}
	code, err := qrcode.New(body.Text, qrcode.Medium)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	bm := code.Bitmap() // includes the quiet zone
	n := len(bm)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n)
	for y, row := range bm {
		for x, on := range row {
			if on {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(b.String()))
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}
