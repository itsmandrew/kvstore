package store_test

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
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

func TestPutAfterCloseReturnsErrClosed(t *testing.T) {
	s, err := store.OpenSegmentStore(t.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever))

	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	if err := s.Put([]byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	if err := s.Put([]byte("b"), []byte("2")); !errors.Is(err, store.ErrClosed) {
		t.Errorf("Put() after Close error = %v, want %v", err, store.ErrClosed)
	}

	if err := s.Close(); err != nil {
		t.Errorf("second Close() error: %v", err)
	}
}

func TestCloseWhilePutsAreInFlight(t *testing.T) {
	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir, wal.WithSegmentSyncPolicy(wal.SyncNever))
		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	}

	s := open()

	const writers = 64
	results := make([]error, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = s.Put(fmt.Appendf(nil, "key-%d", i), []byte("v"))
		}()
	}

	if err := s.Close(); err != nil { // races with the Puts above
		t.Fatalf("Close() error: %v", err)
	}
	wg.Wait()

	s = open()
	t.Cleanup(func() { _ = s.Close() })

	for i, err := range results {
		key := fmt.Appendf(nil, "key-%d", i)
		_, getErr := s.Get(key)
		switch {
		case err == nil && getErr != nil:
			t.Errorf("Put(%s) returned nil but Get after reopen = %v", key, getErr)
		case errors.Is(err, store.ErrClosed) && !errors.Is(getErr, store.ErrNotFound):
			t.Errorf("Put(%s) returned ErrClosed but Get after reopen = %v", key, getErr)
		case err != nil && !errors.Is(err, store.ErrClosed):
			t.Errorf("Put(%s) error = %v, want nil or ErrClosed", key, err)
		}
	}
}

func TestCloseStopsTheWorker(t *testing.T) {
	before := runtime.NumGoroutine()

	s, err := store.OpenSegmentStore(t.TempDir(), wal.WithSegmentSyncPolicy(wal.SyncNever))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}
	if err := s.Put([]byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines: %d before, %d after Close; the worker is still running", before, after)
	}
}

func TestConcurrentDeletesShareFsyncs(t *testing.T) {
	var syncs atomic.Int64
	slowDisk := func() {
		syncs.Add(1)
		time.Sleep(5 * time.Millisecond)
	}

	s, err := store.OpenSegmentStore(t.TempDir(),
		wal.WithSegmentSyncHook(slowDisk))

	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	const writers = 64
	for i := range writers {
		if err := s.Put(fmt.Appendf(nil, "key-%d", i), []byte("v")); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
	}
	syncs.Store(0) // Count only the deletes

	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := fmt.Appendf(nil, "key-%d", i)
			if err := s.Delete(key); err != nil {
				t.Errorf("Delete(%s) error: %v", key, err)
			}
		}()
	}
	wg.Wait()

	for i := range writers {
		key := fmt.Appendf(nil, "key-%d", i)
		if _, err := s.Get(key); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get(%s) after Delete error = %v, want %v", key, err, store.ErrNotFound)
		}
	}

	if n := syncs.Load(); n > 16 {
		t.Errorf("fsyncs = %d for %d deletes, want at most 16 (deletes should share fsyncs)", n, writers)
	}
}

func TestConcurrentAppliesShareFsyncs(t *testing.T) {
	var syncs atomic.Int64
	slowDisk := func() {
		syncs.Add(1)
		time.Sleep(5 * time.Millisecond)
	}

	dir := t.TempDir()
	s, err := store.OpenSegmentStore(dir, wal.WithSegmentSyncHook(slowDisk))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	const writers = 64
	suffixes := []string{"a", "b", "c"}

	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := store.NewBatch()
			for _, sfx := range suffixes {
				b.Put(fmt.Appendf(nil, "g%d-%s", i, sfx), fmt.Appendf(nil, "v%d-%s", i, sfx))
			}
			if err := s.Apply(b); err != nil {
				t.Errorf("Apply() error: %v", err)
			}
		}()
	}
	wg.Wait()
	check := func(s *store.SegmentStore, when string) {
		t.Helper()
		for i := range writers {
			for _, sfx := range suffixes {
				key := fmt.Appendf(nil, "g%d-%s", i, sfx)
				want := fmt.Sprintf("v%d-%s", i, sfx)
				if got, err := s.Get(key); err != nil || string(got) != want {
					t.Errorf("%s: Get(%s) = %q, %v; want %q", when, key, got, err, want)
				}
			}
		}
	}
	check(s, "after Apply")

	if n := syncs.Load(); n > 16 {
		t.Errorf("fsyncs = %d for %d batches, want at most 16 (batches should share fsyncs)", n, writers)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s, err = store.OpenSegmentStore(dir, wal.WithSegmentSyncPolicy(wal.SyncNever))
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	check(s, "after reopen")
}

func TestBatchesStayContiguousInTheLog(t *testing.T) {
	dir := t.TempDir()
	s, err := store.OpenSegmentStore(dir, wal.WithSegmentSyncHook(func() { time.Sleep(2 * time.Millisecond) }))

	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	const n = 64
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(2)
		go func() { // Batch of 3 ops, keys "b<i>-<j>"
			defer wg.Done()
			b := store.NewBatch()
			for j := range 3 {
				b.Put(fmt.Appendf(nil, "b%d-%d", i, j), []byte("v"))
			}
			if err := s.Apply(b); err != nil {
				t.Errorf("Apply() error: %v", err)
			}
		}()

		go func() {
			defer wg.Done()
			if err := s.Put(fmt.Appendf(nil, "p%d", i), []byte("v")); err != nil {
				t.Errorf("Put() error: %v", err)
			}
		}()
	}
	wg.Wait()
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// Read the raw log and walk it as a small state machine.
	w, err := wal.OpenDir(dir, wal.WithSegmentSyncPolicy(wal.SyncNever))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = w.Close() })

	var (
		inBatch        bool
		owner          string // key prefix of the batch we are inside, e.g. "b7"
		batches, puts  int
		opsInThisBatch int
	)

	_, err = w.Replay(func(r record.Record) error {
		switch r.Type {
		case record.TypeBatchBegin:
			if inBatch {
				t.Errorf("Begin inside an open batch (owner %s)", owner)
			}
			inBatch, owner, opsInThisBatch = true, "", 0
		case record.TypeBatchCommit:
			if !inBatch {
				t.Errorf("Commit with no open batch")
			}
			if opsInThisBatch != 3 {
				t.Errorf("batch %s has %d ops, want 3", owner, opsInThisBatch)
			}
			inBatch = false
			batches++
		case record.TypePut:
			prefix, _, _ := strings.Cut(string(r.Key), "-")
			switch {
			case inBatch && owner == "":
				owner = prefix
				opsInThisBatch++
			case inBatch && prefix == owner:
				opsInThisBatch++
			case inBatch:
				t.Errorf("key %q sits inside batch %q", r.Key, owner)
			default:
				puts++
			}
		}
		return nil
	})

	if err != nil {
		t.Fatalf("Replay() error: %v", err)
	}

	if inBatch {
		t.Errorf("log ends inside an open batch")
	}

	if batches != n || puts != n {
		t.Errorf("batches = %d, puts = %d; want %d and %d", batches, puts, n, n)
	}
}

func TestFailedFsyncFailsTheWholeGroup(t *testing.T) {
	errDisk := errors.New("disk on fire")
	var fail atomic.Bool

	dir := t.TempDir()
	s, err := store.OpenSegmentStore(dir,
		wal.WithSegmentSyncHook(func() { time.Sleep(2 * time.Millisecond) }), // let a group form
		wal.WithSegmentSyncFault(func() error {
			if fail.Load() {
				return errDisk
			}
			return nil
		}))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	if err := s.Put([]byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put(a) error: %v", err)
	}

	fail.Store(true)

	const writers = 16
	errs := make([]error, writers)

	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = s.Put(fmt.Appendf(nil, "key-%d", i), []byte("v"))
		}()
	}
	wg.Wait()

	// Every writer is told the write failed, and none is visible.
	for i, err := range errs {
		if !errors.Is(err, errDisk) {
			t.Errorf("Put(key-%d) error = %v, want %v", i, err, errDisk)
		}

		if _, err := s.Get(fmt.Appendf(nil, "key-%d", i)); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get(key-%d) after failed fsync error = %v, want %v", i, err, store.ErrNotFound)
		}
	}

	// Log is poisoned: even with the disk "fixed", writes are refused.
	fail.Store(false)
	if err := s.Put([]byte("later"), []byte("x")); err == nil {
		t.Errorf("Put(later) after a failed fsync succeeded, want an error")
	}

	// Data acknowledged before the failure is still there.
	if got, err := s.Get([]byte("a")); err != nil || string(got) != "1" {
		t.Errorf("Get(a) = %q, %v; waqnt %q", got, err, "1")
	}

	_ = s.Close()

	// Reopen: store opens, keeps "a", and never saw "later"
	s, err = store.OpenSegmentStore(dir, wal.WithSegmentSyncPolicy(wal.SyncNever))
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if got, err := s.Get([]byte("a")); err != nil || string(got) != "1" {
		t.Errorf("Get(a) after reopen = %q, %v; want %q", got, err, "1")
	}

	if _, err := s.Get([]byte("later")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(later) after reopen error = %v, want %v", err, store.ErrNotFound)
	}
}
