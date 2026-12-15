package wal

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
)

type syncFailFile struct {
	file
	writes int
}

func (f *syncFailFile) Write(p []byte) (int, error) {
	f.writes++
	return len(p), nil
}

func (f *syncFailFile) Sync() error { return errDisk }

func (f *syncFailFile) Close() error { return nil }

type faultFile struct {
	file
	writes int
	failOn int // Which write fails, counting from 1
	keep   int // Bytes of that write that still reach the disk
}

func (f *faultFile) Write(p []byte) (int, error) {
	f.writes++
	if f.writes == f.failOn {
		n, err := f.file.Write(p[:f.keep])
		if err != nil {
			return n, err
		}
		return n, errDisk
	}
	return f.file.Write(p)
}

func TestAppendRefusedAfterFailedWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}

	w, err := Open(path)

	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	w.f = &faultFile{file: w.f, failOn: 2, keep: 5}

	if err := w.Append(r); err != nil {
		t.Fatalf("first Append() error: %v", err)
	}

	if err := w.Append(r); !errors.Is(err, errDisk) {
		t.Fatalf("second Append() error = %v, want %v", err, errDisk)
	}

	if err := w.Append(r); !errors.Is(err, errDisk) {
		t.Errorf("Append() after a failed write = %v, want %v", err, errDisk)
	}

	_ = w.Close()

	// Log must still open: one good record and a torn tail
	w, err = Open(path)
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}

	t.Cleanup(func() { _ = w.Close() })

	count := 0
	_, err = w.Replay(func(record.Record) error {
		count++
		return nil
	})
	if err != nil || count != 1 {
		t.Errorf("Replay() = %d records, error %v; want 1, nil", count, err)
	}
}

func TestAppendRefusedAfterFailedSync(t *testing.T) {
	inner := &fakeFile{} // Records writes

	// Flake file fails only the first sync
	w := &WAL{f: &flakyFile{file: inner, failed: make(chan struct{})}}

	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}

	if err := w.Append(r); !errors.Is(err, errDisk) {
		t.Fatalf("first Append() error = %v, want %v", err, errDisk)
	}

	if err := w.Append(r); !errors.Is(err, errDisk) {
		t.Errorf("Append() after a failed sync = %v, want %v", err, errDisk)
	}

	if want := []string{"write"}; !slices.Equal(inner.calls, want) {
		t.Errorf("calls = %v, want %v (nothing written after the failure)", inner.calls, want)
	}

}

func TestSegmentedAppendRefusedAfterFailedWrite(t *testing.T) {
	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}

	s, err := OpenDir(t.TempDir())
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	s.f = &faultFile{file: s.f, failOn: 2, keep: 5}

	if _, err := s.Append(r); err != nil {
		t.Fatalf("first Append() error: %v", err)
	}

	if _, err := s.Append(r); !errors.Is(err, errDisk) {
		t.Fatalf("second Append() error = %v, want %v", err, errDisk)
	}

	if _, err := s.Append(r); !errors.Is(err, errDisk) {
		t.Errorf("Append() after a failed write = %v, want %v", err, errDisk)
	}
}

func TestSegmentedAppendRefusedAfterFailedSync(t *testing.T) {
	inner := &fakeFile{}

	// flaky files fails only the first sync
	s := &SegmentedWAL{f: &flakyFile{file: inner, failed: make(chan struct{})}}

	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}

	if _, err := s.Append(r); !errors.Is(err, errDisk) {
		t.Fatalf("first Append() error = %v, want %v", err, errDisk)
	}

	if _, err := s.Append(r); !errors.Is(err, errDisk) {
		t.Errorf("Append() after a failed sync = %v, want %v", err, errDisk)
	}

	if want := []string{"write"}; !slices.Equal(inner.calls, want) {
		t.Errorf("calls = %v, want %v (nothing written after the failure", inner.calls, want)
	}
}

func TestSegmentedAppendRefusedAfterFailedRotate(t *testing.T) {
	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}
	f := &syncFailFile{}

	// SyncNever so Append itself doesn't sync, only rotate does.
	// maxSize 1 makes every record fill the segment.
	s := &SegmentedWAL{f: f, maxSize: 1, policy: SyncNever}

	if _, err := s.Append(r); !errors.Is(err, errDisk) {
		t.Fatalf("first Append() error = %v, want %v", err, errDisk)
	}

	if _, err := s.Append(r); !errors.Is(err, errDisk) {
		t.Errorf("Append() after a failed rotate = %v, want %v", err, errDisk)
	}

	if f.writes != 1 {
		t.Errorf("writes = %d, want 1 (nothing written after a failed rotate)", f.writes)
	}
}

func TestSegmentedAppendReportsBackgroundSyncError(t *testing.T) {
	s := &SegmentedWAL{f: failingFile{}}
	WithSegmentSyncInterval(time.Millisecond)(s)
	s.startSyncLoop()

	t.Cleanup(func() { _ = s.Close() })

	r := record.Record{Type: record.TypePut, Key: []byte("a")}
	deadline := time.Now().Add(5 * time.Second)

	for time.Now().Before(deadline) {
		if _, err := s.Append(r); errors.Is(err, errDisk) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Append() never reported the background sync error")
}

func TestSegmentedCloseReportsBackgroundSyncError(t *testing.T) {
	f := &flakyFile{failed: make(chan struct{})}
	s := &SegmentedWAL{f: f}

	WithSegmentSyncInterval(time.Millisecond)(s)
	s.startSyncLoop()

	select {
	case <-f.failed:
	case <-time.After(5 * time.Second):
		t.Fatal("no background sync")
	}

	if err := s.Close(); !errors.Is(err, errDisk) {
		t.Errorf("Close() error = %v, want %v", err, errDisk)
	}
}
