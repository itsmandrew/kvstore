package store

import (
	"bytes"
	"errors"
	"fmt"
	"sync"

	"github.com/itsmandrew/kvstore/internal/memtable"
	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/wal"
)

// MemtableStore is a WAL plus a skip list memtable that holds the data.
type MemtableStore struct {
	w   *wal.WAL
	mem *memtable.Memtable
	mu  sync.Mutex // keeps append to the log, then update the memtable in one order
}

var _ Store = (*MemtableStore)(nil)

// OpenMemtableStore opens the log at path and rebuilds the memtable from it
func OpenMemtableStore(path string, opts ...wal.Option) (*MemtableStore, error) {
	w, err := wal.Open(path, opts...)
	if err != nil {
		return nil, err
	}

	mem := memtable.New()
	end, err := w.Replay(func(r record.Record) error {
		switch r.Type {
		case record.TypePut:
			mem.Put(r.Key, r.Value)
		case record.TypeDelete:
			mem.Delete(r.Key)
		default:
			return fmt.Errorf("unknown record type %d", r.Type)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Join(err, w.Close())
	}

	// Cut off a torn record at the end of the log.
	if err := w.Truncate(end); err != nil {
		return nil, errors.Join(err, w.Close())
	}

	return &MemtableStore{w: w, mem: mem}, nil
}

// Put appends the write to the log, then stores it in the memtable.
func (s *MemtableStore) Put(key, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.w.Append(record.Record{Type: record.TypePut, Key: key, Value: value}); err != nil {
		return err
	}
	s.mem.Put(key, value)
	return nil
}

// Get returns a copy of the value, or ErrNotFound if the key is missing or deleted.
func (s *MemtableStore) Get(key []byte) ([]byte, error) {
	e, ok := s.mem.Get(key)
	if !ok || e.Type == record.TypeDelete {
		return nil, ErrNotFound
	}

	return bytes.Clone(e.Value), nil
}

// Delete appends a delete to the log, then stores a tombstone in the memtable.
func (s *MemtableStore) Delete(key []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.w.Append(record.Record{Type: record.TypeDelete, Key: key}); err != nil {
		return err
	}

	s.mem.Delete(key)
	return nil
}

// Close closes the log.
func (s *MemtableStore) Close() error {
	return s.w.Close()
}
