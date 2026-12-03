package record

import "errors"

// Type says what a record does
type Type uint8

const (
	// TypePut sets a key to a value
	TypePut Type = 1

	// TypeDelete removes a key. Its value is empty.
	TypeDelete Type = 2
)

// Record is one operation in the log
type Record struct {
	Type  Type
	Key   []byte
	Value []byte
}

// ErrCorrupt means a record's checksum did not match its contents
var ErrCorrupt = errors.New("record: corrupt")
