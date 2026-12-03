package record

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

const headerSize = 13 // Crc 4 + keyLen 4 + valLen 4 + type 1

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// Encode returns the on-disk bytes for r.
func Encode(r Record) []byte {
	// Allocates the whole record at once, with room for header, key and value
	buf := make([]byte, headerSize+len(r.Key)+len(r.Value))

	// Writes 32 bit number into 4 bytes, little-endian, "starting at byte 4"
	binary.LittleEndian.PutUint32(buf[4:], uint32(len(r.Key))) // len returns int, so converted to 4-byte size
	binary.LittleEndian.PutUint32(buf[8:], uint32(len(r.Value)))

	// Single type byte, right after the 2 length
	buf[12] = byte(r.Type)

	// Copies the key in right after the header
	copy(buf[headerSize:], r.Key)

	// Copies the value in right after the key
	copy(buf[headerSize+len(r.Key):], r.Value)

	// Stores the checksum in the first 4 bytes, comes last.
	// Computes the checksum over everything after the CRC field
	binary.LittleEndian.PutUint32(buf[0:], crc32.Checksum(buf[4:], crcTable))
	return buf
}

// Decode reads one record from rd.
func Decode(rd io.Reader) (Record, error) {

	// 13-byte buffer to read into
	header := make([]byte, headerSize)

	// Fills in header from the reader. ReadFull keeps calling until buffer is full
	if _, err := io.ReadFull(rd, header); err != nil {
		return Record{}, err
	}

	// Reads 4 bytes as a little-endian number
	keyLen := int(binary.LittleEndian.Uint32(header[4:]))
	valLen := int(binary.LittleEndian.Uint32(header[8:]))

	if keyLen+valLen > MaxRecordSize {
		return Record{}, ErrTooLarge
	}

	// Buffer for both the key and value
	body := make([]byte, keyLen+valLen)

	if _, err := io.ReadFull(rd, body); err != nil {
		// After a good header, a clean EOF isn't clean; record is cut off
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF // header was fine, eof here is a torn
		}
		return Record{}, err
	}

	// Checksum of the header AFTER the CRC field: lengths and type
	sum := crc32.Checksum(header[4:], crcTable)

	// Continues the same checksum over the key and value, the result equals one checksum
	// over both slices together, which is how Encode computed it
	sum = crc32.Update(sum, crcTable, body)

	if sum != binary.LittleEndian.Uint32(header[0:]) {
		return Record{}, ErrCorrupt
	}

	// Split the buffer into the key and the value
	return Record{
		Type:  Type(header[12]),
		Key:   body[:keyLen],
		Value: body[keyLen:],
	}, nil
}
