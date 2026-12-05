package wal

import (
	"errors"
	"io"
	"os"

	"github.com/itsmandrew/kvstore/internal/record"
)

// WAL is an append-only log of records
type WAL struct {
	f *os.File
}

// Open opens the log at path, creating if needed.
func Open(path string) (*WAL, error) {

	// O_APPEND: writes always go to the end of the file
	// O_CREATE: make the file if it's missing
	// O_RDWR: allow reading and writing, | combines the flags
	// 0o644: permissions for a new file (you read/write, others read only)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR,
		0o644)

	if err != nil {
		return nil, err
	}

	// creates a WAL struct, setting the field to f (open file)
	// & returns a point to it (its address) instead of a copy
	return &WAL{f: f}, nil
}

// Append writes r to the end of the log
func (w *WAL) Append(r record.Record) error {

	if len(r.Key)+len(r.Value) > record.MaxRecordSize {
		return record.ErrTooLarge
	}

	data := record.Encode(r)

	// Writing bytes to file
	_, err := w.f.Write(data)

	if err != nil {
		return err
	}

	return nil
}

// Replay calls fn for each record, oldest first.
// Decides what to with each record, the main use is rebuilding your store after a restart
func (w *WAL) Replay(fn func(record.Record) error) error {

	// Move to byte 0 of the file; ignore new position, check for failure
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		return err
	}

	// Loop until a return
	for {

		// Read the next record, Decode does it one by one
		r, err := record.Decode(w.f)
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err // Torn or corrupt
		}

		// Give the record to the caller's function
		if err := fn(r); err != nil {
			return err
		}
	}
}

// Close closes the log file.
func (w *WAL) Close() error {
	return w.f.Close()
}
