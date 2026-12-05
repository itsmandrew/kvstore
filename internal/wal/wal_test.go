package wal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

func TestAppendThenReplayAfterReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	want := []record.Record{
		{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")},
		{Type: record.TypePut, Key: []byte("b"), Value: []byte("2")},
		{Type: record.TypeDelete, Key: []byte("a")},
	}

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	for _, r := range want {
		if err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	w, err = Open(path)
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}

	defer func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close() error: %v", err)
		}
	}()

	var got []record.Record
	err = w.Replay(func(r record.Record) error {
		got = append(got, r)
		return nil
	})

	if err != nil {
		t.Fatalf("Replay() error: %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("replayed %d records, want %d", len(got), len(want))
	}

	for i := range want {
		if got[i].Type != want[i].Type || !bytes.Equal(got[i].Key,
			want[i].Key) || !bytes.Equal(got[i].Value, want[i].Value) {
			t.Errorf("record %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

type fakeFile struct {
	file  // supplies methods we don't override
	calls []string
}

func (f *fakeFile) Write(p []byte) (int, error) {
	f.calls = append(f.calls, "write")
	return len(p), nil
}

func (f *fakeFile) Sync() error {
	f.calls = append(f.calls, "sync")
	return nil
}

func TestAppendSyncs(t *testing.T) {
	f := &fakeFile{}
	w := &WAL{f: f}

	if err := w.Append(record.Record{Type: record.TypePut, Key: []byte("a")}); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	if want := []string{"write", "sync"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}
}

func TestAppendSyncNever(t *testing.T) {
	f := &fakeFile{}
	w := &WAL{f: f, policy: SyncNever}

	if err := w.Append(record.Record{Type: record.TypePut, Key: []byte("a")}); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	if want := []string{"write"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}
}

func TestOpenWithSyncPolicy(t *testing.T) {
	w, err := Open(filepath.Join(t.TempDir(), "wal.log"), WithSyncPolicy(SyncNever))

	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })

	if w.policy != SyncNever {
		t.Errorf("policy = %v, want %v", w.policy, SyncNever)
	}
}

func TestAppendWritesEncodedRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	first := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}
	second := record.Record{Type: record.TypeDelete, Key: []byte("a")}

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	for _, r := range []record.Record{first, second} {
		if err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	want := append(record.Encode(first), record.Encode(second)...)

	if !bytes.Equal(got, want) {
		t.Errorf("file contents = %x, want %x", got, want)
	}
}

func TestOpenAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Errorf("Open() did not create the file: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	if err := w.Close(); err == nil {
		t.Errorf("second Close() = nil, want error")
	}
}

func TestAppendRejectsTooLarge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })

	r := record.Record{Type: record.TypePut, Value: make([]byte, record.MaxRecordSize+1)}
	if err := w.Append(r); !errors.Is(err, record.ErrTooLarge) {
		t.Errorf("Append() error = %v, want %v", err, record.ErrTooLarge)
	}

	// A rejected record must leave nothing in the log
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error: %v", err)
	}
	if info.Size() != 0 {
		t.Errorf("file size = %d, want 0", info.Size())
	}
}
