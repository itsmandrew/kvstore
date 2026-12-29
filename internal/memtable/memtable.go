package memtable

import (
	"bytes"
	"math/rand/v2"
	"sync"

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

// Iterator walks the memtable in key order, tombstones included.
// Do not use it while the memtable is taking writes.
type Iterator struct {
	n *node
}

// Entry is what the memtable stores for one key.
// Values you get back are not copies, so do not modify them.
type Entry struct {
	Value []byte
	Type  record.Type
}

// Memtable holds the newest write for each key.
type Memtable struct {
	mu     sync.RWMutex // guards everything below
	head   *node        // sentinel w/ no key; head.next[i] is the first node at level i
	height int          // levels currently in use (1 to maxHeight)
	size   int          // bytes of keys and values stored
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

	t.mu.Lock()
	defer t.mu.Unlock()
	t.set(key, e)
}

// Get returns the entry for key, or false if it was never written.
func (t *Memtable) Get(key []byte) (Entry, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if n := t.findLess(key).next[0]; n != nil && bytes.Equal(n.key, key) {
		return n.entry, true
	}
	return Entry{}, false
}

// Delete records a tombstone for key. The key stays so it can shadow older files.
func (t *Memtable) Delete(key []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.set(key, Entry{Type: record.TypeDelete})
}

// Size returns the approximate bytes of keys and values stored.
func (t *Memtable) Size() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.size
}

// Seek returns an iterator at the first key >= key.
func (t *Memtable) Seek(key []byte) *Iterator {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return &Iterator{n: t.findLess(key).next[0]}
}

// findLess returns the last node with a key smaller than key, or the head.
func (t *Memtable) findLess(key []byte) *node {
	x := t.head
	for lvl := t.height - 1; lvl >= 0; lvl-- {
		for x.next[lvl] != nil && bytes.Compare(x.next[lvl].key, key) < 0 {
			x = x.next[lvl]
		}
	}
	return x
}

// set stores e under key, replacing any existing entry.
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

	// If the key already exists, overwrite it.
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
	t.mu.RLock()
	defer t.mu.RUnlock()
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

// Type returns record.TypePut or record.TypeDelete.
func (it *Iterator) Type() record.Type { return it.n.entry.Type }

// randomHeight returns 1 half the time, 2 a quarter of the time, and so on.
func randomHeight() int {
	h := 1
	for h < maxHeight && rand.IntN(2) == 0 {
		h++
	}
	return h
}
