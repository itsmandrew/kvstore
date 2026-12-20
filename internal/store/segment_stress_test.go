package store_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

// Each writer owns its keys (a per-goroutine prefix), so it can check every
// Get against its own map without any shared oracle. A merger runs Merge in a
// loop the whole time, so rotation and merge race against the writers.
func TestSegmentStoreStress(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test, about 10 s")
	}

	const (
		writers    = 64
		opsPerG    = 300
		keysPerG   = 10
		maxSegment = 2048
	)

	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir,
			wal.WithSegmentSyncPolicy(wal.SyncNever),
			wal.WithMaxSegmentSize(maxSegment))
		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	}

	s := open()

	// models[i] is the expected final state of writer i's keys.
	models := make([]map[string]string, writers)

	stop := make(chan struct{})
	var mergeWG sync.WaitGroup
	mergeWG.Add(1)
	go func() {
		defer mergeWG.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := s.Merge(); err != nil {
				t.Errorf("Merge() error: %v", err)
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for i := range writers {
		models[i] = make(map[string]string)
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(i), 1))
			model := models[i]

			for j := range opsPerG {
				key := fmt.Sprintf("g%d-key-%d", i, rng.IntN(keysPerG))

				switch rng.IntN(3) {
				case 0, 1: // put
					value := fmt.Sprintf("value-%d-%d", i, j)
					if err := s.Put([]byte(key), []byte(value)); err != nil {
						t.Errorf("Put(%q) error: %v", key, err)
						return
					}
					model[key] = value
				case 2: // delete
					if err := s.Delete([]byte(key)); err != nil {
						t.Errorf("Delete(%q) error: %v", key, err)
						return
					}
					delete(model, key)
				}

				checkKey(t, s, key, model)
			}
		}()
	}
	wg.Wait()
	close(stop)
	mergeWG.Wait()

	if t.Failed() {
		_ = s.Close()
		return
	}

	// One last merge, then reopen: the rebuilt index must match every model.
	if err := s.Merge(); err != nil {
		t.Fatalf("final Merge() error: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s = open()
	t.Cleanup(func() { _ = s.Close() })

	for i := range writers {
		for k := range keysPerG {
			checkKey(t, s, fmt.Sprintf("g%d-key-%d", i, k), models[i])
		}
	}
}

// checkKey asserts the store agrees with the model for one key.
func checkKey(t *testing.T, s *store.SegmentStore, key string, model map[string]string) {
	t.Helper()
	got, err := s.Get([]byte(key))
	want, ok := model[key]
	switch {
	case !ok && !errors.Is(err, store.ErrNotFound):
		t.Errorf("Get(%q) = %q, %v; want ErrNotFound", key, got, err)
	case ok && (err != nil || string(got) != want):
		t.Errorf("Get(%q) = %q, %v; want %q", key, got, err, want)
	}
}
