package store_test

import (
	"errors"
	"fmt"
	"os"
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

func TestMergeCopiesLiveRecordsIntoTheNewestClosedSegment(t *testing.T) {
	dir := t.TempDir()
	s, err := store.OpenSegmentStore(dir, wal.WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// 10 puts of 21 bytes: seg 1 and 2 fill up, seg 3 is active
	for i := 0; i < 10; i++ {
		key := fmt.Sprintf("k%d", i)
		if err := s.Put([]byte(key), []byte(fmt.Sprintf("v%d", i))); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
	}

	// Overwrite k0, its old record in segment 1 is now dead, the new one is in seg 3
	if err := s.Put([]byte("k0"), []byte("w0")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	if err := s.Merge(); err != nil {
		t.Fatalf("Merge() error: %v", err)
	}

	// Segment 2 now holds the 9 live records from segements 1 and 2
	info, err := os.Stat(filepath.Join(dir, "000002.log"))
	if err != nil {
		t.Fatalf("Stat() error: %v", err)
	}
	if want := int64(9 * 21); info.Size() != want {
		t.Errorf("segment 2 is %d bytes after the merge, want %d", info.Size(), want)
	}

	// Every key still returns its latest value
	for i := 0; i < 10; i++ {
		key, want := fmt.Sprintf("k%d", i), fmt.Sprintf("v%d", i)
		if i == 0 {
			want = "w0"
		}
		got, err := s.Get([]byte(key))
		if err != nil || string(got) != want {
			t.Errorf("Get(%q) = %q, %v; want %q", key, got, err, want)
		}
	}

}

func TestMergeCrashBeforeDeletingOldSegments(t *testing.T) {
	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir, wal.WithMaxSegmentSize(100))
		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	}

	s := open()

	put := func(k, v string) {
		if err := s.Put([]byte(k), []byte(v)); err != nil {
			t.Fatalf("Put(%q) error: %v", k, err)
		}
	}

	// fill adds filler puts until the log has "until" segments
	fill := func(prefix string, until int) {
		for i := 0; countSegments(t, dir) < until; i++ {
			put(fmt.Sprintf("%s%d", prefix, i), "x")
		}
	}

	put("b", "1") // segment 1
	fill("x", 2)  // fills segment 1, then segment 2 starts

	if err := s.Delete([]byte("b")); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	fill("y", 3)     // fills segment 2, then segment 3
	put("keep", "1") // segment 3, the active one

	segment1 := filepath.Join(dir, "000001.log")
	saved, err := os.ReadFile(segment1)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	if err := s.Merge(); err != nil {
		t.Fatalf("Merge() error: %v", err)
	}

	// Crash before old segments were deleted would have left segment 1 on disk
	// to the clean file. Put it back.

	if err := os.WriteFile(segment1, saved, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s = open()
	t.Cleanup(func() { _ = s.Close() })

	if got, err := s.Get([]byte("b")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted key b came back: Get(b) = %q, %v", got, err)
	}

	if got, err := s.Get([]byte("keep")); err != nil || string(got) != "1" {
		t.Errorf("Get(keep) = %q, %v; want %q", got, err, "1")
	}
}

func TestFailedMergeLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	s, err := store.OpenSegmentStore(dir, wal.WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	// 10 puts of 21 bytes: k0-k4 in segment 1, k5-k9 in segment2, seg3 is active
	for i := 0; i < 10; i++ {
		if err := s.Put([]byte(fmt.Sprintf("k%d", i)), []byte(fmt.Sprintf("v%d", i))); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
	}

	// Break the merge: segment 1 holds live records, and now it can't be read
	if err := os.Remove(filepath.Join(dir, "000001.log")); err != nil {
		t.Fatalf("Remove() error: %v", err)
	}

	if err := s.Merge(); err == nil {
		t.Fatal("Merge() succeeded, want an error")
	}

	// Failed merge must clean up after itself
	tmps, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}

	if len(tmps) != 0 {
		t.Errorf("failed merge left temp files behind: %v", tmps)
	}

	// And the index is untouched: keys in the intact segments still work
	got, err := s.Get([]byte("k5"))
	if err != nil || string(got) != "v5" {
		t.Errorf("Get(k5) = %q, %v; want %q", got, err, "v5")
	}
}

func TestLeftoverTempFileIsIgnored(t *testing.T) {
	dir := t.TempDir()
	open := func() *store.SegmentStore {
		s, err := store.OpenSegmentStore(dir, wal.WithMaxSegmentSize(100))

		if err != nil {
			t.Fatalf("OpenSegmentStore() error: %v", err)
		}
		return s
	}

	s := open()
	for i := 0; i < 10; i++ {
		if err := s.Put([]byte(fmt.Sprintf("k%d", i)), []byte(fmt.Sprintf("v%d", i))); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// Crash in the middle of a merge leaves a half-written scratch file
	if err := os.WriteFile(filepath.Join(dir, "000002.log.tmp"), []byte("junk"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	s = open()
	t.Cleanup(func() { _ = s.Close() })

	check := func(when string) {
		for i := 0; i < 10; i++ {
			want := fmt.Sprintf("v%d", i)
			got, err := s.Get([]byte(fmt.Sprintf("k%d", i)))
			if err != nil || string(got) != want {
				t.Errorf("%s: Get(k%d) = %q, %v; want %q", when, i, got, err, want)
			}
		}
	}

	check("after reopening with a junk file")

	// Next merge overwrites the junk and finishes normally
	if err := s.Merge(); err != nil {
		t.Fatalf("Merge() error: %v", err)
	}

	check("after the merge")

	tmps, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}

	if len(tmps) != 0 {
		t.Errorf("temp files left after the merge: %v", tmps)
	}
}
