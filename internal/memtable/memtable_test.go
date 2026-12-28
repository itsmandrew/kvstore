package memtable_test

import (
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
