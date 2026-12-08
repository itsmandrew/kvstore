package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/wal"
)

type DurableStore struct {
	w    *wal.WAL
	mu   sync.RWMutex
	data map[string][]byte
	path string
	opts []wal.Option
}

var _ Store = (*DurableStore)(nil)

var syncDir = func(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

var openLog = wal.Open

// OpenDurableStore opens the log at path and rebuilds the data from it.
func OpenDurableStore(path string, opts ...wal.Option) (*DurableStore, error) {

	if err := os.Remove(path + ".tmp"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	w, err := wal.Open(path, opts...)
	if err != nil {
		return nil, err
	}

	d := &DurableStore{w: w, data: make(map[string][]byte), path: path, opts: opts}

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

func (d *DurableStore) Compact() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	tmp := d.path + ".tmp"
	if err := d.writeTemp(tmp); err != nil {
		return err
	}

	if err := os.Rename(tmp, d.path); err != nil {
		return err
	}

	w, err := openLog(d.path, d.opts...)
	if err != nil {
		return errors.Join(err, d.w.Close())
	}

	old := d.w
	d.w = w

	return errors.Join(old.Close(), syncDir(filepath.Dir(d.path)))

}

// writeTemp writes one put per live key to a new file at path
func (d *DurableStore) writeTemp(path string) error {
	_ = os.Remove(path)
	w, err := wal.Open(path, wal.WithSyncPolicy(wal.SyncNever))

	if err != nil {
		return err
	}

	for k, v := range d.data {
		r := record.Record{Type: record.TypePut, Key: []byte(k), Value: v}
		if err := w.Append(r); err != nil {
			return errors.Join(err, w.Close())
		}
	}
	return errors.Join(w.Sync(), w.Close())
}
