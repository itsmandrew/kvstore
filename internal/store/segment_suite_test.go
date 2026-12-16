package store_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/store/storetest"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func countSegments(t *testing.T, dir string) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.log"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}
	return len(files)
}

func TestSegmentStore(t *testing.T) {
	storetest.RunStoreSuite(t, func(t *testing.T) store.Store {
		s, err := store.OpenSegmentStore(t.TempDir(), wal.WithSegmentSyncPolicy(wal.SyncNever))

		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	})
}

func TestSegmentStoreSmallSegments(t *testing.T) {
	storetest.RunStoreSuite(t, func(t *testing.T) store.Store {
		s, err := store.OpenSegmentStore(t.TempDir(),
			wal.WithSegmentSyncPolicy(wal.SyncNever),
			wal.WithMaxSegmentSize(2048))

		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	})
}

func TestSegmentStoreReopen(t *testing.T) {
	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir, wal.WithMaxSegmentSize(100))
		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	}

	s := open()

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

	s = open()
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

func TestSegmentStoreMergeShrinksTheLog(t *testing.T) {
	t.Skip("Merge is not implemented yet") // remove once SegmentStore.Merge works

	dir := t.TempDir()
	s, err := store.OpenSegmentStore(dir, wal.WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	// Overwrite 3 keys 30 times each: 90 puts, mostly dead records
	for round := 0; round < 30; round++ {
		for _, k := range []string{"a", "b", "c"} {
			if err := s.Put([]byte(k), []byte(fmt.Sprintf("v-%d", round))); err != nil {
				t.Fatalf("Put() error: %v", err)
			}
		}
	}

	before := countSegments(t, dir)
	if before < 10 {
		t.Fatalf("only %d segments before the merge, the test needs many", before)
	}

	if err := s.Merge(); err != nil {
		t.Fatalf("Merge() error: %v", err)
	}

	// One merged segment plus the active one
	if after := countSegments(t, dir); after > 2 {
		t.Errorf("%d segments after the merge, want at most 2 (was %d)", after, before)
	}

	for _, k := range []string{"a", "b", "c"} {
		got, err := s.Get([]byte(k))
		if err != nil || string(got) != "v-29" {
			t.Errorf("Get(%q) = %q, %v; want %q", k, got, err, "v-29")
		}
	}
}
