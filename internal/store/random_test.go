package store_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

// TestDurableStoreRandomOps applies the same random operations to a MemStore
// (the reference) and a DurableStore, reopening the latter along the way.
func TestDurableStoreRandomOps(t *testing.T) {
	const (
		numOps      = 10_000
		numKeys     = 100 // few keys, so overwrites and deletes happen often
		reopenEvery = 1_000
		seed        = 1 // fixed, so a failure can be reproduced
	)

	rng := rand.New(rand.NewPCG(seed, seed))
	path := filepath.Join(t.TempDir(), "wal.log")

	mem := store.NewMemStore()
	durable, err := store.OpenDurableStore(path,
		wal.WithSyncPolicy(wal.SyncNever))

	if err != nil {
		t.Fatalf("OpenDurableStore() error: %v", err)
	}
	// A closure, so it closes whichever store is open when the test ends
	t.Cleanup(func() { _ = durable.Close() })

	for i := range numOps {
		key := fmt.Appendf(nil, "key-%d", rng.IntN(numKeys))

		if rng.IntN(3) == 0 { // about one in three operations is a delete
			if err := mem.Delete(key); err != nil {
				t.Fatalf("op %d: MemStore.Delete() error: %v", i, err)
			}
			if err := durable.Delete(key); err != nil {
				t.Fatalf("op %d: DurableStore.Delete() error: %v", i, err)
			}
		} else {
			value := fmt.Appendf(nil, "value-%d", i)
			if err := mem.Put(key, value); err != nil {
				t.Fatalf("op %d: MemStore.Put() error: %v", i, err)
			}
			if err := durable.Put(key, value); err != nil {
				t.Fatalf("op %d: DurableStore.Put() error: %v", i, err)
			}
		}

		if (i+1)%reopenEvery == 0 {
			if err := durable.Close(); err != nil {
				t.Fatalf("op %d: Close() error: %v", i, err)
			}
			durable, err = store.OpenDurableStore(path, wal.WithSyncPolicy(wal.SyncNever))
			if err != nil {
				t.Fatalf("op %d: reopen error: %v", i, err)
			}
			assertSameState(t, mem, durable, numKeys)
		}
	}
}

// assertSameState checks that both stores agree on every possible key.
func assertSameState(t *testing.T, want, got store.Store, numKeys int) {
	t.Helper()

	for k := range numKeys {
		key := fmt.Appendf(nil, "key-%d", k)
		wantVal, wantErr := want.Get(key)
		gotVal, gotErr := got.Get(key)

		if errors.Is(wantErr, store.ErrNotFound) != errors.Is(gotErr, store.ErrNotFound) {
			t.Fatalf("Get(%s) error = %v, want %v", key, gotErr, wantErr)
		}
		if !bytes.Equal(gotVal, wantVal) {
			t.Fatalf("Get(%s) = %q, want %q", key, gotVal, wantVal)
		}
	}
}
