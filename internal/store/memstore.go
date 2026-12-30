package store

import (
	"bytes"
	"sync"
)

// MemStore is a store that keeps everything in memory. Nothing survives a restart.
type MemStore struct {
	mu   sync.RWMutex
	data map[string][]byte
}

var _ Store = (*MemStore)(nil)

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{data: make(map[string][]byte)}
}

// Put sets key to a copy of value.
func (m *MemStore) Put(key, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.data[string(key)] = bytes.Clone(value)
	return nil
}

// Get returns a copy of the value, or ErrNotFound.
func (m *MemStore) Get(key []byte) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	val, exists := m.data[string(key)]

	if !exists {
		return nil, ErrNotFound
	}

	return bytes.Clone(val), nil
}

// Delete removes key. Deleting a missing key is not an error.
func (m *MemStore) Delete(key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.data, string(key))
	return nil
}

// Close does nothing.
func (m *MemStore) Close() error { return nil }
