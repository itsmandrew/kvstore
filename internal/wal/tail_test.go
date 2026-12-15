package wal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

// writeRecords appends n puts (k0/v0, k1/v1, ...) to a log in dir, then closes it.
func writeRecords(t *testing.T, dir string, n int, opts ...SegmentOption) {
	t.Helper()

	s, err := OpenDir(dir, opts...)
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	for i := 0; i < n; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
}

// chop removes the last n bytes of the file at path, like a crash mid-write.
func chop(t *testing.T, path string, n int64) {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error: %v", err)
	}
	if err := os.Truncate(path, info.Size()-n); err != nil {
		t.Fatalf("Truncate() error: %v", err)
	}
}

func TestReplayStopsAtTornTailOfNewestSegment(t *testing.T) {
	dir := t.TempDir()
	writeRecords(t, dir, 3)
	chop(t, segmentPath(dir, 1), 5) // the 3rd record is now cut off

	s, err := OpenDir(dir)
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	count := 0
	end, err := s.Replay(func(record.Record) error {
		count++
		return nil
	})
	if err != nil {
		t.Fatalf("Replay() error: %v", err)
	}

	if count != 2 {
		t.Errorf("Replay() gave %d records, want 2", count)
	}

	// Each record is 17 + 2 + 2 = 21 bytes, so two good ones end at byte 42
	if want := int64(2 * record.EncodedSize(2, 2)); end != want {
		t.Errorf("Replay() end = %d, want %d", end, want)
	}
}

func TestReplayFailsOnTornRecordInOlderSegment(t *testing.T) {
	dir := t.TempDir()
	// 21-byte records, rotating at 100 bytes: 5 records in segment 1, 5 in segment 2
	writeRecords(t, dir, 10, WithMaxSegmentSize(100))
	chop(t, segmentPath(dir, 1), 5) // only the newest segment may have a torn tail

	s, err := OpenDir(dir)
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	_, err = s.Replay(func(record.Record) error { return nil })
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Replay() error = %v, want %v", err, io.ErrUnexpectedEOF)
	}
}

func TestAppendAfterRecoverySurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	writeRecords(t, dir, 3)
	chop(t, segmentPath(dir, 1), 5) // the 3rd record is cut off

	// Recover: replay, then cut the torn bytes off
	s, err := OpenDir(dir)
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	end, err := s.Replay(func(record.Record) error { return nil })
	if err != nil {
		t.Fatalf("Replay() error: %v", err)
	}
	if err := s.Truncate(end); err != nil {
		t.Fatalf("Truncate() error: %v", err)
	}

	extra := record.Record{Type: record.TypePut, Key: []byte("k9"), Value: []byte("v9")}
	if _, err := s.Append(extra); err != nil {
		t.Fatalf("Append() error: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// Reopen: 2 good records from before, then the new one, and no error
	s, err = OpenDir(dir)
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var keys []string
	_, err = s.Replay(func(r record.Record) error {
		keys = append(keys, string(r.Key))
		return nil
	})
	if err != nil {
		t.Fatalf("Replay() after recovery error: %v", err)
	}

	if want := []string{"k0", "k1", "k9"}; !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
}
