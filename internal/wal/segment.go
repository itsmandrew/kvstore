package wal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
)

// SegmentedWAL is a log split into numbered files (000001.log, ...).
// Only the newest file is written to.
type SegmentedWAL struct {
	dir     string
	maxSize int64    // rotate once the active segment passes this
	lock    *os.File // holds the folder lock until Close

	// The active segment, guarded by mu.
	mu   sync.Mutex
	f    file  // the file being written
	id   int   // its number, e.g. 3 means 000003.log
	size int64 // bytes written to it so far
	err  error // first write, sync or rotate failure, never cleared

	// Syncing.
	policy   SyncPolicy // when Append syncs
	interval time.Duration
	stop     chan struct{} // closed to stop the background sync loop
	done     chan struct{} // closed by the loop when it has stopped

	// Cached read-only handles, one per segment, guarded by rmu.
	rmu     sync.Mutex
	readers map[int]*os.File

	// Test seams.
	onSync    func()       // called just before each fsync
	syncFault func() error // a non-nil result fails the fsync
}

// Location says where a record lives on disk.
type Location struct {
	FileID int   // the segment number
	Offset int64 // where the record starts in that segment
	Size   int   // the encoded length of the record
}

// MergeWriter writes merged records to a temp file, then swaps it in on Commit.
type MergeWriter struct {
	dir  string
	id   int           // the closed segment the result will replace
	f    *os.File      // the temp file
	size int64         // bytes written so far
	w    *SegmentedWAL // so Commit can drop the handle of the segment it replaces
}

// SegmentOption changes how a SegmentedWAL is opened.
type SegmentOption func(*SegmentedWAL)

// ErrLocked is returned by OpenDir when another process holds the folder.
var ErrLocked = errors.New("wal: folder is in use by another store")

// syncDir flushes the directory so new file names survive a crash. It is a
// variable so tests can replace it.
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

// WithSegmentSyncInterval syncs the active segment every d in the background.
func WithSegmentSyncInterval(d time.Duration) SegmentOption {
	return func(s *SegmentedWAL) {
		s.policy = syncInterval
		s.interval = d
	}
}

// WithSegmentSyncHook calls fn just before each fsync. It is a test seam.
func WithSegmentSyncHook(fn func()) SegmentOption {
	return func(s *SegmentedWAL) {
		s.onSync = fn
	}
}

// WithSegmentSyncFault makes an fsync fail when fn returns an error. It is a test seam.
func WithSegmentSyncFault(fn func() error) SegmentOption {
	return func(s *SegmentedWAL) {
		s.syncFault = fn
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
	lock, err := lockDir(dir)
	if err != nil {
		return nil, err
	}
	s.lock = lock
	opened := false
	defer func() {
		if !opened {
			_ = lock.Close() // a failed open must not leave the folder locked
		}
	}()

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

	opened = true
	return s, nil
}

// lockDir takes an exclusive lock on dir/LOCK without waiting. The lock is
// released when the returned file is closed.
func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "LOCK"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return f, nil
}

// Append adds a record to the active segment and syncs it if the policy says so.
func (s *SegmentedWAL) Append(r record.Record) (Location, error) {
	return s.append(r, s.policy == SyncAlways)
}

// AppendNoSync adds a record without an fsync. Call Sync to make it durable.
func (s *SegmentedWAL) AppendNoSync(r record.Record) (Location, error) {
	return s.append(r, false)
}

// Sync flushes the active segment to disk.
func (s *SegmentedWAL) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err != nil {
		return s.err
	}

	if s.onSync != nil {
		s.onSync()
	}

	if err := s.sync(); err != nil {
		s.err = err
		return err
	}

	return nil
}

// Flush syncs the active segment if the policy is SyncAlways
func (s *SegmentedWAL) Flush() error {
	if s.policy != SyncAlways {
		return nil
	}
	return s.Sync()
}

// Replay calls fn for every record in every segment, oldest first.
// It returns where the last good record in the newest segment ends. A cut-off
// record at the end of the newest segment is a torn tail from a crash and is
// skipped. In an older segment it is corruption, so it is an error.
func (s *SegmentedWAL) Replay(fn func(r record.Record) error) (int64, error) {
	return s.ReplayWithLocation(func(_ Location, r record.Record) error {
		return fn(r)
	})
}

// ReplayWithLocation is like Replay, and also tells fn where each record lives.
func (s *SegmentedWAL) ReplayWithLocation(fn func(Location, record.Record) error) (int64, error) {
	ids, err := listSegments(s.dir)
	if err != nil {
		return 0, err
	}

	var end int64
	for i, id := range ids {
		newest := i == len(ids)-1
		end, err = replayFile(s.dir, id, newest, fn)
		if err != nil {
			return 0, err
		}
	}
	return end, nil
}

// ClosedSegments returns the IDs of the segments that are no longer written
// to, oldest first.
func (s *SegmentedWAL) ClosedSegments() ([]int, error) {
	s.mu.Lock()
	active := s.id // Read under the lock, because rotate changes it
	s.mu.Unlock()

	ids, err := listSegments(s.dir)
	if err != nil {
		return nil, err
	}

	var closed []int
	for _, id := range ids {
		if id < active {
			closed = append(closed, id)
		}
	}

	return closed, nil
}

// Read returns the record stored at loc.
func (s *SegmentedWAL) Read(loc Location) (record.Record, error) {
	f, err := s.reader(loc.FileID)
	if err != nil {
		return record.Record{}, err
	}
	return record.Decode(io.NewSectionReader(f, loc.Offset, int64(loc.Size)))
}

// Truncate cuts the active (newest) segment down to size bytes. After a crash
// call it with the end offset from Replay to drop a torn tail, so new records
// are not written behind the broken bytes.
func (s *SegmentedWAL) Truncate(size int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.f.Truncate(size); err != nil {
		return err
	}
	s.size = size

	return nil
}

// TruncateAt cuts the log back to offset inside segment id. Every newer segment is
// deleted, and segment id becomes the active one.
func (s *SegmentedWAL) TruncateAt(id int, offset int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids, err := listSegments(s.dir)
	if err != nil {
		return err
	}

	// Newest first, so a crash partway leaves a clean prefix of the log.
	for i := len(ids) - 1; i >= 0 && ids[i] > id; i-- {
		if err := os.Remove(segmentPath(s.dir, ids[i])); err != nil {
			return err
		}
		s.dropReaders(ids[i])
	}

	if s.id != id {
		if err := s.f.Close(); err != nil {
			return err
		}
		f, err := os.OpenFile(segmentPath(s.dir, id), os.O_APPEND|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}
		s.f, s.id = f, id
	}
	if err := s.f.Truncate(offset); err != nil {
		return err
	}
	s.size = offset
	return syncDir(s.dir)
}

// Stats returns how many segment files there are and their total size in bytes.
func (s *SegmentedWAL) Stats() (segments int, size int64, err error) {
	ids, err := listSegments(s.dir)
	if err != nil {
		return 0, 0, err
	}

	for _, id := range ids {
		info, err := os.Stat(segmentPath(s.dir, id))
		if err != nil {
			return 0, 0, err
		}
		size += info.Size()
	}
	return len(ids), size, nil
}

// BeginMerge starts rewriting closed segment id into a temp file. Nothing
// changes on disk until Commit.
func (s *SegmentedWAL) BeginMerge(id int) (*MergeWriter, error) {
	s.mu.Lock()
	active := s.id
	s.mu.Unlock()

	if id < 1 || id >= active {
		return nil, fmt.Errorf("wal: segment %d is not a closed segment", id)
	}

	// O_TRUNC throws away junk left by a crash during an earlier merge
	f, err := os.OpenFile(segmentPath(s.dir, id)+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	return &MergeWriter{dir: s.dir, id: id, f: f, w: s}, nil
}

// Append writes r to the temp file and returns where it will live after Commit.
func (m *MergeWriter) Append(r record.Record) (Location, error) {
	data := record.Encode(r)

	n, err := m.f.Write(data)
	if err != nil {
		return Location{}, err
	}

	loc := Location{FileID: m.id, Offset: m.size, Size: len(data)}
	m.size += int64(n)

	return loc, nil
}

// Commit syncs the temp file and renames it over the segment it replaces.
func (m *MergeWriter) Commit() error {
	if err := m.f.Sync(); err != nil {
		return errors.Join(err, m.f.Close())
	}
	if err := m.f.Close(); err != nil {
		return err
	}

	final := segmentPath(m.dir, m.id)
	if err := os.Rename(final+".tmp", final); err != nil {
		return err
	}
	m.w.dropReaders(m.id)
	return syncDir(m.dir)
}

// Abort throws away the unfinished merge and deletes its temp file.
func (m *MergeWriter) Abort() error {
	tmp := segmentPath(m.dir, m.id) + ".tmp"
	err := os.Remove(tmp)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return errors.Join(m.f.Close(), err)
}

// RemoveSegments deletes the closed segments with the given IDs.
func (s *SegmentedWAL) RemoveSegments(ids []int) error {
	s.mu.Lock()
	active := s.id
	s.mu.Unlock()

	// Check everything first, so a bad ID deletes nothing
	for _, id := range ids {
		if id >= active {
			return fmt.Errorf("wal: segment %d is not a closed segment", id)
		}
	}

	for _, id := range ids {
		err := os.Remove(segmentPath(s.dir, id))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.dropReaders(ids...)
	return syncDir(s.dir)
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
	s.dropAllReaders()
	closeErr := errors.Join(s.err, syncErr, s.f.Close())
	if s.lock != nil {
		closeErr = errors.Join(closeErr, s.lock.Close())
	}
	return closeErr
}

func (s *SegmentedWAL) sync() error {
	if s.syncFault != nil {
		if err := s.syncFault(); err != nil {
			return err
		}
	}
	return s.f.Sync()
}

// append adds a record to the active segment.
func (s *SegmentedWAL) append(r record.Record, syncNow bool) (Location, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err != nil {
		return Location{}, s.err
	}

	if len(r.Key)+len(r.Value) > record.MaxRecordSize {
		return Location{}, record.ErrTooLarge
	}

	data := record.Encode(r)

	// Where this record will land, read before rotate changes id and size
	loc := Location{FileID: s.id, Offset: s.size, Size: len(data)}

	n, err := s.f.Write(data)
	if err != nil {
		s.err = err
		return Location{}, err
	}
	s.size += int64(n)

	if syncNow {
		if s.onSync != nil {
			s.onSync()
		}

		if err := s.sync(); err != nil {
			s.err = err
			return Location{}, err
		}
	}

	if s.maxSize > 0 && s.size >= s.maxSize {
		if err := s.rotate(); err != nil {
			s.err = err
			return Location{}, err
		}
	}

	return loc, nil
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

// reader returns a read-only handle for a segment, opening it the first time.
func (s *SegmentedWAL) reader(id int) (*os.File, error) {
	s.rmu.Lock()
	defer s.rmu.Unlock()

	if f, ok := s.readers[id]; ok {
		return f, nil
	}
	f, err := os.Open(segmentPath(s.dir, id))
	if err != nil {
		return nil, err
	}

	if s.readers == nil {
		s.readers = make(map[int]*os.File)
	}
	s.readers[id] = f
	return f, nil
}

// dropReaders closes the cached handles of the given segments, because the
// files behind them are about to change or go away.
func (s *SegmentedWAL) dropReaders(ids ...int) {
	s.rmu.Lock()
	defer s.rmu.Unlock()

	for _, id := range ids {
		if f, ok := s.readers[id]; ok {
			_ = f.Close()
			delete(s.readers, id)
		}
	}
}

// dropAllReaders closes every cached handle.
func (s *SegmentedWAL) dropAllReaders() {
	s.rmu.Lock()
	defer s.rmu.Unlock()

	for id, f := range s.readers {
		_ = f.Close()
		delete(s.readers, id)
	}
}

// replayFile calls fn for every record in one segment file and returns where
// the last complete record ends. If tolerateTorn is set, a cut-off last record
// ends the replay quietly instead of failing.
func replayFile(dir string, id int, tolerateTorn bool, fn func(Location, record.Record) error) (int64, error) {
	f, err := os.Open(segmentPath(dir, id))
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }() // Read-only, close error is not actionable
	var end int64
	cr := &countingReader{r: f}

	for {
		r, err := record.Decode(cr)
		if errors.Is(err, io.EOF) {
			return end, nil
		}
		if tolerateTorn && errors.Is(err, io.ErrUnexpectedEOF) {
			return end, nil
		}
		if err != nil {
			return 0, err
		}

		// Record starts where the last one ended
		loc := Location{FileID: id, Offset: end, Size: int(cr.n - end)}
		if err := fn(loc, r); err != nil {
			return 0, err
		}

		end = cr.n
	}
}

// segmentPath returns the path of segment id, e.g. dir/000001.log
func segmentPath(dir string, id int) string {
	return filepath.Join(dir, fmt.Sprintf("%06d.log", id))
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
