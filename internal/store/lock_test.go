package store_test

import (
	"errors"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func TestOpenFailsWhileAnotherStoreHasTheFolder(t *testing.T) {
	dir := t.TempDir()

	first, err := store.OpenSegmentStore(dir)
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	// Second store on the same folder must be refused.
	second, err := store.OpenSegmentStore(dir)
	if !errors.Is(err, wal.ErrLocked) {
		if err == nil {
			_ = second.Close()
		}
		t.Fatalf("second OpenSegmentStore() error = %v, want %v", err, wal.ErrLocked)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	third, err := store.OpenSegmentStore(dir)
	if err != nil {
		t.Fatalf("OpenSegmentStore() after Close error: %v", err)
	}

	if err := third.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
}
