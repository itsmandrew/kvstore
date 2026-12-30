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

// DurableStore keeps every key and value in memory and logs each write to a
// single-file WAL, which it replays on open.
type DurableStore struct {
	w    *wal.WAL
	mu   sync.RWMutex
	data map[string][]byte
	path string
	opts []wal.Option

	logBytes  int64 // Size of the log file
	liveBytes int64 // Size the log would be holding only the current

	compactMinBytes int64   // Don't compact a log smaller than this
	compactRatio    float64 // Compact when more than this share is garbage; 0 = off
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
			k := string(r.Key)
			d.liveBytes += int64(record.EncodedSize(len(k), len(r.Value))) - d.liveSize(k)
			d.data[k] = r.Value
		case record.TypeDelete:
			d.liveBytes -= d.liveSize(string(r.Key))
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

	d.logBytes = end

	return d, nil
}

// Put logs the write, then stores it in memory.
func (d *DurableStore) Put(key, value []byte) error {

	r := record.Record{Type: record.TypePut, Key: key, Value: value}
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.w.Append(r); err != nil {
		return err
	}

	size := int64(record.EncodedSize(len(key), len(value)))
	d.logBytes += size
	d.liveBytes += size - d.liveSize(string(key))

	d.data[string(key)] = bytes.Clone(value)

	return d.maybeCompact()
}

// Get returns a copy of the value, or ErrNotFound.
func (d *DurableStore) Get(key []byte) ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	val, exists := d.data[string(key)]
	if !exists {
		return nil, ErrNotFound
	}

	return bytes.Clone(val), nil
}

// Delete logs the delete, then removes the key from memory.
func (d *DurableStore) Delete(key []byte) error {

	d.mu.Lock()
	defer d.mu.Unlock()

	r := record.Record{Type: record.TypeDelete, Key: key}
	if err := d.w.Append(r); err != nil {
		return err
	}

	d.logBytes += int64(record.EncodedSize(len(key), 0))
	d.liveBytes -= d.liveSize(string(key))

	delete(d.data, string(key))
	return d.maybeCompact()
}

// Close closes the underlying log.
func (d *DurableStore) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.w.Close()
}

// Compact rewrites the log with one put per live key.
func (d *DurableStore) Compact() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.compactLocked()

}

// SetAutoCompaction compacts the log automatically once it is at least minBytes
// and more than ratio (e.g. 0.5) of it is garbage. A ratio of 0 turns it off.
func (d *DurableStore) SetAutoCompaction(minBytes int64, ratio float64) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.compactMinBytes = minBytes
	d.compactRatio = ratio
}

func (d *DurableStore) compactLocked() error {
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

	d.logBytes = d.liveBytes
	return errors.Join(old.Close(), syncDir(filepath.Dir(d.path)))
}

func (d *DurableStore) maybeCompact() error {
	if d.compactRatio <= 0 || d.logBytes < d.compactMinBytes {
		return nil
	}

	garbage := float64(d.logBytes-d.liveBytes) / float64(d.logBytes)
	if garbage <= d.compactRatio {
		return nil
	}

	return d.compactLocked()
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

func (d *DurableStore) liveSize(key string) int64 {
	v, ok := d.data[key]
	if !ok {
		return 0
	}

	return int64(record.EncodedSize(len(key), len(v)))
}
