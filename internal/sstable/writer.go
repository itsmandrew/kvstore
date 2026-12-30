package sstable

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"

	"github.com/itsmandrew/kvstore/internal/record"
)

// Writer builds a table from entries added in key order.
type Writer struct {
	path      string   // final name, e.g. 000001.sst
	f         *os.File // the .tmp file we write into
	blockSize int      // target size of a data block

	block   []byte       // the data block being built
	lastKey []byte       // last key added, for the order check
	hasKey  bool         // false until the first Add
	offset  int64        // bytes written to f so far
	index   []indexEntry // one entry per finished block
}

// Option changes how a Writer behaves.
type Option func(*Writer)

// WithBlockSize sets the target size of a data block. The default is 4096.
func WithBlockSize(n int) Option {
	return func(w *Writer) { w.blockSize = n }
}

// NewWriter starts a new table. It writes to path+".tmp", and Finish renames
// that to path, so a half-written table is never visible under its real name.
func NewWriter(path string, opts ...Option) (*Writer, error) {
	f, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}

	w := &Writer{path: path, f: f, blockSize: defaultBlockSize}
	for _, opt := range opts {
		opt(w)
	}

	return w, nil
}

// Add appends an entry. Keys must be added in strictly increasing order.
func (w *Writer) Add(key, value []byte, typ record.Type) error {
	size := entryHeaderSize + len(key) + len(value)
	if size+crcSize > w.blockSize {
		return ErrTooLarge
	}

	if w.hasKey && bytes.Compare(key, w.lastKey) <= 0 {
		return ErrOutOfOrder
	}

	// If this entry would overflow the block, write the block out first.
	if len(w.block)+size+crcSize > w.blockSize {
		if err := w.flushBlock(); err != nil {
			return err
		}
	}

	w.block = binary.LittleEndian.AppendUint32(w.block, uint32(len(key)))
	w.block = binary.LittleEndian.AppendUint32(w.block, uint32(len(value)))
	w.block = append(w.block, byte(typ))
	w.block = append(w.block, key...)
	w.block = append(w.block, value...)

	w.lastKey = append(w.lastKey[:0], key...)
	w.hasKey = true
	return nil
}

// Finish writes the last block, the index and the footer, then renames the file
// into place. The writer cannot be used afterwards.
func (w *Writer) Finish() error {
	if err := w.flushBlock(); err != nil {
		return w.discard(err)
	}

	index := w.encodeIndex()
	footer := encodeFooter(w.offset, int64(len(index)))

	if _, err := w.f.Write(index); err != nil {
		return w.discard(err)
	}

	if _, err := w.f.Write(footer); err != nil {
		return w.discard(err)
	}

	if err := w.f.Sync(); err != nil {
		return w.discard(err)
	}

	if err := w.f.Close(); err != nil {
		return errors.Join(err, os.Remove(w.path+".tmp"))
	}

	if err := os.Rename(w.path+".tmp", w.path); err != nil {
		return errors.Join(err, os.Remove(w.path+".tmp"))
	}

	return syncDir(filepath.Dir(w.path))
}

// flushBlock adds the checksum, writes the block, and records it in the index.
func (w *Writer) flushBlock() error {
	if len(w.block) == 0 {
		return nil
	}

	w.block = binary.LittleEndian.AppendUint32(w.block,
		crc32.Checksum(w.block, crcTable))

	if _, err := w.f.Write(w.block); err != nil {
		return err
	}

	w.index = append(w.index, indexEntry{
		lastKey: bytes.Clone(w.lastKey),
		offset:  w.offset,
		size:    int64(len(w.block)),
	})

	w.offset += int64(len(w.block))
	w.block = w.block[:0]
	return nil
}

// discard closes and deletes the .tmp file after a failed write.
func (w *Writer) discard(err error) error {
	return errors.Join(err, w.f.Close(), os.Remove(w.path+".tmp"))
}

// encodeIndex returns the index block: for each data block its last key, offset
// and size, then a checksum over all of it.
func (w *Writer) encodeIndex() []byte {
	var b []byte
	for _, e := range w.index {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e.lastKey)))
		b = append(b, e.lastKey...)
		b = binary.LittleEndian.AppendUint64(b, uint64(e.offset))
		b = binary.LittleEndian.AppendUint64(b, uint64(e.size))
	}

	return binary.LittleEndian.AppendUint32(b, crc32.Checksum(b, crcTable))
}

// encodeFooter returns the fixed-size footer. The bloom fields are 0 until step 14.
func encodeFooter(indexOffset, indexSize int64) []byte {
	b := make([]byte, 0, footerSize)
	b = binary.LittleEndian.AppendUint64(b, 0) // bloomOffset
	b = binary.LittleEndian.AppendUint64(b, 0) // bloomSize
	b = binary.LittleEndian.AppendUint64(b, uint64(indexOffset))
	b = binary.LittleEndian.AppendUint64(b, uint64(indexSize))
	b = binary.LittleEndian.AppendUint32(b, version)
	b = binary.LittleEndian.AppendUint32(b, magic)
	return b
}

// syncDir flushes the folder, so the rename survives a crash.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}

	return errors.Join(d.Sync(), d.Close())
}
