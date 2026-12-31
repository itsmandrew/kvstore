package sstable

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

func TestManyBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	// Each entry is 9 + 4 + 4 = 17 bytes, so a 64-byte block holds 3 of them.
	w, err := NewWriter(path, WithBlockSize(64))
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	const n = 100
	key := func(i int) []byte { return []byte(fmt.Sprintf("k%03d", i)) }
	val := func(i int) []byte { return []byte(fmt.Sprintf("v%03d", i)) }

	for i := 0; i < n; i++ {
		if err := w.Add(key(i), val(i), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", key(i), err)
		}
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = r.Close() })

	if len(r.index) < 2 {
		t.Fatalf("table has %d block(s), want more than one", len(r.index))
	}

	for i := 0; i < n; i++ {
		e, ok, err := r.Get(key(i))
		if err != nil || !ok {
			t.Fatalf("Get(%s) = (%v, %v), want found", key(i), ok, err)
		}

		if string(e.Value) != string(val(i)) {
			t.Fatalf("Get(%s) = %q, want %q", key(i), e.Value, val(i))
		}
	}

	// Keys that are not there: before the first, between two, after the last.
	for _, k := range []string{"a", "k050a", "z"} {
		if _, ok, err := r.Get([]byte(k)); err != nil || ok {
			t.Fatalf("Get(%s) = (%v, %v), want not found and no error", k, ok, err)
		}
	}
}

func TestIteratorCrossesBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	// each entry is 9 + 4 + 4 = 17 bytes, so a 64-byte block holds 3 of them.
	w, err := NewWriter(path, WithBlockSize(64))
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	const n = 100
	for i := range n {
		key := fmt.Appendf(nil, "k%03d", i)
		val := fmt.Appendf(nil, "v%03d", i)

		if err := w.Add(key, val, record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", key, err)
		}
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	if len(r.index) < 2 {
		t.Fatalf("table has %d block(s), want more than one", len(r.index))
	}

	i := 0
	it := r.Iterator()

	for ; it.Valid(); it.Next() {
		wantKey := fmt.Sprintf("k%03d", i)
		wantVal := fmt.Sprintf("v%03d", i)

		if string(it.Key()) != wantKey || string(it.Value()) != wantVal {
			t.Fatalf("entry %d = (%s, %s), want (%s, %s)", i, it.Key(), it.Value(), wantKey, wantVal)
		}
		i++
	}

	if err := it.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil", err)
	}

	if i != n {
		t.Fatalf("iterator yielded %d entries, want %d", i, n)
	}
}
