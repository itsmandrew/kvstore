package sstable_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"sort"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/sstable"
)

// entry is one thing we write to a table, and the model we compare against.
type entry struct {
	key string
	val []byte
	typ record.Type
}

// randomKey returns a key of 1 to 12 bytes from a tiny alphabet, so many keys
// share prefixes ("a", "ab", "abc", ...).
func randomKey(rng *rand.Rand) string {
	b := make([]byte, 1+rng.IntN(12))
	for i := range b {
		b[i] = "abc"[rng.IntN(3)]
	}
	return string(b)
}

// randomEntries returns n entries with distinct keys, sorted by key. About one
// in four is a delete. Values are 0 to 40 random bytes, so empty values happen.
func randomEntries(rng *rand.Rand, n int) []entry {
	seen := map[string]bool{}
	var entries []entry

	for len(entries) < n {
		key := randomKey(rng)
		if seen[key] {
			continue
		}
		seen[key] = true

		e := entry{key: key, typ: record.TypePut}
		if rng.IntN(4) == 0 {
			e.typ = record.TypeDelete
		} else {
			e.val = make([]byte, rng.IntN(41))
			for i := range e.val {
				e.val[i] = byte(rng.IntN(256))
			}
		}

		entries = append(entries, e)
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	return entries
}

func TestRoundTripProperty(t *testing.T) {
	// The biggest entry is 9 + 12 + 40 + 4 = 65 bytes, so every size here fits one.
	blockSizes := []int{80, 128, 512, 4096}

	for seed := range uint64(30) {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 1))
			entries := randomEntries(rng, rng.IntN(300)) // 0 entries happens too
			blockSize := blockSizes[rng.IntN(len(blockSizes))]

			path := filepath.Join(t.TempDir(), "000001.sst")

			w, err := sstable.NewWriter(path, sstable.WithBlockSize(blockSize))
			if err != nil {
				t.Fatalf("NewWriter() error: %v", err)
			}

			for _, e := range entries {
				if err := w.Add([]byte(e.key), e.val, e.typ); err != nil {
					t.Fatalf("Add(%q) error: %v", e.key, err)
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

			// Every key we wrote comes back exactly.
			for _, e := range entries {
				got, ok, err := r.Get([]byte(e.key))
				if err != nil || !ok || got.Type != e.typ || !bytes.Equal(got.Value, e.val) {
					t.Fatalf("block size %d: Get(%q) = (%x, %v, %v, %v), want (%x, %v, true, nil)",
						blockSize, e.key, got.Value, got.Type, ok, err, e.val, e.typ)
				}
			}

			// The iterator yields all of them, in order.
			i := 0
			it := r.Iterator()
			for ; it.Valid(); it.Next() {
				if i >= len(entries) {
					t.Fatalf("block size %d: iterator yielded an extra key %q", blockSize, it.Key())
				}

				e := entries[i]
				if string(it.Key()) != e.key || it.Type() != e.typ || !bytes.Equal(it.Value(), e.val) {
					t.Fatalf("block size %d: entry %d = (%q, %x, %v), want (%q, %x, %v)",
						blockSize, i, it.Key(), it.Value(), it.Type(), e.key, e.val, e.typ)
				}
				i++
			}

			if err := it.Err(); err != nil {
				t.Fatalf("Err() = %v, want nil", err)
			}

			if i != len(entries) {
				t.Fatalf("block size %d: iterator yielded %d entries, want %d", blockSize, i, len(entries))
			}

			// Keys we never wrote are not found.
			written := make(map[string]bool, len(entries))
			for _, e := range entries {
				written[e.key] = true
			}

			for range 50 {
				key := randomKey(rng)
				if written[key] {
					continue
				}

				if _, ok, err := r.Get([]byte(key)); err != nil || ok {
					t.Fatalf("block size %d: Get(%q) = (%v, %v), want not found and no error",
						blockSize, key, ok, err)
				}
			}
		})
	}
}
