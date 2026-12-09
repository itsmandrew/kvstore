package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/wal"
)

func TestAutoCompactionKeepsLogSmall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")
	s, err := OpenDurableStore(path, wal.WithSyncPolicy(wal.SyncNever))

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = s.Close() })

	s.compactMinBytes = 1000 // Don't bother below this size
	s.compactRatio = 0.5     // Compact when over half the log is garbage

	for i := range 1000 { // Same key every time, all of is garbage
		if err := s.Put([]byte("key"), fmt.Appendf(nil, "v%04d", i)); err != nil {
			t.Fatal(err)
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// W/o compaction this would be about 2,500 bytes
	if info.Size() > 2000 {
		t.Errorf("log is %d bytes, want under 2000", info.Size())
	}

	if got, err := s.Get([]byte("key")); err != nil || string(got) != "v0999" {
		t.Errorf("Get() = %q, %v; want v0999", got, err)
	}
}
