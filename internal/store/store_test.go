package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "streams.json")
	s, _ := Open(path)
	st, _ := s.Create("Test")
	if _, err := s.SetLocked(st.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(st.ID); !errors.Is(err, ErrLocked) {
		t.Fatalf("delete of a locked stream: %v", err)
	}
	if _, err := s.RegenerateKeys(st.ID); !errors.Is(err, ErrLocked) {
		t.Fatalf("new keys for a locked stream: %v", err)
	}
	// the lock survives a restart
	s2, _ := Open(path)
	if got, _ := s2.Get(st.ID); !got.Locked {
		t.Fatal("lock was not saved")
	}
	s2.SetLocked(st.ID, false)
	if err := s2.Delete(st.ID); err != nil {
		t.Fatalf("delete after unlock: %v", err)
	}
}
