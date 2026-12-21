package record

import "errors"

// Type says what a record does
type Type uint8

const (
	// TypePut sets a key to a value
	TypePut Type = 1

	// TypeDelete removes a key. Its value is empty.
	TypeDelete Type = 2

	// TypeBatchCommit follows.
	TypeBatchBegin Type = 3

	// TypeBatchCommit ends a batch. Records now count.
	TypeBatchCommit Type = 4
)

// Record is one operation in the log
type Record struct {
	Type  Type
	Key   []byte
	Value []byte
}

// MaxRecordSize is the largest allowed key plus value, in bytes
const MaxRecordSize = 16 << 20 // 16MiB

// ErrCorrupt means a record's checksum did not match its contents
var ErrCorrupt = errors.New("record: corrupt")

// ErrTooLarge means a record's lengths exceed MaxRecordSize
var ErrTooLarge = errors.New("record: too large")
