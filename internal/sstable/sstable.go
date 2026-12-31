package sstable

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/itsmandrew/kvstore/internal/record"
)

// File format constants. See docs/sstable-format.md.
const (
	defaultBlockSize = 4096       // target size of a data block, including its checksum
	entryHeaderSize  = 9          // keyLen (4) + valLen (4) + type (1)
	crcSize          = 4          // one checksum at the end of each block and the index
	footerSize       = 40         // the footer is always the last 40 bytes of the file
	version          = 1          // format version, stored in the footer
	magic            = 0x4B565354 // identifies an sstable file, stored in the footer
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

var (
	// ErrOutOfOrder is returned by Add when a key is not greater than the one
	// before it.
	ErrOutOfOrder = errors.New("sstable: keys must be added in increasing order")

	// ErrTooLarge is returned by Add when an entry cannot fit in one block.
	ErrTooLarge = errors.New("sstable: entry larger than a block")

	// ErrCorrupt is returned when a table fails a checksum or has a bad structure.
	ErrCorrupt = errors.New("sstable: corrupt")
)

// Iterator walks every entry of a table in key order.
type Iterator struct {
	r     *Reader
	rest  []byte // entries of the current block that haven't been read yet
	key   []byte
	value []byte
	valid bool
	err   error
	block int
	typ   record.Type
}

// Iterator returns an iterator positioned at the first entry.
func (r *Reader) Iterator() *Iterator {
	it := &Iterator{r: r}
	if len(r.index) == 0 {
		return it
	}

	it.rest, it.err = r.readBlock(r.index[0])
	if it.err == nil {
		it.Next()
	}

	return it
}

// Valid reports whether the iterator points at an entry.
func (it *Iterator) Valid() bool { return it.valid }

// Next moves to the following entry
func (it *Iterator) Next() {

	// Move on to the next block while this one is used up.
	for len(it.rest) == 0 {
		if it.block+1 >= len(it.r.index) {
			it.valid = false // last block
			return
		}

		it.block++
		it.rest, it.err = it.r.readBlock(it.r.index[it.block])
		if it.err != nil {
			it.valid = false
			return
		}
	}

	it.key, it.value, it.typ, it.rest, it.err = decodeEntry(it.rest)
	it.valid = it.err == nil
}

// Key returns the current key.
func (it *Iterator) Key() []byte { return it.key }

// Value returns the current value.
func (it *Iterator) Value() []byte { return it.value }

// Type returns record.TypePut or record.TypeDelete
func (it *Iterator) Type() record.Type { return it.typ }

// Err returns the first error the iterator hit. Check it after the loop.
func (it *Iterator) Err() error { return it.err }

// Entry is what a table stores for one key.
type Entry struct {
	Value []byte      // empty for a tombstone
	Type  record.Type // record.TypePut or record.TypeDelete
}

// indexEntry says where one finished data block is and the last key in it.
type indexEntry struct {
	lastKey []byte
	offset  int64 // where the block starts in the file
	size    int64 // block length including its checksum
}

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

// Reader looks up keys in one finished table.
type Reader struct {
	f     *os.File
	index []indexEntry // one entry per data block, kept in memory
}

// Open reads the footer and the index of the table at path.
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	index, err := readIndex(f)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}

	return &Reader{f: f, index: index}, nil
}

// Get returns the entry for key. The bool is false if the table has no such key.
func (r *Reader) Get(key []byte) (Entry, bool, error) {
	// The first block whose last key is >= key is the only one that can hold it.
	i := sort.Search(len(r.index), func(i int) bool {
		return bytes.Compare(r.index[i].lastKey, key) >= 0
	})

	if i == len(r.index) {
		return Entry{}, false, nil
	}

	block, err := r.readBlock(r.index[i])
	if err != nil {
		return Entry{}, false, err
	}
	return findInBlock(block, key)
}

// Close closes the table file.
func (r *Reader) Close() error { return r.f.Close() }

// readBlock reads one data block, checks it checksum, and returns it entries without
// the checksum.
func (r *Reader) readBlock(e indexEntry) ([]byte, error) {
	buf, err := readAt(r.f, e.offset, e.size)

	if err != nil {
		return nil, err
	}

	block, sum := buf[:len(buf)-crcSize], buf[len(buf)-crcSize:]
	if crc32.Checksum(block, crcTable) != binary.LittleEndian.Uint32(sum) {
		return nil, ErrCorrupt
	}

	return block, nil
}

// decodeEntry reads the first entry of block and returns the rest of the block.
func decodeEntry(block []byte) (key, value []byte, typ record.Type, rest []byte, err error) {
	if len(block) < entryHeaderSize {
		return nil, nil, 0, nil, ErrCorrupt
	}

	keyLen := int(binary.LittleEndian.Uint32(block[0:]))
	valLen := int(binary.LittleEndian.Uint32(block[4:]))
	typ = record.Type(block[8])
	end := entryHeaderSize + keyLen + valLen

	if end > len(block) || (typ != record.TypePut && typ != record.TypeDelete) {
		return nil, nil, 0, nil, ErrCorrupt
	}

	return block[entryHeaderSize : entryHeaderSize+keyLen], block[entryHeaderSize+keyLen : end], typ, block[end:], nil
}

// readIndex checks the footer and the index block, and returns the decoded index.
func readIndex(f *os.File) ([]indexEntry, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}

	if st.Size() < footerSize {
		return nil, ErrCorrupt
	}

	footer, err := readAt(f, st.Size()-footerSize, footerSize)
	if err != nil {
		return nil, err
	}

	bloomOffset := binary.LittleEndian.Uint64(footer[0:])
	bloomSize := binary.LittleEndian.Uint64(footer[8:])
	indexOffset := int64(binary.LittleEndian.Uint64(footer[16:]))
	indexSize := int64(binary.LittleEndian.Uint64(footer[24:]))

	if binary.LittleEndian.Uint32(footer[36:]) != magic ||
		binary.LittleEndian.Uint32(footer[32:]) != version ||
		bloomOffset != 0 || bloomSize != 0 || // version 1 has no bloom block
		indexOffset < 0 || indexSize < crcSize ||
		indexOffset+indexSize != st.Size()-footerSize { // the index sits right before the footer
		return nil, ErrCorrupt
	}

	buf, err := readAt(f, indexOffset, indexSize)
	if err != nil {
		return nil, err
	}

	body, sum := buf[:len(buf)-crcSize], buf[len(buf)-crcSize:]
	if crc32.Checksum(body, crcTable) != binary.LittleEndian.Uint32(sum) {
		return nil, ErrCorrupt
	}

	var index []indexEntry
	for len(body) > 0 {
		if len(body) < 4 {
			return nil, ErrCorrupt
		}

		keyLen := int(binary.LittleEndian.Uint32(body))
		if len(body) < 4+keyLen+16 {
			return nil, ErrCorrupt
		}

		e := indexEntry{
			lastKey: bytes.Clone(body[4 : 4+keyLen]),
			offset:  int64(binary.LittleEndian.Uint64(body[4+keyLen:])),
			size:    int64(binary.LittleEndian.Uint64(body[12+keyLen:])),
		}

		if e.offset < 0 || e.size < crcSize || e.offset+e.size > indexOffset {
			return nil, ErrCorrupt
		}

		index = append(index, e)
		body = body[20+keyLen:]
	}

	return index, nil
}

// findInBlock scans one block's entries for key. Entries are sorted, so it can
// stop at the first key that is bigger.
func findInBlock(block, key []byte) (Entry, bool, error) {
	for len(block) > 0 {
		if len(block) < entryHeaderSize {
			return Entry{}, false, ErrCorrupt
		}

		keyLen := int(binary.LittleEndian.Uint32(block[0:]))
		valLen := int(binary.LittleEndian.Uint32(block[4:]))
		typ := record.Type(block[8])
		end := entryHeaderSize + keyLen + valLen

		if end > len(block) || (typ != record.TypePut && typ != record.TypeDelete) {
			return Entry{}, false, ErrCorrupt
		}

		k := block[entryHeaderSize : entryHeaderSize+keyLen]
		switch c := bytes.Compare(k, key); {
		case c == 0:
			return Entry{Value: bytes.Clone(block[entryHeaderSize+keyLen : end]), Type: typ}, true, nil
		case c > 0:
			return Entry{}, false, nil // sorted, so the key would have been before this
		}

		block = block[end:]
	}

	return Entry{}, false, nil
}

// readAt reads exactly n bytes at offset off.
func readAt(f *os.File, off, n int64) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(io.NewSectionReader(f, off, n), buf); err != nil {
		return nil, err
	}
	return buf, nil
}
