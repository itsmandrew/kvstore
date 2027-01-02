package sstable_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

func TestAddRejectsKeysOutOfOrder(t *testing.T) {
	tests := []struct {
		name string
		key  string // added after "b"
	}{
		{"smaller key", "a"},
		{"same key", "b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := sstable.NewWriter(filepath.Join(t.TempDir(), "000001.sst"))
			if err != nil {
				t.Fatalf("NewWriter() error: %v", err)
			}

			if err := w.Add([]byte("b"), []byte("1"), record.TypePut); err != nil {
				t.Fatalf("Add(b) error: %v", err)
			}

			err = w.Add([]byte(tt.key), []byte("2"), record.TypePut)
			if !errors.Is(err, sstable.ErrOutOfOrder) {
				t.Fatalf("Add(%s) after b: error = %v, want %v", tt.key, err, sstable.ErrOutOfOrder)
			}

			// A rejected key must not change what the writer remembers: "b" is
			// still the last key, so adding "b" again is still rejected...
			err = w.Add([]byte("b"), []byte("3"), record.TypePut)
			if !errors.Is(err, sstable.ErrOutOfOrder) {
				t.Fatalf("Add(b) again after a rejected key: error = %v, want %v", err, sstable.ErrOutOfOrder)
			}

			// ...and a bigger key still works.
			if err := w.Add([]byte("c"), []byte("4"), record.TypePut); err != nil {
				t.Fatalf("Add(c) after a rejected key: error = %v", err)
			}
		})
	}
}

func TestTombstoneRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	if err := w.Add([]byte("a"), []byte("1"), record.TypePut); err != nil {
		t.Fatalf("Add(a) error: %v", err)
	}

	if err := w.Add([]byte("b"), nil, record.TypeDelete); err != nil {
		t.Fatalf("Add(b) error: %v", err)
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	e, ok, err := r.Get([]byte("b"))
	if err != nil || !ok {
		t.Fatalf("Get(b) = (%v, %v), want found", ok, err)
	}

	if e.Type != record.TypeDelete || len(e.Value) != 0 {
		t.Fatalf("Get(b) = (%q, %v), want an empty delete", e.Value, e.Type)
	}
}

func TestEmptyValueIsStillAPut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")
	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	// Same key shape as a tombstone (no value), but written as a put
	if err := w.Add([]byte("a"), []byte{}, record.TypePut); err != nil {
		t.Fatalf("Add(a) error: %v", err)
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = r.Close() })

	e, ok, err := r.Get([]byte("a"))
	if err != nil || !ok {
		t.Fatalf("Get(a) = (%v, %v), want found", ok, err)
	}

	if e.Type != record.TypePut || len(e.Value) != 0 {
		t.Fatalf("Get(a) = (%q, %v), want an empty put", e.Value, e.Type)
	}
}

func TestSingleEntryTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	if err := w.Add([]byte("m"), []byte("1"), record.TypePut); err != nil {
		t.Fatalf("Add(m) error: %v", err)
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = r.Close() })

	e, ok, err := r.Get([]byte("m"))
	if err != nil || !ok || string(e.Value) != "1" {
		t.Fatalf("Get(m) = (%q, %v, %v), want (1, true, nil)", e.Value, ok, err)
	}

	// The only key is both the first and the last key of the table.
	for _, k := range []string{"a", "z"} {
		if _, ok, err := r.Get([]byte(k)); err != nil || ok {
			t.Fatalf("Get(%s) = (%v, %v), want not found and no error", k, ok, err)
		}
	}
}

func TestAddRejectsEntriesLargerThanABlock(t *testing.T) {
	// Entry is 9 bytes of header + key + value, block needs 4 more bytes for its
	// checksum. With 64-byte blocks, key + value can be at most 51 bytes.
	//
	// The key below is 1 byte, so the value can be 50.

	const blockSize = 64
	tests := []struct {
		name     string
		valueLen int
		wantErr  error
	}{
		{"fit exactly", 50, nil},
		{"one byte too big", 51, sstable.ErrTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "000001.sst")

			w, err := sstable.NewWriter(path, sstable.WithBlockSize(blockSize))
			if err != nil {
				t.Fatalf("NewWriter() error: %v", err)
			}

			err = w.Add([]byte("a"), bytes.Repeat([]byte("x"), tt.valueLen), record.TypePut)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Add(a, %d bytes): error = %v, want %v", tt.valueLen, err, tt.wantErr)
			}

			if tt.wantErr == nil {
				return
			}

			// Rejected entry must leave no trace: "a" was never added, so
			// a small "a" is still allowed
			if err := w.Add([]byte("a"), []byte("x"), record.TypePut); err != nil {
				t.Fatalf("Add(a) after a rejected entry: error = %v", err)
			}
		})
	}
}

func TestIteratorYieldsEntriesInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	want := []string{"a", "b", "c"}
	for _, k := range want {
		if err := w.Add([]byte(k), []byte("v-"+k), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", k, err)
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

	var got []string
	it := r.Iterator()
	for ; it.Valid(); it.Next() {
		got = append(got, string(it.Key())+"="+string(it.Value()))
	}

	if err := it.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil", err)
	}

	if !slices.Equal(got, []string{"a=v-a", "b=v-b", "c=v-c"}) {
		t.Fatalf("iterator yielded %v, want [a=v-a b=v-b c=v-c]", got)
	}
}

func TestEmptyTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = r.Close() })

	if _, ok, err := r.Get([]byte("a")); err != nil || ok {
		t.Fatalf("Get(a) = (%v, %v), want not found and no error", ok, err)
	}

	it := r.Iterator()
	if it.Valid() {
		t.Fatalf("Valid() = true on an empty table, want false")
	}

	if err := it.Err(); err != nil {
		t.Fatalf("Err() = %v, want nil", err)
	}
}

func TestIteratorYieldsTypes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	adds := []struct {
		key string
		typ record.Type
	}{
		{"a", record.TypePut},
		{"b", record.TypeDelete},
		{"c", record.TypePut},
	}

	for _, a := range adds {
		if err := w.Add([]byte(a.key), nil, a.typ); err != nil {
			t.Fatalf("Add(%s) error: %v", a.key, err)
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

	i := 0
	for it := r.Iterator(); it.Valid(); it.Next() {
		if i >= len(adds) {
			t.Fatalf("iterator yielded extra key %q", it.Key())
		}

		if string(it.Key()) != adds[i].key || it.Type() != adds[i].typ {
			t.Fatalf("entry %d = (%s, %v), want (%s, %v)", i, it.Key(), it.Type(), adds[i].key, adds[i].typ)
		}
		i++
	}

	if i != len(adds) {
		t.Fatalf("iterator yielded %d entries, want %d", i, len(adds))
	}
}

func TestCorruptDataBlockIsDetected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	for _, k := range []string{"a", "b", "c"} {
		if err := w.Add([]byte(k), []byte("v-"+k), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", k, err)
		}
	}
	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	// Data block starts at byte 0, bytes 0-8 are the first entry's header, so
	// byte 9 is the first byte of the key "a"
	flipByte(t, path, 9)

	// Index and footer are untouched, so the table still opens.
	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	t.Cleanup(func() { _ = r.Close() })

	if e, ok, err := r.Get([]byte("a")); !errors.Is(err, sstable.ErrCorrupt) {
		t.Fatalf("Get(a) = (%q, %v, %v), want ErrCorrupt", e.Value, ok, err)
	}

	it := r.Iterator()
	if it.Valid() {
		t.Fatalf("Valid() = true on a corrupt block, want false")
	}

	if !errors.Is(it.Err(), sstable.ErrCorrupt) {
		t.Fatalf("Err() = %v, want ErrCorrupt", it.Err())
	}
}

func TestCorruptIndexIsDetected(t *testing.T) {
	// Layout of this table:
	//   data block: 3 entries x 13 bytes (9 header + 1 key + 3 value) + 4 checksum = 43 bytes
	//   index:      4 keyLen + 1 key + 8 offset + 8 size + 4 checksum              = 25 bytes
	//   footer:     40 bytes
	const indexStart, indexLen = 43, 25

	// Control: an untouched table opens. Without this, the test could pass
	// just because Open rejects every table.
	r, err := sstable.Open(writeABC(t))
	if err != nil {
		t.Fatalf("Open() on an untouched table: error = %v", err)
	}
	_ = r.Close()

	for off := indexStart; off < indexStart+indexLen; off++ {
		t.Run(fmt.Sprintf("byte_%d", off), func(t *testing.T) {
			path := writeABC(t)
			flipByte(t, path, off)

			r, err := sstable.Open(path)
			if err == nil {
				_ = r.Close()
			}

			if !errors.Is(err, sstable.ErrCorrupt) {
				t.Fatalf("Open() error = %v want ErrCorrupt", err)
			}
		})
	}
}

func TestCorruptFooterIsDetected(t *testing.T) {
	// The footer is the last 40 bytes of the file:
	//   bytes  0-7   bloom offset      bytes 16-23  index offset    bytes 32-35  version
	//   bytes  8-15  bloom size        bytes 24-31  index size      bytes 36-39  magic

	// Control: an untouched table opens, without this, the test could pass just
	// because Open rejects every table.
	const footerSize = 40
	r, err := sstable.Open(writeABC(t))
	if err != nil {
		t.Fatalf("Open() on an untouched table: error = %v", err)
	}

	_ = r.Close()

	for i := range footerSize {
		t.Run(fmt.Sprintf("footer_byte_%d", i), func(t *testing.T) {
			path := writeABC(t)

			st, err := os.Stat(path)
			if err != nil {
				t.Fatalf("Stat() error: %v", err)
			}

			flipByte(t, path, int(st.Size())-footerSize+i)
			r, err := sstable.Open(path)
			if err == nil {
				_ = r.Close()
			}

			if !errors.Is(err, sstable.ErrCorrupt) {
				t.Fatalf("Open() error = %v, want ErrCorrupt", err)
			}
		})
	}
}

func TestTruncatedTableIsDetected(t *testing.T) {
	path := writeABC(t)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	cut := filepath.Join(t.TempDir(), "cut.sst")

	// Control: the whole file opens
	if err := os.WriteFile(cut, data, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	r, err := sstable.Open(cut)
	if err != nil {
		t.Fatalf("Open() on the whole file: error = %v", err)
	}

	_ = r.Close()

	// Every shorter prefix is what a crash in the middle of write could leave.
	for n := range len(data) {
		if err := os.WriteFile(cut, data[:n], 0o644); err != nil {
			t.Fatalf("WriteFile() error: %v", err)
		}

		r, err := sstable.Open(cut)
		if err == nil {
			_ = r.Close()
		}

		if !errors.Is(err, sstable.ErrCorrupt) {
			t.Fatalf("Open() on %d of %d bytes: error = %v, want ErrCorrupt", n, len(data), err)
		}
	}

}

// writeABC writes a table with the entries, a, b, c, and returns its path
func writeABC(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "000001.sst")
	w, err := sstable.NewWriter(path)

	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	for _, k := range []string{"a", "b", "c"} {
		if err := w.Add([]byte(k), []byte("v-"+k), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", k, err)
		}
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	return path
}

func flipByte(t *testing.T, path string, off int) {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}

	b[off] ^= 0xFF
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
}

func TestCorruptLaterBlockIsDetected(t *testing.T) {
	// 100 entries of 17 bytes (9 header + 4 key + 4 value). A 64-byte block holds
	// 3 of them, so every block is 3*17 + 4 checksum = 55 bytes. Block 10 holds
	// k030, k031 and k032, and starts at byte 10*55.
	const (
		n        = 100
		blockLen = 55
		damaged  = 10
	)

	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path, sstable.WithBlockSize(64))
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	for i := range n {
		key := fmt.Sprintf("k%03d", i)
		val := fmt.Sprintf("v%03d", i)

		if err := w.Add([]byte(key), []byte(val), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", key, err)
		}
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	// Byte 9 of a block is the first byte of its first key.
	flipByte(t, path, damaged*blockLen+9)

	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	// Keys in the damaged block fail.
	for _, k := range []string{"k030", "k031", "k032"} {
		if _, _, err := r.Get([]byte(k)); !errors.Is(err, sstable.ErrCorrupt) {
			t.Fatalf("Get(%s) error = %v, want ErrCorrupt", k, err)
		}
	}

	// Keys in the blocks around it, and at both ends, still work.
	for _, k := range []string{"k000", "k029", "k033", "k099"} {
		e, ok, err := r.Get([]byte(k))
		if err != nil || !ok || string(e.Value) != "v"+k[1:] {
			t.Fatalf("Get(%s) = (%q, %v, %v), want (v%s, true, nil)", k, e.Value, ok, err, k[1:])
		}
	}

	// The iterator reads the 10 good blocks (30 entries), then stops with the error.
	got := 0
	it := r.Iterator()
	for ; it.Valid(); it.Next() {
		got++
	}

	if got != damaged*3 {
		t.Fatalf("iterator yielded %d entries before stopping, want %d", got, damaged*3)
	}

	if !errors.Is(it.Err(), sstable.ErrCorrupt) {
		t.Fatalf("Err() = %v, want ErrCorrupt", it.Err())
	}
}

func TestFinishPublishesTheTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	if err := w.Add([]byte("a"), []byte("1"), record.TypePut); err != nil {
		t.Fatalf("Add(a) error: %v", err)
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("table is missing after Finish: %v", err)
	}

	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat(.tmp) error = %v, want the temp file to be gone", err)
	}
}

func TestTableIsNotVisibleBeforeFinish(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	w, err := sstable.NewWriter(path, sstable.WithBlockSize(64))
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	for i := range 20 {
		key := fmt.Sprintf("k%03d", i)
		if err := w.Add([]byte(key), []byte("v"), record.TypePut); err != nil {
			t.Fatalf("Add(%s) error: %v", key, err)
		}
	}

	// A crash here leaves only the temp file. The real name must not exist,
	// so nothing can mistake a half-written table for a finished one.
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat(table) error = %v, want it not to exist before Finish", err)
	}

	if _, err := os.Stat(path + ".tmp"); err != nil {
		t.Fatalf("temp file is missing while writing: %v", err)
	}
}

func TestStaleTempFileDoesNotLeakIntoANewTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	// A crash during an earlier write left junk in the temp file, and it is
	// longer than the table we are about to write.
	junk := bytes.Repeat([]byte{0xAB}, 4096)
	if err := os.WriteFile(path+".tmp", junk, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	if err := w.Add([]byte("a"), []byte("1"), record.TypePut); err != nil {
		t.Fatalf("Add(a) error: %v", err)
	}

	if err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	// If old bytes survived past the end of the new table, the footer would
	// not be the last 40 bytes of the file and Open would fail.
	r, err := sstable.Open(path)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	e, ok, err := r.Get([]byte("a"))
	if err != nil || !ok || string(e.Value) != "1" {
		t.Fatalf("Get(a) = (%q, %v, %v), want (1, true, nil)", e.Value, ok, err)
	}
}

func TestFailedFinishRemovesTheTempFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "000001.sst")

	// Non-empty directory at the final name makes the rename fail.
	if err := os.MkdirAll(filepath.Join(path, "inside"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}

	w, err := sstable.NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}

	if err := w.Add([]byte("a"), []byte("1"), record.TypePut); err != nil {
		t.Fatalf("Add(a) error: %v", err)
	}

	if err := w.Finish(); err == nil {
		t.Fatalf("Finish() error = nil, want the rename to fail")
	}

	// A failed write must not leave its temp file behind.
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat(.tmp) error = %v, want the temp file to be gone", err)
	}

	// Whatever was already at the final name is untouched.
	if _, err := os.Stat(filepath.Join(path, "inside")); err != nil {
		t.Fatalf("the existing directory was damaged: %v", err)
	}
}
