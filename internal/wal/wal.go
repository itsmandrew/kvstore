package wal

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
)

// SyncPolicy says when appended records are forced to disk
type SyncPolicy int

const (
	// SyncAlways syncs after every append. It is the default
	SyncAlways SyncPolicy = iota

	// SyncNever leaves flushing to the operating system
	SyncNever

	syncInterval
)

// file is what WAL needs from a file. *os.File satisfies it
type file interface {
	io.ReadWriteSeeker
	io.Closer
	Sync() error
	Truncate(size int64) error
}

// WAL is an append-only log of records
type WAL struct {
	f        file
	mu       sync.Mutex // guards syncErr
	syncErr  error      // first write or sync failure, never cleared
	policy   SyncPolicy
	interval time.Duration
	stop     chan struct{}
	done     chan struct{}
}

// countingReader counts the bytes read through it
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Option changes how a WAL is opened
type Option func(*WAL)

// WithSyncPolicy sets when appends are forced to disk
func WithSyncPolicy(p SyncPolicy) Option {
	return func(w *WAL) {
		w.policy = p
	}
}

// WithSyncInterval syncs the log every d in the background.
func WithSyncInterval(d time.Duration) Option {
	return func(w *WAL) {
		w.policy = syncInterval
		w.interval = d
	}
}

// Open opens the log at path, creating it if needed.
func Open(path string, opts ...Option) (*WAL, error) {

	// O_APPEND: writes always go to the end of the file
	// O_CREATE: make the file if it's missing
	// O_RDWR: allow reading and writing, | combines the flags
	// 0o644: permissions for a new file (you read/write, others read only)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR,
		0o644)

	if err != nil {
		return nil, err
	}

	w := &WAL{f: f}
	for _, opt := range opts {
		opt(w)
	}

	if w.policy == syncInterval {
		if w.interval <= 0 {
			err := errors.New("wal: sync interval must be positive")
			return nil, errors.Join(err, f.Close())
		}
		w.startSyncLoop()
	}

	return w, nil
}

// Append writes r to the end of the log
func (w *WAL) Append(r record.Record) error {

	if err := w.backgroundErr(); err != nil {
		return err
	}

	if len(r.Key)+len(r.Value) > record.MaxRecordSize {
		return record.ErrTooLarge
	}

	data := record.Encode(r)

	// Writing bytes to file
	_, err := w.f.Write(data)
	if err != nil {
		// Part of the record may be on disk, refuse all later appends
		w.mu.Lock()
		w.syncErr = err
		w.mu.Unlock()
		return err
	}

	if w.policy != SyncAlways {
		return nil
	}

	if err := w.f.Sync(); err != nil {
		w.mu.Lock()
		w.syncErr = err
		w.mu.Unlock()
		return err
	}

	return nil
}

// Replay calls fn for each record, oldest first, and returns where the last
// complete record ends. Its main use is rebuilding a store after a restart.
func (w *WAL) Replay(fn func(record.Record) error) (int64, error) {

	// Move to byte 0 of the file; ignore new position, check for failure
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}

	cr := &countingReader{r: w.f}
	var end int64 // Where the last complete record ended

	// Loop until a return
	for {

		// Read the next record, Decode does it one by one
		r, err := record.Decode(cr)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return end, nil
		}

		if err != nil {
			return end, err // Torn or corrupt
		}

		// Give the record to the caller's function
		if err := fn(r); err != nil {
			return end, err
		}
		end = cr.n
	}
}

// Sync flushes the log to disk.
func (w *WAL) Sync() error {
	return w.f.Sync()
}

// Truncate cuts the log down to size bytes.
func (w *WAL) Truncate(size int64) error {
	return w.f.Truncate(size)
}

// Close closes the log file.
func (w *WAL) Close() error {
	if w.stop != nil {
		close(w.stop)
		<-w.done
		w.stop = nil

		err := w.f.Sync()
		return errors.Join(w.backgroundErr(), err, w.f.Close())

	}
	return w.f.Close()
}

func (w *WAL) startSyncLoop() {
	w.stop = make(chan struct{})
	w.done = make(chan struct{})

	go func() {
		ticker := time.NewTicker(w.interval) // Rings every interval

		defer ticker.Stop()
		defer close(w.done) // Announce we have stopped

		for {
			select {
			case <-ticker.C:
				if err := w.f.Sync(); err != nil {
					w.mu.Lock()
					if w.syncErr == nil {
						w.syncErr = err
					}
					w.mu.Unlock()
				}
			case <-w.stop:
				return
			}
		}
	}()
}

// backgroundErr returns the error saved by the sync loop, if any
func (w *WAL) backgroundErr() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.syncErr
}
