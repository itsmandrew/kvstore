package store

import (
	"errors"
	"sync"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/wal"
)

type SegmentStore struct {
	w     *wal.SegmentedWAL
	mu    sync.RWMutex            // guards index
	index map[string]wal.Location // key -> where its latest value lives
}

var _ Store = (*SegmentStore)(nil)

func OpenSegmentStore(dir string, opts ...wal.SegmentOption) (*SegmentStore, error) {
	w, err := wal.OpenDir(dir, opts...)
	if err != nil {
		return nil, err
	}
	index := make(map[string]wal.Location)
	end, err := w.ReplayWithLocation(func(loc wal.Location, r record.Record) error {
		switch r.Type {
		case record.TypePut:
			index[string(r.Key)] = loc
		case record.TypeDelete:
			delete(index, string(r.Key))
		}
		return nil
	})
	if err != nil {
		return nil, errors.Join(err, w.Close())
	}
	if err := w.Truncate(end); err != nil {
		return nil, errors.Join(err, w.Close())
	}
	return &SegmentStore{w: w, index: index}, nil
}

func (s *SegmentStore) Put(key, value []byte) error {
	r := record.Record{Type: record.TypePut, Key: key, Value: value}

	s.mu.Lock()
	defer s.mu.Unlock()

	loc, err := s.w.Append(r)
	if err != nil {
		return err
	}

	s.index[string(key)] = loc
	return nil
}

func (s *SegmentStore) Get(key []byte) ([]byte, error) {
	s.mu.RLock()
	loc, ok := s.index[string(key)]
	s.mu.RUnlock()

	if !ok {
		return nil, ErrNotFound
	}
	rec, err := s.w.Read(loc)
	if err != nil {
		return nil, err
	}
	return rec.Value, nil
}

func (s *SegmentStore) Merge() error {
	return nil
}

func (s *SegmentStore) Delete(key []byte) error {
	r := record.Record{Type: record.TypeDelete, Key: key}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.w.Append(r); err != nil {
		return err
	}
	delete(s.index, string(key))
	return nil
}

func (s *SegmentStore) Close() error {
	return s.w.Close()
}
