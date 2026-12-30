package store

import (
	"errors"
	"sync"

	"github.com/itsmandrew/kvstore/internal/record"
	"github.com/itsmandrew/kvstore/internal/wal"
)

const maxGroup = 128 // Most requests one fsync will cover

// SegmentStore keeps values on disk in a segmented log and only an index in
// memory: key to where its latest value lives. Writes go through one worker
// that groups them, so a single fsync can cover many writers.
type SegmentStore struct {
	w     *wal.SegmentedWAL
	mu    sync.RWMutex            // guards index
	index map[string]wal.Location // key -> where its latest value lives

	closeMu sync.RWMutex // Guards closed, and sends on reqs
	closed  bool
	reqs    chan *request // Writers -> worker
	fin     chan struct{} // Closed when the worker exits
}

// Stats describes the size of a SegmentStore.
type Stats struct {
	Keys      int   // Live Keys
	Segments  int   // Log files
	Bytes     int64 // Total size of the log on disk, garbage included
	LiveBytes int64 // Size of the latest record of each live key
}

// request is one write waiting for the worker.
type request struct {
	recs []record.Record // Put or Delete: 1 record. Batch (begin, ops, commit)
	done chan error      // Buffered 1, so the worker never blocks replying
}

var _ Store = (*SegmentStore)(nil)

// OpenSegmentStore opens the log in dir and rebuilds the index from it. A batch
// that has no commit marker at the end of the log is dropped.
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

	s := &SegmentStore{
		w:     w,
		index: index,
		reqs:  make(chan *request, maxGroup),
		fin:   make(chan struct{}),
	}

	go s.run()
	return s, nil
}

// Put returns once the write is durable (under SyncAlways) and indexed.
func (s *SegmentStore) Put(key, value []byte) error {
	return s.submit(record.Record{Type: record.TypePut, Key: key, Value: value})
}

// Delete returns once the delete is durable (under SyncAlways) and indexed.
func (s *SegmentStore) Delete(key []byte) error {
	return s.submit(record.Record{Type: record.TypeDelete, Key: key})
}

// Apply writes every op in b to the log, then updates the index
func (s *SegmentStore) Apply(b *Batch) error {
	if len(b.ops) == 0 {
		return nil
	}

	recs := make([]record.Record, 0, len(b.ops)+2)
	recs = append(recs, record.Record{Type: record.TypeBatchBegin})
	recs = append(recs, b.ops...)
	recs = append(recs, record.Record{Type: record.TypeBatchCommit})

	return s.submit(recs...)
}

// Get reads the value from disk, or returns ErrNotFound.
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

// Stats returns the number of keys and how big the log is.
func (s *SegmentStore) Stats() (Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	segments, size, err := s.w.Stats()
	if err != nil {
		return Stats{}, err
	}

	st := Stats{Keys: len(s.index), Segments: segments, Bytes: size}
	for _, loc := range s.index {
		st.LiveBytes += int64(loc.Size)
	}
	return st, nil
}

// Merge rewrites the closed segments into one file that holds only live
// records, and deletes the older segments. Writers and readers wait while it runs.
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
	// for each one that is still deleted, so a stale put left on disk by a crash is
	// cancelled again on replay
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

// Close stops the worker after it finishes the queued writes, then closes the log.
func (s *SegmentStore) Close() error {
	s.closeMu.Lock()
	if s.closed {
		s.closeMu.Unlock()
		return nil
	}
	s.closed = true
	close(s.reqs) // No sender can be mid-send: they hold closeMu.RLock
	s.closeMu.Unlock()

	<-s.fin
	return s.w.Close()
}

// submit queues rec for the worker and waits until it is durable and indexed.
func (s *SegmentStore) submit(recs ...record.Record) error {
	for _, rec := range recs {
		if len(rec.Key)+len(rec.Value) > record.MaxRecordSize {
			return record.ErrTooLarge
		}
	}

	req := &request{recs: recs, done: make(chan error, 1)}

	s.closeMu.RLock()
	if s.closed {
		s.closeMu.RUnlock()
		return ErrClosed
	}

	s.reqs <- req
	s.closeMu.RUnlock()
	return <-req.done
}

// run is the worker. It takes every waiting request (up to maxGroup) and
// commits them together, until Close closes the queue.
func (s *SegmentStore) run() {
	defer close(s.fin)
	for first := range s.reqs {
		// Ends when Close closes reqs, after the queue drains
		group := []*request{first}

	drain:
		for len(group) < maxGroup {
			select {
			case r, ok := <-s.reqs:
				if !ok { // Close shut the queue: commit what we have, then exit
					break drain
				}
				group = append(group, r)
			default:
				break drain
			}
		}
		s.commit(group)
	}
}

// commit appends every record in group, syncs once, then updates the index and
// answers each request. If anything fails, every request in the group gets the error.
func (s *SegmentStore) commit(group []*request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	locs := make([][]wal.Location, len(group)) // locs[i][j] = where request i's record j landed
	var err error

write:
	for i, r := range group {
		locs[i] = make([]wal.Location, len(r.recs))
		for j, rec := range r.recs {
			if locs[i][j], err = s.w.AppendNoSync(rec); err != nil {
				break write
			}
		}
	}
	if err == nil {
		err = s.w.Flush() // One fsync for the whole group
	}

	if err == nil {
		for i, r := range group {
			for j, rec := range r.recs {
				switch rec.Type {
				case record.TypePut:
					s.index[string(rec.Key)] = locs[i][j]
				case record.TypeDelete:
					delete(s.index, string(rec.Key))
				}
			}
		}
	}

	for _, r := range group {
		r.done <- err // Nil means durable and indexed
	}
}
