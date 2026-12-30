package sstable

import (
	"errors"
	"hash/crc32"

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
