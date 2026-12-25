package store_test

import (
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func TestStats(t *testing.T) {
	s, err := store.OpenSegmentStore(t.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever),
		wal.WithMaxSegmentSize(50)) // Small, so log rotates

	if err != nil {
		t.Fatalf("OpenSegmentStore() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	puts := [][2]string{{"a", "old"}, {"b", "bb"}, {"c", "ccc"}, {"a", "new"}}

	for _, kv := range puts {
		if err := s.Put([]byte(kv[0]), []byte(kv[1])); err != nil {
			t.Fatalf("Put(%s) error: %v", kv[0], err)
		}
	}

	if err := s.Delete([]byte("c")); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	// Five records are in the log: three puts of "a" or "c" (value 3 bytes)
	// one put of "b" (value 2 bytes) and one delete (no value).
	// Only a=new and b=bb are still live

	got, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats() error: %v", err)
	}

	want := store.Stats{
		Keys:      2,
		Segments:  2,
		Bytes:     int64(3*record.EncodedSize(1, 3) + record.EncodedSize(1, 2) + record.EncodedSize(1, 0)),
		LiveBytes: int64(record.EncodedSize(1, 3) + record.EncodedSize(1, 2)),
	}

	if got != want {
		t.Errorf("Stats() = %+v, want %+v", got, want)
	}
}
