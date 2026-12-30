package store_test

import (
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
