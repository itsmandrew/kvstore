package sstable

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"sort"

	"github.com/itsmandrew/kvstore/internal/record"
)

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

	buf, err := readAt(r.f, r.index[i].offset, r.index[i].size)
	if err != nil {
		return Entry{}, false, err
	}

	block, sum := buf[:len(buf)-crcSize], buf[len(buf)-crcSize:]
	if crc32.Checksum(block, crcTable) != binary.LittleEndian.Uint32(sum) {
		return Entry{}, false, ErrCorrupt
	}

	return findInBlock(block, key)
}

// Close closes the table file.
func (r *Reader) Close() error { return r.f.Close() }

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
