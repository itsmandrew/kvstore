package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/wal"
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

func TestCompactFailedReopenRefusesWrites(t *testing.T) {
	s, err := OpenDurableStore(filepath.Join(t.TempDir(), "wal.log"))
	if err != nil {
		t.Fatal(err)
	}

	real := openLog
	openLog = func(string, ...wal.Option) (*wal.WAL, error) {
		return nil, errors.New("reopen failed")
	}

	t.Cleanup(func() { openLog = real })

	if err := s.Compact(); err == nil {
		t.Fatal("Compact() = nil, want error")
	}

	if err := s.Put([]byte("key"), []byte("value")); err == nil {
		t.Error("Put() = nil, want error: the write would be lost")
	}
}
