package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/wal"
)

var noSync = wal.WithSyncPolicy(wal.SyncNever)

func seedStore(t *testing.T) *DurableStore {
	t.Helper()
	s, err := OpenDurableStore(filepath.Join(t.TempDir(), "wal.log"), noSync)

	if err != nil {
		t.Fatal(err)
	}

	err = errors.Join(
		s.Put([]byte("a"), []byte("1")),
		s.Put([]byte("a"), []byte("2")),
		s.Put([]byte("b"), []byte("x")),
		s.Delete([]byte("b")),
		s.Put([]byte("c"), []byte("3")),
	)

	if err != nil {
		t.Fatal(err)
	}

	return s
}

// writeCompacted does the first step of Compact: write the new log to the temp file.
func writeCompacted(t *testing.T, s *DurableStore) string {
	t.Helper()
	tmp := s.path + ".tmp"
	if err := s.writeTemp(tmp); err != nil {
		t.Fatal(err)
	}
	return tmp
}

func assertRecovered(t *testing.T, path string) {
	t.Helper()
	s, err := OpenDurableStore(path, noSync)
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	for k, want := range map[string]string{"a": "2", "c": "3"} {
		if got, err := s.Get([]byte(k)); err != nil || string(got) != want {
			t.Errorf("Get(%q) = %q, %v; want %q", k, got, err, want)
		}
	}
	if _, err := s.Get([]byte("b")); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(b) error = %v, want %v", err, ErrNotFound)
	}
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Error("leftover temp file was not removed")
	}
}

// Crash while the temp file is half written: old log is still the real one
func TestCrashWhileWritingTemp(t *testing.T) {
	s := seedStore(t)
	tmp := writeCompacted(t, s)

	info, err := os.Stat(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(tmp, info.Size()/2); err != nil {
		t.Fatal(err)
	}

	_ = s.Close()
	assertRecovered(t, s.path)
}

func TestCrashBeforeRename(t *testing.T) {
	s := seedStore(t)
	writeCompacted(t, s)

	_ = s.Close()
	assertRecovered(t, s.path)
}

// Crash right after the rename, before the store reopened the new log.
func TestCrashAfterRename(t *testing.T) {
	s := seedStore(t)
	tmp := writeCompacted(t, s)

	if err := os.Rename(tmp, s.path); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	assertRecovered(t, s.path)
}
