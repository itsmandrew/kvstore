package memtable_test

import (
	"slices"
	"testing"

	"github.com/itsmandrew/kvstore/internal/memtable"
	"github.com/itsmandrew/kvstore/internal/record"
)

func TestPutThenGet(t *testing.T) {
	m := memtable.New()
	m.Put([]byte("a"), []byte("1"))

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatalf("Get(a) found = false, want true")
	}

	if e.Type != record.TypePut {
		t.Fatalf("Get(a) type = %v, want %v", e.Type, record.TypePut)
	}

	if string(e.Value) != "1" {
		t.Fatalf("Get(a) value = %q, want %q", e.Value, "1")
	}

	if _, ok := m.Get([]byte("b")); ok {
		t.Fatalf("Get(b) found = true, want false")
	}
}

func TestDeleteIsATombstone(t *testing.T) {
	m := memtable.New()
	m.Put([]byte("a"), []byte("1"))
	m.Delete([]byte("a"))

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatalf("Get(a) found = false, want true (a tombstone is still an entry)")
	}

	if e.Type != record.TypeDelete {
		t.Fatalf("Get(a) type = %v, want %v", e.Type, record.TypeDelete)
	}

	if len(e.Value) != 0 {
		t.Fatalf("Get(a) value = %q, want empty", e.Value)
	}
}

func TestDeleteOfUnknownKeyIsStillATombstone(t *testing.T) {
	m := memtable.New()
	m.Delete([]byte("z"))

	e, ok := m.Get([]byte("z"))
	if !ok || e.Type != record.TypeDelete {
		t.Fatalf("Get(z) = (%v, %v), want a tombstone", e, ok)
	}
}

func TestIteratorIsSorted(t *testing.T) {
	m := memtable.New()

	// Written out of order on purpose.
	m.Put([]byte("c"), []byte("3"))
	m.Put([]byte("a"), []byte("1"))
	m.Put([]byte("d"), []byte("4"))
	m.Put([]byte("b"), []byte("2"))
	m.Delete([]byte("d")) // tombstone replaces the put

	want := []struct {
		key, value string
		typ        record.Type
	}{
		{"a", "1", record.TypePut},
		{"b", "2", record.TypePut},
		{"c", "3", record.TypePut},
		{"d", "", record.TypeDelete},
	}

	i := 0
	for it := m.Iterator(); it.Valid(); it.Next() {
		if i >= len(want) {
			t.Fatalf("iterator yielded extra key %q", it.Key())
		}
		w := want[i]
		if string(it.Key()) != w.key || string(it.Value()) != w.value || it.Type() != w.typ {
			t.Fatalf("entry %d = (%q, %q, %v), want (%q, %q, %v)",
				i, it.Key(), it.Value(), it.Type(), w.key, w.value, w.typ)
		}
		i++
	}

	if i != len(want) {
		t.Fatalf("iterator yielded %d entries, want %d", i, len(want))
	}
}

func TestIteratorOnEmptyMemtable(t *testing.T) {
	if memtable.New().Iterator().Valid() {
		t.Fatalf("Valid() = true on an empty memtable, want false")
	}
}

func TestSeek(t *testing.T) {
	m := memtable.New()
	m.Put([]byte("b"), []byte("2"))
	m.Put([]byte("d"), []byte("4"))
	m.Put([]byte("f"), []byte("6"))

	tests := []struct {
		name string
		seek string
		want []string // keys the iterator yields from the seek position on
	}{
		{"exact match", "d", []string{"d", "f"}},
		{"between keys", "c", []string{"d", "f"}},
		{"before all keys", "a", []string{"b", "d", "f"}},
		{"after all keys", "g", nil},
		{"last key", "f", []string{"f"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for it := m.Seek([]byte(tt.seek)); it.Valid(); it.Next() {
				got = append(got, string(it.Key()))
			}

			if !slices.Equal(got, tt.want) {
				t.Fatalf("Seek(%q) yielded %v, want %v", tt.seek, got, tt.want)
			}
		})
	}
}

func TestSeekOnEmptyMemtable(t *testing.T) {
	if memtable.New().Seek([]byte("a")).Valid() {
		t.Fatalf("Valid() = true on an empty memtable, want false")
	}
}
