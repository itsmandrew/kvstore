package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/store/storetest"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func TestMemtableStore(t *testing.T) {
	storetest.RunStoreSuite(t, func(t *testing.T) store.Store {
		s, err := store.OpenMemtableStore(filepath.Join(t.TempDir(), "wal.log"),
			wal.WithSyncPolicy(wal.SyncNever))

		if err != nil {
			t.Fatalf("OpenMemtableStore() error: %v", err)
		}
		return s
	})
}

func TestMemtableStoreReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")

	s, err := store.OpenMemtableStore(path)
	if err != nil {
		t.Fatalf("OpenMemtableStore() error: %v", err)
	}

	for _, k := range []string{"a", "b", "c"} {
		if err := s.Put([]byte(k), []byte("old-"+k)); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
	}

	if err := s.Put([]byte("a"), []byte("new")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	if err := s.Delete([]byte("b")); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s, err = store.OpenMemtableStore(path)
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	for k, want := range map[string]string{"a": "new", "c": "old-c"} {
		got, err := s.Get([]byte(k))
		if err != nil || string(got) != want {
			t.Errorf("Get(%q) = %q, %v; want %q", k, got, err, want)
		}
	}

	if _, err := s.Get([]byte("b")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(b) error = %v, want %v", err, store.ErrNotFound)
	}
}
