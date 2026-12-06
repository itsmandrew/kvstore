package store

import (
	"bytes"
	"errors"
	"fmt"
	"sync"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/wal"
)

type DurableStore struct {
	w    *wal.WAL
	mu   sync.RWMutex
	data map[string][]byte
}

var _ Store = (*DurableStore)(nil)

// OpenDurableStore opens the log at path and rebuilds the data from it.
func OpenDurableStore(path string, opts ...wal.Option) (*DurableStore, error) {
	w, err := wal.Open(path, opts...)
	if err != nil {
		return nil, err
	}

	d := &DurableStore{w: w, data: make(map[string][]byte)}

	end, err := d.w.Replay(func(r record.Record) error {
		switch r.Type {
		case record.TypePut:
			d.data[string(r.Key)] = r.Value
		case record.TypeDelete:
			delete(d.data, string(r.Key))
		default:
			return fmt.Errorf("unknown record type %d", r.Type)
		}
		return nil
	})

	if err != nil {
		// Report both errors if closing fails too
		return nil, errors.Join(err, w.Close())
	}

	if err := w.Truncate(end); err != nil {
		return nil, errors.Join(err, w.Close())
	}

	return d, nil
}

func (d *DurableStore) Put(key, value []byte) error {

	r := record.Record{Type: record.TypePut, Key: key, Value: value}
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.w.Append(r); err != nil {
		return err
	}

	d.data[string(key)] = bytes.Clone(value)

	return nil
}

func (d *DurableStore) Get(key []byte) ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	val, exists := d.data[string(key)]
	if !exists {
		return nil, ErrNotFound
	}

	return bytes.Clone(val), nil
}

func (d *DurableStore) Delete(key []byte) error {

	d.mu.Lock()
	defer d.mu.Unlock()

	r := record.Record{Type: record.TypeDelete, Key: key}
	if err := d.w.Append(r); err != nil {
		return err
	}

	delete(d.data, string(key))
	return nil
}

// Close closes the underlying log.
func (d *DurableStore) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.w.Close()
}
