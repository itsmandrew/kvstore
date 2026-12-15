package wal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
)

// SegmentedWAL is a log split into numbered files (000001.log, ...).
// Only the newest file is written to.
type SegmentedWAL struct {
	dir      string
	maxSize  int64      // Rotate once the active segment passes this
	f        file       // The active segment
	id       int        // Its number, e.g. 3 means 000003.log
	size     int64      // Bytes written to it so far
	policy   SyncPolicy // when Append syncs
	interval time.Duration
	done     chan struct{}
	stop     chan struct{}
	mu       sync.Mutex // guards f and err
	err      error      // First write, sync or rotate failure, never cleared
}

// SegmentOption changes how a SegmentedWAL is opened
type SegmentOption func(*SegmentedWAL)

// syncDir flushes the directory so the new file names survive a crash. It's a veriable
// so tests can replace it.
var syncDir = func(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// WithMaxSegmentSize rotates to a new segment once the active one passes n bytes.
func WithMaxSegmentSize(n int64) SegmentOption {
	return func(s *SegmentedWAL) {
		s.maxSize = n
	}
}

// WithSegmentSyncPolicy sets when appended records are forced to disk
func WithSegmentSyncPolicy(p SyncPolicy) SegmentOption {
	return func(s *SegmentedWAL) {
		s.policy = p
	}
}

func WithSegmentSyncInterval(d time.Duration) SegmentOption {
	return func(s *SegmentedWAL) {
		s.policy = syncInterval
		s.interval = d
	}
}

// OpenDir opens the segmented log in dir.
func OpenDir(dir string, opts ...SegmentOption) (*SegmentedWAL, error) {
	s := &SegmentedWAL{dir: dir, id: 1}
	for _, opt := range opts {
		opt(s)
	}

	if s.policy == syncInterval && s.interval <= 0 {
		return nil, errors.New("wal: sync interval must be positive")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	// Resume at the newest existing segment, if there is one
	ids, err := listSegments(dir)
	if err != nil {
		return nil, err
	}

	if len(ids) > 0 {
		s.id = ids[len(ids)-1]
	}

	f, err := os.OpenFile(segmentPath(dir, s.id), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}

	if err := syncDir(dir); err != nil {
		return nil, errors.Join(err, f.Close())
	}

	// An existing segment already has bytes in it
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}

	s.f = f
	s.size = info.Size()

	if s.policy == syncInterval {
		s.startSyncLoop()
	}

	return s, nil
}

// Append adds a record to the active segment.
func (s *SegmentedWAL) Append(r record.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err != nil {
		return s.err
	}

	if len(r.Key)+len(r.Value) > record.MaxRecordSize {
		return record.ErrTooLarge
	}

	data := record.Encode(r)

	n, err := s.f.Write(data)
	if err != nil {
		s.err = err
		return err
	}
	s.size += int64(n)

	if s.policy == SyncAlways {
		if err := s.f.Sync(); err != nil {
			s.err = err
			return err
		}
	}

	if s.maxSize > 0 && s.size >= s.maxSize {
		if err := s.rotate(); err != nil {
			s.err = err
			return err
		}
	}

	return nil
}

// Replay calls fn for every record in every segment, oldest first
func (s *SegmentedWAL) Replay(fn func(r record.Record) error) error {
	ids, err := listSegments(s.dir)
	if err != nil {
		return err
	}

	for _, id := range ids {
		if err := replayFile(segmentPath(s.dir, id), fn); err != nil {
			return err
		}
	}

	return nil
}

// Close closes the active segment.
func (s *SegmentedWAL) Close() error {
	if s.stop != nil {
		close(s.stop)
		<-s.done
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var syncErr error

	if s.policy == syncInterval {
		syncErr = s.f.Sync()
	}
	return errors.Join(s.err, syncErr, s.f.Close())
}

// segmentPath returns the path of segment id, e.g. dir/000001.log
func segmentPath(dir string, id int) string {
	return filepath.Join(dir, fmt.Sprintf("%06d.log", id))
}

func replayFile(path string, fn func(record.Record) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read-only, close error is not actionable

	for {
		r, err := record.Decode(f)
		if errors.Is(err, io.EOF) {
			return nil // Clean end of this segment
		}
		if err != nil {
			return err // Torn or corrup
		}
		if err := fn(r); err != nil {
			return err
		}
	}
}

// rotate closes the active segment and starts the next one.
func (s *SegmentedWAL) rotate() error {
	if err := s.f.Sync(); err != nil {
		return err
	}

	if err := s.f.Close(); err != nil {
		return err
	}

	s.id++
	f, err := os.OpenFile(segmentPath(s.dir, s.id), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	s.f = f
	s.size = 0
	return syncDir(s.dir)
}

// listSegments returns the IDs of the segment files in dir, oldest first
func listSegments(dir string) ([]int, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.log"))

	if err != nil {
		return nil, err
	}

	var ids []int
	for _, p := range paths {
		var id int
		if _, err := fmt.Sscanf(filepath.Base(p), "%d.log", &id); err != nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil

}

func (s *SegmentedWAL) startSyncLoop() {
	s.stop = make(chan struct{})
	s.done = make(chan struct{})

	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		defer close(s.done) // Announce we have stopped

		for {
			select {
			case <-ticker.C:
				s.mu.Lock()
				if err := s.f.Sync(); err != nil && s.err == nil {
					s.err = err
				}
				s.mu.Unlock()
			case <-s.stop:
				return
			}
		}
	}()
}
