package record

import "errors"

// Type says what a record does.
type Type uint8

const (
	// TypePut sets a key to a value.
	TypePut Type = 1

	// TypeDelete removes a key. Its value is empty.
	TypeDelete Type = 2

	// TypeBatchBegin starts a batch. The records after it only count once a
	// TypeBatchCommit follows.
	TypeBatchBegin Type = 3

	// TypeBatchCommit ends a batch. Its records now count.
	TypeBatchCommit Type = 4
)

// MaxRecordSize is the largest allowed key plus value, in bytes.
const MaxRecordSize = 16 << 20 // 16 MiB

var (
	// ErrCorrupt means a record's checksum did not match its contents.
	ErrCorrupt = errors.New("record: corrupt")

	// ErrTooLarge means a record's lengths exceed MaxRecordSize.
	ErrTooLarge = errors.New("record: too large")
)

// Record is one operation in the log.
type Record struct {
	Type  Type
	Key   []byte
	Value []byte
}
