// nxrls-relay: SRTla bonding receiver + SRT server + web UI in one program.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Pirato-ttv/NXRLS-Relay/internal/relay"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/srtla"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/store"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/web"
)

// version is set at build time (-X main.version=…); this is the fallback
var version = "1.0.0-beta"

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	v, err := strconv.Atoi(env(key, strconv.Itoa(def)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s ist keine Zahl\n", key)
		os.Exit(2)
	}
	return v
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println(version)
		return
	}

	level := slog.LevelInfo
	switch strings.ToLower(env("RELAY_LOG_LEVEL", "info")) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	dataDir := env("RELAY_DATA_DIR", "./data")
	ports := web.Ports{
		SRTLA:   envInt("RELAY_SRTLA_PORT", 5000),
		Publish: envInt("RELAY_SRT_PUBLISH_PORT", 4001),
		Play:    envInt("RELAY_SRT_PLAY_PORT", 4000),
		Stats:   envInt("RELAY_STATS_PORT", 8080),
	}
	httpPort := envInt("RELAY_HTTP_PORT", 3000)

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		log.Error("data directory", "err", err)
		os.Exit(1)
	}
	password, err := adminPassword(dataDir, log)
	if err != nil {
		log.Error("admin password", "err", err)
		os.Exit(1)
	}
	secret, err := secretFile(filepath.Join(dataDir, "session.key"))
	if err != nil {
		log.Error("session key", "err", err)
		os.Exit(1)
	}
	st, err := store.Open(filepath.Join(dataDir, "streams.json"))
	if err != nil {
		log.Error("streams.json", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rl := relay.New(relay.Config{
		PublishAddr: fmt.Sprintf(":%d", ports.Publish),
		PlayAddr:    fmt.Sprintf(":%d", ports.Play),
		Latency:     time.Duration(envInt("RELAY_LATENCY_MS", 0)) * time.Millisecond,
		Logger:      log,
	}, st)

	// RELAY_SRTLA_NAK_HOLD_MS: "auto" (default) measures the delay between
	// the links, a number fixes the hold time, 0 switches it off
	var nakHold time.Duration
	switch v := strings.ToLower(env("RELAY_SRTLA_NAK_HOLD_MS", "auto")); v {
	case "auto":
	case "0", "off":
		nakHold = -1
	default:
		nakHold = time.Duration(envInt("RELAY_SRTLA_NAK_HOLD_MS", 0)) * time.Millisecond
	}

	rc, err := srtla.New(srtla.Config{
		ListenAddr: fmt.Sprintf(":%d", ports.SRTLA),
		SRTAddr:    net.JoinHostPort("127.0.0.1", strconv.Itoa(ports.Publish)),
		NAKHold:    nakHold,
		Logger:     log,
	})
	if err != nil {
		log.Error("SRTla port", "err", err)
		os.Exit(1)
	}

	// ports shown in the links of the UI; differ from the listening ports
	// when Docker maps them to other ports outside the container
	linkPorts := web.Ports{
		SRTLA:   envInt("RELAY_LINK_SRTLA_PORT", ports.SRTLA),
		Publish: envInt("RELAY_LINK_SRT_PUBLISH_PORT", ports.Publish),
		Play:    envInt("RELAY_LINK_SRT_PLAY_PORT", ports.Play),
		Stats:   envInt("RELAY_LINK_STATS_PORT", ports.Stats),
	}

	ws := web.New(web.Config{
		Password:   password,
		Secret:     secret,
		PublicHost: env("RELAY_PUBLIC_HOST", ""),
		Ports:      linkPorts,
		Version:    version,
		Logger:     log,
	}, st, rl, rc)

	errc := make(chan error, 4)
	go func() { errc <- rl.Run(ctx) }()
	go func() { errc <- rc.Run(ctx) }()
	admin := &http.Server{Addr: fmt.Sprintf(":%d", httpPort), Handler: ws.AdminHandler(), ReadHeaderTimeout: 10 * time.Second}
	stats := &http.Server{Addr: fmt.Sprintf(":%d", ports.Stats), Handler: ws.StatsHandler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { errc <- serve(admin) }()
	if ports.Stats != httpPort {
		go func() { errc <- serve(stats) }()
	}

	log.Info("NXRLS Relay started", "version", version, "web", httpPort, "srtla", ports.SRTLA,
		"srt_publish", ports.Publish, "srt_play", ports.Play, "stats", ports.Stats)

	select {
	case <-ctx.Done():
	case err := <-errc:
		if err != nil {
			log.Error("stopped", "err", err)
		}
	}
	shut, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	admin.Shutdown(shut)
	stats.Shutdown(shut)
	stop()
	time.Sleep(200 * time.Millisecond)
}

func serve(s *http.Server) error {
	if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// adminPassword returns RELAY_ADMIN_PASSWORD or a generated password that is
// stored in the data directory and printed once.
func adminPassword(dir string, log *slog.Logger) (string, error) {
	if p := os.Getenv("RELAY_ADMIN_PASSWORD"); p != "" {
		return p, nil
	}
	path := filepath.Join(dir, "admin-password.txt")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		return strings.TrimSpace(string(b)), nil
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	p := base64.RawURLEncoding.EncodeToString(b)
	if err := os.WriteFile(path, []byte(p+"\n"), 0o600); err != nil {
		return "", err
	}
	log.Info("Admin-Passwort erzeugt (steht auch in admin-password.txt)", "password", p)
	return p, nil
}

func secretFile(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, os.WriteFile(path, b, 0o600)
}
