package wal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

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
	_, err = w.Replay(func(r record.Record) error {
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

var errDisk = errors.New("disk failed")

type failingFile struct{ file }

func (failingFile) Write(p []byte) (int, error) { return len(p), nil }

func (failingFile) Sync() error { return errDisk }

func (failingFile) Close() error { return nil }

type flakyFile struct {
	file
	calls  int
	failed chan struct{}
}

type fakeFile struct {
	file  // supplies methods we don't override
	calls []string
}

type signalFile struct {
	file
	synced chan struct{}
}

func (f *flakyFile) Sync() error {
	f.calls++
	if f.calls == 1 {
		close(f.failed)
		return errDisk
	}
	return nil
}

func (f *flakyFile) Close() error { return nil }

func (f *signalFile) Sync() error {
	select {
	case f.synced <- struct{}{}:
	default: // signal is waiting
	}
	return nil
}

func (f *signalFile) Close() error { return nil }

func (f *fakeFile) Write(p []byte) (int, error) {
	f.calls = append(f.calls, "write")
	return len(p), nil
}

func (f *fakeFile) Sync() error {
	f.calls = append(f.calls, "sync")
	return nil
}

func TestSyncIntervalSyncsUntilClose(t *testing.T) {
	f := &signalFile{synced: make(chan struct{}, 1)}
	w := &WAL{f: f}

	WithSyncInterval(time.Millisecond)(w)
	w.startSyncLoop()

	select {
	case <-f.synced:
	case <-time.After(5 * time.Second):
		t.Fatal("no background sync")
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	select { // Clear any signal sent before Close returned
	case <-f.synced:
	default:
	}

	select {
	case <-f.synced:
		t.Error("synced after Close: goroutine still running")
	case <-time.After(20 * time.Millisecond):
	}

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

func TestAppendSyncIntervalDoesNotSyncInLine(t *testing.T) {
	f := &fakeFile{}
	w := &WAL{f: f}

	WithSyncInterval(time.Hour)(w) // Apply the option directly
	if err := w.Append(record.Record{Type: record.TypePut, Key: []byte("a")}); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	if want := []string{"write"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}

	if w.interval != time.Hour {
		t.Errorf("interval = %v, want %v", w.interval, time.Hour)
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

func TestOpenRejectsNonPositiveInterval(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		w, err := Open(filepath.Join(t.TempDir(), "wal.log"), WithSyncInterval(d))

		if err == nil {
			_ = w.Close()
			t.Errorf("Open() with interval %v: error = nil, want error", d)
		}
	}
}

func TestAppendReportsBackgroundSyncError(t *testing.T) {
	w := &WAL{f: failingFile{}}
	WithSyncInterval(time.Millisecond)(w)
	w.startSyncLoop()

	t.Cleanup(func() { _ = w.Close() })

	r := record.Record{Type: record.TypePut, Key: []byte("a")}
	deadline := time.Now().Add(5 * time.Second)

	for time.Now().Before(deadline) {
		if err := w.Append(r); errors.Is(err, errDisk) {
			return
		}
		time.Sleep(time.Millisecond) // give the sync loop a chance to run
	}
	t.Fatal("Append() never reported the background sync error")
}

func TestCloseReportsBackgroundSyncError(t *testing.T) {
	f := &flakyFile{failed: make(chan struct{})}
	w := &WAL{f: f}

	WithSyncInterval(time.Millisecond)(w)
	w.startSyncLoop()

	select {
	case <-f.failed: // Wait for background failure
	case <-time.After(5 * time.Second):
		t.Fatal("no background sync")
	}

	if err := w.Close(); !errors.Is(err, errDisk) {
		t.Errorf("Close() error = %v, want %v", err, errDisk)
	}
}

func TestReplayStopsAtTornTail(t *testing.T) {
	first := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}
	second := record.Record{Type: record.TypePut, Key: []byte("b"), Value: []byte("2")}

	data := append(record.Encode(first), record.Encode(second)[:5]...)
	path := filepath.Join(t.TempDir(), "wal.log")

	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = w.Close() })

	var got []record.Record

	end, err := w.Replay(func(r record.Record) error {
		got = append(got, r)
		return nil
	})

	if err != nil {
		t.Fatalf("Replay() error: %v", err)
	}

	if len(got) != 1 {
		t.Errorf("replayed %d records, want 1", len(got))
	}

	if want := int64(len(record.Encode(first))); end != want {
		t.Errorf("end = %d, want %d", end, want)
	}

}

func TestTruncateCutsTheLog(t *testing.T) {
	first := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}
	second := record.Record{Type: record.TypePut, Key: []byte("b"), Value: []byte("2")}
	third := record.Record{Type: record.TypePut, Key: []byte("c"), Value: []byte("3")}
	path := filepath.Join(t.TempDir(), "wal.log")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	// Append first, second: file: [first][second]
	for _, r := range []record.Record{first, second} {
		if err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	// Truncating cuts a file shorter: file: [first]
	if err := w.Truncate(int64(len(record.Encode(first)))); err != nil {
		t.Fatalf("Truncate() error: %v", err)
	}

	// Appending third, file: [first][third]
	if err := w.Append(third); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	// Close, read the bytes
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	want := append(record.Encode(first), record.Encode(third)...)
	if !bytes.Equal(got, want) {
		t.Errorf("file contents = %x, want %x", got, want)
	}
}
