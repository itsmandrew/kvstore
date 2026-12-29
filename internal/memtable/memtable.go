package memtable

import (
	"bytes"
	"math/rand/v2"

	"github.com/itsmandrew/kvstore/internal/record"
)

const (
	maxHeight = 12 // most levels any node can have
)

type node struct {
	key   []byte
	entry Entry
	next  []*node // next[i] is the following node at level i
}

// Iterator walks the memtable in key order. Tombstones are included.
type Iterator struct {
	n *node
}

// Entry is what memtable stores for one key.
type Entry struct {
	Value []byte
	Type  record.Type
}

// Memtable holds the newest write for each key.
type Memtable struct {
	head   *node // sentinel w/ no key; head.next[i] is the first node at level i
	height int   // levels currently in use (1 to maxHeight)
	size   int   // bytes of keys and values stored
}

// New returns an empty Memtable.
func New() *Memtable {
	return &Memtable{
		head:   &node{next: make([]*node, maxHeight)},
		height: 1,
	}
}

// Put sets key to value.
func (t *Memtable) Put(key, value []byte) {
	e := Entry{Value: append([]byte(nil), value...), Type: record.TypePut}
	t.set(key, e)
}

// Get returns entry for key. The bool is false if the key was never written.
func (t *Memtable) Get(key []byte) (Entry, bool) {
	x := t.head
	for lvl := t.height - 1; lvl >= 0; lvl-- {
		for x.next[lvl] != nil && bytes.Compare(x.next[lvl].key, key) < 0 {
			x = x.next[lvl]
		}
	}

	// x is the last node smaller than key. the next node on level 0 is either
	// the key itself or something bigger.
	if n := x.next[0]; n != nil && bytes.Equal(n.key, key) {
		return n.entry, true
	}
	return Entry{}, false
}

// Delete records a tombstone for key. The key stays in the table so it can shadow
// older values in files on disk.
func (t *Memtable) Delete(key []byte) {
	e := Entry{Type: record.TypeDelete}
	t.set(key, e)
}

// Size returns the approximate number of bytes of keys and values stored.
// The store uses it to decide when the memtable is full and should be flushed.
func (t *Memtable) Size() int { return t.size }

// Seek returns an iterator positioned at the first key >= key.
// It is invalid right away if every key is smaller.
func (t *Memtable) Seek(key []byte) *Iterator {
	x := t.head
	for lvl := t.height - 1; lvl >= 0; lvl-- {
		for x.next[lvl] != nil && bytes.Compare(x.next[lvl].key, key) < 0 {
			x = x.next[lvl]
		}
	}
	return &Iterator{n: x.next[0]}
}

// set stores e under key in the skip list, replacing any existing entry.
func (t *Memtable) set(key []byte, e Entry) {
	// prev[i] is the last node at level i whose key is smaller than key.
	var prev [maxHeight]*node

	x := t.head
	for lvl := t.height - 1; lvl >= 0; lvl-- {
		for x.next[lvl] != nil && bytes.Compare(x.next[lvl].key, key) < 0 {
			x = x.next[lvl]
		}
		prev[lvl] = x
	}

	// Level 0 is the full sorted list. If the next node is our key, overwrite it.
	if n := prev[0].next[0]; n != nil && bytes.Equal(n.key, key) {
		t.size += len(e.Value) - len(n.entry.Value) // key is already counted
		n.entry = e
		return
	}

	h := randomHeight()
	for lvl := t.height; lvl < h; lvl++ {
		prev[lvl] = t.head
	}

	if h > t.height {
		t.height = h
	}

	t.size += len(key) + len(e.Value)
	n := &node{
		key:   append([]byte(nil), key...),
		entry: e,
		next:  make([]*node, h),
	}

	for lvl := 0; lvl < h; lvl++ {
		n.next[lvl] = prev[lvl].next[lvl]
		prev[lvl].next[lvl] = n
	}
}

// Iterator returns an iterator positioned at the smallest key.
func (t *Memtable) Iterator() *Iterator {
	return &Iterator{n: t.head.next[0]}
}

// Valid reports whether the iterator points at an entry.
func (it *Iterator) Valid() bool { return it.n != nil }

// Next moves to the following key. Call it only while Valid is true.
func (it *Iterator) Next() { it.n = it.n.next[0] }

// Key returns the current key. The caller must not modify it.
func (it *Iterator) Key() []byte { return it.n.key }

// Value returns the current value. It is empty for a tombstone.
func (it *Iterator) Value() []byte { return it.n.entry.Value }

// Type returns record.TypePut or record.TypeDelete
func (it *Iterator) Type() record.Type { return it.n.entry.Type }

// randomHeight flips a coin: heads adds a level. About half of all nodes
// get height 1, a quarter get 2, and so on, up to maxHeight
func randomHeight() int {
	h := 1
	for h < maxHeight && rand.IntN(2) == 0 {
		h++
	}
	return h
}
