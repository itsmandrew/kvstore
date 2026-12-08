package store_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func TestCompactShrinksLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	fast := wal.WithSyncPolicy(wal.SyncNever)

	s, err := store.OpenDurableStore(path, fast)
	if err != nil {
		t.Fatal(err)
	}

	for i := range 1000 {
		_ = s.Put([]byte("key"), fmt.Appendf(nil, "value-%d", i))
	}

	if err := errors.Join(s.Compact(), s.Close()); err != nil {
		t.Fatal(err)
	}

	last := record.Record{Type: record.TypePut, Key: []byte("key"), Value: []byte("value-999")}

	if got, want := fileSize(t, path), int64(len(record.Encode(last))); got != want {
		t.Errorf("size = %d, want %d", got, want)
	}

	// Re-open so the value comes from the new file and not the old map
	s, err = store.OpenDurableStore(path, fast)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	if got, err := s.Get([]byte("key")); err != nil || string(got) != "value-999" {
		t.Errorf("Get() = %q, %v; want value-999", got, err)
	}
}

func TestOpenRemovesLeftoverTemp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	tmp := path + ".tmp"

	s, err := store.OpenDurableStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.Put([]byte("key"), []byte("value")), s.Close()); err != nil {
		t.Fatal(err)
	}

	// Fake crash halfway through compaction
	if err := os.WriteFile(tmp, []byte("half-written junk"), 0o644); err != nil {
		t.Fatal(err)
	}

	s, err = store.OpenDurableStore(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Error("leftover temp file was not removed")
	}
	if got, err := s.Get([]byte("key")); err != nil || string(got) != "value" {
		t.Errorf("Get() = %q, %v; want value", got, err)
	}
}
