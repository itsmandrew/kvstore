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
	type pending struct {
		loc wal.Location
		rec record.Record
	}

	index := make(map[string]wal.Location)
	apply := func(loc wal.Location, r record.Record) {
		switch r.Type {
		case record.TypePut:
			index[string(r.Key)] = loc
		case record.TypeDelete:
			delete(index, string(r.Key))
		}
	}

	var (
		inBatch bool
		begin   wal.Location // where the open batch started
		held    []pending    // batch records, applied only once Commit is seen
	)

	end, err := w.ReplayWithLocation(func(loc wal.Location, r record.Record) error {
		switch {
		case r.Type == record.TypeBatchBegin:
			inBatch, begin, held = true, loc, nil
		case r.Type == record.TypeBatchCommit:
			for _, p := range held {
				apply(p.loc, p.rec)
			}
			inBatch, held = false, nil
		case inBatch:
			held = append(held, pending{loc, r})
		default:
			apply(loc, r)
		}
		return nil
	})

	if err != nil {
		return nil, errors.Join(err, w.Close())
	}

	if inBatch {
		err = w.TruncateAt(begin.FileID, begin.Offset) // Drop the batch, even across segments
	} else {
		err = w.Truncate(end)
	}

	if err != nil {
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
	s.mu.Lock()
	defer s.mu.Unlock()

	closed, err := s.w.ClosedSegments()
	if err != nil || len(closed) == 0 {
		return err
	}

	target := closed[len(closed)-1] // Clean file replaces the newest closed segment

	m, err := s.w.BeginMerge(target)
	if err != nil {
		return err
	}

	// Find the keys deleted in the closed segments. The clean file keeps a tombstone
	// for each on that is still deleted, so a stale put left on disk by a crash is cancelled again on replay
	tombstones := make(map[string]struct{})
	_, err = s.w.ReplayWithLocation(func(loc wal.Location, r record.Record) error {
		if loc.FileID <= target && r.Type == record.TypeDelete {
			tombstones[string(r.Key)] = struct{}{}
		}
		return nil
	})

	if err != nil {
		return errors.Join(err, m.Abort())
	}

	for key := range tombstones {
		if _, live := s.index[key]; live {
			continue // Put again later, the live record covers it
		}
		if _, err := m.Append(record.Record{Type: record.TypeDelete, Key: []byte(key)}); err != nil {
			return errors.Join(err, m.Abort())
		}
	}

	// Copy every live record that lives in a closed segment
	moved := make(map[string]wal.Location)
	for key, loc := range s.index {
		if loc.FileID > target {
			continue // Active segment
		}
		rec, err := s.w.Read(loc)
		if err != nil {
			return errors.Join(err, m.Abort())
		}

		newLoc, err := m.Append(rec)
		if err != nil {
			return errors.Join(err, m.Abort())
		}
		moved[key] = newLoc
	}
	if err := m.Commit(); err != nil {
		return err
	}

	for key, loc := range moved {
		s.index[key] = loc
	}

	return s.w.RemoveSegments(closed[:len(closed)-1])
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

// Apply writes every op in b to the log, then updates the index
func (s *SegmentStore) Apply(b *Batch) error {
	if len(b.ops) == 0 {
		return nil
	}

	for _, r := range b.ops {
		if len(r.Key)+len(r.Value) > record.MaxRecordSize {
			return record.ErrTooLarge
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.w.Append(record.Record{Type: record.TypeBatchBegin}); err != nil {
		return err
	}

	locs := make([]wal.Location, len(b.ops))
	for i, r := range b.ops {
		loc, err := s.w.Append(r)
		if err != nil {
			return err
		}
		locs[i] = loc
	}

	if _, err := s.w.Append(record.Record{Type: record.TypeBatchCommit}); err != nil {
		return err
	}

	for i, r := range b.ops {
		switch r.Type {
		case record.TypePut:
			s.index[string(r.Key)] = locs[i]
		case record.TypeDelete:
			delete(s.index, string(r.Key))
		}
	}
	return nil
}

func (s *SegmentStore) Close() error {
	return s.w.Close()
}
