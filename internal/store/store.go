// Package store keeps the configured streams in a JSON file.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Stream is one configured stream with its keys.
type Stream struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	PublishKey string    `json:"publish_key"` // live_…, used by the sender
	PlayKey    string    `json:"play_key"`    // play_…, used by OBS / NOALBS
	CreatedAt  time.Time `json:"created_at"`
	Locked     bool      `json:"locked"` // protects against deleting and new keys
}

var (
	ErrNotFound = errors.New("stream not found")
	ErrLocked   = errors.New("stream is locked")
)

type Store struct {
	path string
	mu   sync.RWMutex
	list []Stream
}

func Open(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, &s.list); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) save() error {
	b, err := json.MarshalIndent(s.list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Store) List() []Stream {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := append([]Stream(nil), s.list...)
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (s *Store) Create(name string) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Stream{
		ID:         randHex(6),
		Name:       cleanName(name),
		PublishKey: "live_" + randHex(16),
		PlayKey:    "play_" + randHex(16),
		CreatedAt:  time.Now().UTC(),
	}
	if st.Name == "" {
		st.Name = "Stream " + st.ID[:4]
	}
	s.list = append(s.list, st)
	return st, s.save()
}

func (s *Store) Rename(id, name string) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			if n := cleanName(name); n != "" {
				s.list[i].Name = n
			}
			return s.list[i], s.save()
		}
	}
	return Stream{}, ErrNotFound
}

// SetLocked locks or unlocks a stream.
func (s *Store) SetLocked(id string, locked bool) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			s.list[i].Locked = locked
			return s.list[i], s.save()
		}
	}
	return Stream{}, ErrNotFound
}

// RegenerateKeys replaces both keys of a stream (e.g. after a key leaked).
func (s *Store) RegenerateKeys(id string) (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			if s.list[i].Locked {
				return Stream{}, ErrLocked
			}
			s.list[i].PublishKey = "live_" + randHex(16)
			s.list[i].PlayKey = "play_" + randHex(16)
			return s.list[i], s.save()
		}
	}
	return Stream{}, ErrNotFound
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			if s.list[i].Locked {
				return ErrLocked
			}
			s.list = append(s.list[:i], s.list[i+1:]...)
			return s.save()
		}
	}
	return ErrNotFound
}

func (s *Store) Get(id string) (Stream, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.list {
		if st.ID == id {
			return st, true
		}
	}
	return Stream{}, false
}

func (s *Store) ByPublishKey(k string) (Stream, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.list {
		if st.PublishKey == k {
			return st, true
		}
	}
	return Stream{}, false
}

func (s *Store) ByPlayKey(k string) (Stream, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.list {
		if st.PlayKey == k {
			return st, true
		}
	}
	return Stream{}, false
}

func cleanName(n string) string {
	n = strings.TrimSpace(n)
	if len([]rune(n)) > 60 {
		n = string([]rune(n)[:60])
	}
	return n
}
