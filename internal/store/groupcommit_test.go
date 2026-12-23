package store_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func TestConcurrentPutsShareFsyncs(t *testing.T) {
	var syncs atomic.Int64
	slowDisk := func() {
		syncs.Add(1)
		time.Sleep(5 * time.Millisecond)
	}

	s, err := store.OpenSegmentStore(t.TempDir(), wal.WithSegmentSyncHook(slowDisk))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	const writers = 64
	var wg sync.WaitGroup

	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := fmt.Appendf(nil, "key-%d", i)
			if err := s.Put(key, []byte("v")); err != nil {
				t.Errorf("Put(%s) error: %v", key, err)
			}
		}()
	}
	wg.Wait()

	for i := range writers {
		key := fmt.Appendf(nil, "key-%d", i)
		if got, err := s.Get(key); err != nil || string(got) != "v" {
			t.Errorf("Get(%s) = %q, %v; want %q", key, got, err, "v")
		}
	}

	if n := syncs.Load(); n > 16 {
		t.Errorf("fsyncs = %d for %d writers, want at most 16 (writes should share fsyncs)", n, writers)
	}
}
