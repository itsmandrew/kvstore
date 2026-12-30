package sstable_test

import (
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/sstable"
)

func TestWriteThenGet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")
	w, err := sstable.NewWriter(path)

	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	entries := [][2]string{{"a", "1"}, {"b", "2"}, {"c", "3"}}
	for _, kv := range entries {
		if err := w.Add([]byte(kv[0]), []byte(kv[1]), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", kv[0], err)
		}
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = r.Close() })

	for _, kv := range entries {
		e, ok, err := r.Get([]byte(kv[0]))
		if err != nil || !ok {
			t.Fatalf("Get(%s) = (%v, %v), want found", kv[0], ok, err)
		}

		if e.Type != record.TypePut || string(e.Value) != kv[1] {
			t.Fatalf("Get(%s) = (%q, %v), want (%q, put)", kv[0], e.Value, e.Type, kv[1])
		}
	}

	if _, ok, err := r.Get([]byte("zz")); err != nil || ok {
		t.Fatalf("Get(zz) = (%v, %v), want not found and no error", ok, err)
	}
}
