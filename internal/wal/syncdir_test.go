package wal

import (
	"slices"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

func TestRotateSyncsDirectory(t *testing.T) {
	var synced []string
	real := syncDir

	syncDir = func(dir string) error {
		synced = append(synced, dir)
		return nil
	}
	t.Cleanup(func() { syncDir = real })

	dir := t.TempDir()
	w, err := OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	defer func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close() error: %v", err)
		}
	}()

	synced = nil

	r := record.Record{Type: record.TypePut, Key: []byte("key"), Value: []byte("value")}
	for i := 0; i < 4; i++ { // the 4th fills the segment and rotates
		if _, err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	want := []string{dir}
	if !slices.Equal(synced, want) {
		t.Fatalf("synced dirs = %v, want %v", synced, want)
	}
}

func TestOpenDirSyncsDirectoryOnCreate(t *testing.T) {
	var synced []string
	real := syncDir
	syncDir = func(dir string) error {
		synced = append(synced, dir)
		return nil
	}

	t.Cleanup(func() { syncDir = real })

	dir := t.TempDir()
	w, err := OpenDir(dir)
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	defer func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close() error: %v", err)
		}
	}()

	want := []string{dir}
	if !slices.Equal(synced, want) {
		t.Fatalf("synced dirs = %v, want %v", synced, want)
	}
}
