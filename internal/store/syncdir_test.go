package store

import (
	"path/filepath"
	"testing"
)

func TestCompactSyncsDirectory(t *testing.T) {
	var synced string

	real := syncDir
	syncDir = func(dir string) error {
		synced = dir
		return real(dir)
	}
	t.Cleanup(func() { syncDir = real })

	dir := t.TempDir()
	s, err := OpenDurableStore(filepath.Join(dir, "wal.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Compact(); err != nil {
		t.Fatal(err)
	}

	if synced != dir {
		t.Errorf("synced %q, want %q", synced, dir)
	}
}
