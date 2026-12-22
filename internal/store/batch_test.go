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

func TestBatchAppliesAllOps(t *testing.T) {
	s, err := store.OpenSegmentStore(
		t.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever),
	)
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// "old" exists before the batch, which will delete it.
	if err := s.Put([]byte("old"), []byte("v1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	b := store.NewBatch()
	b.Put([]byte("a"), []byte("1"))
	b.Put([]byte("b"), []byte("2"))
	b.Delete([]byte("old"))

	// Building a batch must not touch the store.
	if _, err := s.Get([]byte("a")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(a) before Apply error = %v, want %v", err, store.ErrNotFound)
	}

	if got, err := s.Get([]byte("old")); err != nil || string(got) != "v1" {
		t.Errorf("Get(old) before Apply = %q, %v; want %q", got, err, "v1")
	}

	if err := s.Apply(b); err != nil {
		t.Fatalf("Apply() error: %v", err)
	}

	for k, want := range map[string]string{"a": "1", "b": "2"} {
		got, err := s.Get([]byte(k))
		if err != nil || string(got) != want {
			t.Errorf("Get(%q) after Apply = %q, %v; want %q", k, got, err, want)
		}
	}

	if _, err := s.Get([]byte("old")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(old) after Apply error = %v, want %v", err, store.ErrNotFound)
	}
}

func TestBatchFailedApplyAppliesNothing(t *testing.T) {
	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir,
			wal.WithSegmentSyncPolicy(wal.SyncNever))

		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	}

	s := open()

	// Keep exists before the batch and the batch trries to overwrite it.
	if err := s.Put([]byte("keep"), []byte("v1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	b := store.NewBatch()
	b.Put([]byte("a"), []byte("1"))
	b.Put([]byte("keep"), []byte("v2"))
	b.Put([]byte("big"), make([]byte, record.MaxRecordSize+1)) // fails in Append

	if err := s.Apply(b); !errors.Is(err, record.ErrTooLarge) {
		t.Fatalf("Apply() error = %v, want %v", err, record.ErrTooLarge)
	}

	check := func(s *store.SegmentStore, when string) {
		t.Helper()
		if _, err := s.Get([]byte("a")); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get(a) %s error = %v, want %v", when, err, store.ErrNotFound)
		}

		if got, err := s.Get([]byte("keep")); err != nil || string(got) != "v1" {
			t.Errorf("Get(keep) %s = %q, %v; want %q", when, got, err, "v1")
		}
	}

	check(s, "after failed Apply")

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s = open()
	t.Cleanup(func() { _ = s.Close() })
	check(s, "after reopen")
}

func TestBatchFailedApplyDoesNotLoseLaterPut(t *testing.T) {
	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir, wal.WithSegmentSyncPolicy(wal.SyncNever))

		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}

		return s
	}

	s := open()
	b := store.NewBatch()
	b.Put([]byte("a"), []byte("1"))
	b.Put([]byte("big"), make([]byte, record.MaxRecordSize+1)) // Fails in Append

	if err := s.Apply(b); !errors.Is(err, record.ErrTooLarge) {
		t.Fatalf("Apply() error = %v, want %v", err, record.ErrTooLarge)
	}

	// Normal write after failed batch must be durable.
	if err := s.Put([]byte("later"), []byte("x")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s = open()
	t.Cleanup(func() { _ = s.Close() })

	if got, err := s.Get([]byte("later")); err != nil || string(got) != "x" {
		t.Errorf("Get(later) after reopen = %q, %v; want %q", got, err, "x")
	}

	if _, err := s.Get([]byte("a")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get(a) after reopen error = %v, want %v", err, store.ErrNotFound)
	}
}

func TestTornBatchAcrossRotationIsDropped(t *testing.T) {
	dir := t.TempDir()
	opts := []wal.SegmentOption{
		wal.WithSegmentSyncPolicy(wal.SyncNever),
		wal.WithMaxSegmentSize(100),
	}

	// Write a torn batch straight into the log: Begin and ops, no Commit
	// with sements small enough that the log rotates mid-batch

	w, err := wal.OpenDir(dir, opts...)
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	app := func(r record.Record) {
		t.Helper()
		if _, err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}
	app(record.Record{Type: record.TypePut, Key: []byte("keep"), Value: []byte("v1")})
	app(record.Record{Type: record.TypeBatchBegin})

	for i := range 10 {
		app(record.Record{Type: record.TypePut,
			Key: fmt.Appendf(nil, "k%d", i), Value: make([]byte, 20)})
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if n := countSegments(t, dir); n < 3 {
		t.Fatalf("segments = %d, want the batch to span several", n)
	}

	s, err := store.OpenSegmentStore(dir, opts...)
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	if got, err := s.Get([]byte("keep")); err != nil || string(got) != "v1" {
		t.Errorf("Get(keep) = %q, %v; want %q", got, err, "v1")
	}

	for i := range 10 {
		if _, err := s.Get(fmt.Appendf(nil, "k%d", i)); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get(k%d) error = %v, want %v", i, err, store.ErrNotFound)
		}
	}

	if err := s.Put([]byte("later"), []byte("x")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s, err = store.OpenSegmentStore(dir, opts...)
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if got, err := s.Get([]byte("later")); err != nil || string(got) != "x" {
		t.Errorf("Get(later) after reopen = %q, %v; want %q", got, err, "x")
	}
}

func TestBatchCrashAtEveryOffset(t *testing.T) {
	recs := []record.Record{
		{Type: record.TypePut, Key: []byte("base"), Value: []byte("0")},
		{Type: record.TypeBatchBegin},
		{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")},
		{Type: record.TypePut, Key: []byte("b"), Value: []byte("2")},
		{Type: record.TypeDelete, Key: []byte("base")},
		{Type: record.TypeBatchCommit},
	}

	var log []byte
	var ends []int

	for _, r := range recs {
		log = append(log, record.Encode(r)...)
		ends = append(ends, len(log))
	}

	baseEnd, commitEnd := ends[0], ends[len(ends)-1]
	for cut := 0; cut <= len(log); cut++ {
		t.Run(fmt.Sprintf("cut=%d", cut), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "000001.log"), log[:cut], 0o644); err != nil {
				t.Fatalf("WriteFile() error: %v", err)
			}
			var want map[string]string
			switch {
			case cut >= commitEnd: // Whole batch survived
				want = map[string]string{"a": "1", "b": "2"}
			case cut >= baseEnd:
				want = map[string]string{"base": "0"}
			default:
				want = map[string]string{}
			}

			check := func(s *store.SegmentStore, when string) {
				t.Helper()
				for _, k := range []string{"base", "a", "b", "z"} {
					got, err := s.Get([]byte(k))
					w, ok := want[k]
					switch {
					case ok && (err != nil || string(got) != w):
						t.Errorf("%s: Get(%q) = %q, %v; want %q", when, k, got, err, w)
					case !ok && !errors.Is(err, store.ErrNotFound):
						t.Errorf("%s: Get(%q) = %q, %v; want ErrNotFound", when, k, got, err)
					}
				}
			}
			open := func() *store.SegmentStore {
				s, err := store.OpenSegmentStore(dir, wal.WithSegmentSyncPolicy(wal.SyncNever))
				if err != nil {
					t.Fatalf("OpenSegmentStore() error: %v", err)
				}
				return s
			}

			s := open()
			check(s, "after crash")

			// Write after recovery must survive a reopen too.
			if err := s.Put([]byte("z"), []byte("9")); err != nil {
				t.Fatalf("Put() error: %v", err)
			}

			want["z"] = "9"
			if err := s.Close(); err != nil {
				t.Fatalf("Close() error: %v", err)
			}

			s = open()
			t.Cleanup(func() { _ = s.Close() })

			check(s, "after reopen")
		})
	}
}
