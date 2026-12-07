package store_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

// How This Test Works
// 1. Encode four records into one byte slice, and note where each ends
// 2. For every cut length, write only the first cut bytes to a file. That fakes a crash
// at that point.
// 3. Open a store on it.
// 4. Compare with a MemStore that holds only the records ending before the cut.

func TestRecoverFromTruncationAtEveryOffset(t *testing.T) {
	recs := []record.Record{
		{Type: record.TypePut, Key: []byte("key-0"), Value: []byte("a")},
		{Type: record.TypePut, Key: []byte("key-1"), Value: []byte("bb")},
		{Type: record.TypeDelete, Key: []byte("key-0")},
		{Type: record.TypePut, Key: []byte("key-2"), Value: []byte("")},
	}

	// Build the full log in memory, like a real file
	var log []byte
	var ends []int

	for _, r := range recs {
		log = append(log, record.Encode(r)...)
		ends = append(ends, len(log))
	}

	// Try every possible crash point: after 0 bytes, 1 byte, 2 bytes, up to the full log
	for cut := 0; cut <= len(log); cut++ {
		// Make each cut its own mini-test, named cut=17 and so on, so a failure tells you which one.
		t.Run(fmt.Sprintf("cut=%d", cut), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "wal.log")

			// Make a fresh temporary file and write only the first cut bytes, "crashed" log.
			if err := os.WriteFile(path, log[:cut], 0o644); err != nil {
				t.Fatalf("WriteFile() error: %v", err)
			}

			// Open a store on the damaged log. Opening must not fail.
			got, err := store.OpenDurableStore(path, wal.WithSyncPolicy(wal.SyncNever))
			if err != nil {
				t.Fatalf("OpenDurableStore() error: %v", err)
			}
			t.Cleanup(func() { _ = got.Close() })

			// Expected state: only the records that fit entirely before the cut
			want := store.NewMemStore()
			for i, r := range recs {
				if ends[i] > cut {
					break
				}
				switch r.Type {
				case record.TypePut:
					_ = want.Put(r.Key, r.Value)
				case record.TypeDelete:
					_ = want.Delete(r.Key)
				}
			}
			assertSameState(t, want, got, 3)
		})
	}
}

func TestAppendAfterRecoverySurvivesReopen(t *testing.T) {
	recs := []record.Record{
		{Type: record.TypePut, Key: []byte("key-0"), Value: []byte("a")},
		{Type: record.TypePut, Key: []byte("key-1"), Value: []byte("bb")},
		{Type: record.TypeDelete, Key: []byte("key-0")},
		{Type: record.TypePut, Key: []byte("key-2"), Value: []byte("")},
	}

	var log []byte
	var ends []int

	for _, r := range recs {
		log = append(log, record.Encode(r)...)
		ends = append(ends, len(log))
	}

	for cut := 0; cut <= len(log); cut++ {
		t.Run(fmt.Sprintf("cut=%d", cut), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "wal.log")
			if err := os.WriteFile(path, log[:cut], 0o644); err != nil {
				t.Fatalf("WriteFile() error: %v", err)
			}
			opt := wal.WithSyncPolicy(wal.SyncNever)

			s, err := store.OpenDurableStore(path, opt)
			if err != nil {
				t.Fatalf("OpenDurableStore() error: %v", err)
			}

			if err := s.Put([]byte("key-3"), []byte("new")); err != nil {
				t.Fatalf("Put() error: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("Close() error: %v", err)
			}

			// Reopen: new write must still be there
			got, err := store.OpenDurableStore(path, opt)
			if err != nil {
				t.Fatalf("reopen error: %v", err)
			}

			t.Cleanup(func() { _ = got.Close() })

			want := store.NewMemStore()
			for i, r := range recs {
				if ends[i] > cut {
					break
				}
				switch r.Type {
				case record.TypePut:
					_ = want.Put(r.Key, r.Value)
				case record.TypeDelete:
					_ = want.Delete(r.Key)
				}
			}
			_ = want.Put([]byte("key-3"), []byte("new"))
			assertSameState(t, want, got, 4)
		})
	}
}

func TestOpenFailsOnDamagedLengthMidLog(t *testing.T) {

	// Building a log with three good records: [key0][key1][key2]
	first := record.Encode(record.Record{Type: record.TypePut, Key: []byte("key-0"), Value: []byte("a")})

	var log []byte
	log = append(log, first...)
	log = append(log, record.Encode(record.Record{Type: record.TypePut, Key: []byte("key-1"), Value: []byte("b")})...)
	log = append(log, record.Encode(record.Record{Type: record.TypePut, Key: []byte("key-2"), Value: []byte("c")})...)

	// Damage the Second record's value length (bytes 8-11 of its header)
	// We damage record 2 by changing its value length to 1000
	binary.LittleEndian.PutUint32(log[len(first)+8:], 1000)

	path := filepath.Join(t.TempDir(), "wal.log")
	if err := os.WriteFile(path, log, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	s, err := store.OpenDurableStore(path)
	if err == nil {
		_ = s.Close()
	}

	if !errors.Is(err, record.ErrCorrupt) {
		t.Errorf("OpenDurableStore() error = %v, want %v", err, record.ErrCorrupt)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	if !bytes.Equal(got, log) {
		t.Errorf("file changed: %d bytes, want %d untouched", len(got), len(log))
	}
}
