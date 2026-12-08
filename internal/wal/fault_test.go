package wal

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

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
