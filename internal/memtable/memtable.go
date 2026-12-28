package memtable

import "github.com/itsmandrew/kvstore/internal/record"

// Entry is what memtable stores for one key.
type Entry struct {
	Value []byte
	Type  record.Type
}

// Memtable holds the newest write for each key.
type Memtable struct {
	m map[string]Entry
}

// New returns an empty Memtable.
func New() *Memtable {
	return &Memtable{m: make(map[string]Entry)}
}

// Put sets key to value.
func (t *Memtable) Put(key, value []byte) {
	t.m[string(key)] = Entry{Value: append([]byte(nil), value...), Type: record.TypePut}
}

// Get returns entry for key. The bool is false if the key was never written.
func (t *Memtable) Get(key []byte) (Entry, bool) {
	e, ok := t.m[string(key)]
	return e, ok
}

// Delete records a tombstone for key. The key stays in the table so it can shadow
// older values in files on disk.
func (t *Memtable) Delete(key []byte) {
	t.m[string(key)] = Entry{Type: record.TypeDelete}
}
