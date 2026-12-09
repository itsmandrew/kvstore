package record

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

const headerSize = 17 // CRC 4 + keylen 4 + vallen 4 + type 1 + headerCRC 4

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

	// Checksum of the lengths and type, stored in the header
	headerSum := crc32.Checksum(buf[4:13], crcTable)
	binary.LittleEndian.PutUint32(buf[13:], headerSum)

	// Full checksum: continue over the key and value
	binary.LittleEndian.PutUint32(buf[0:], crc32.Update(headerSum, crcTable, buf[headerSize:]))

	return buf
}

// Decode reads one record from rd.
func Decode(rd io.Reader) (Record, error) {

	// 17-byte buffer to read into
	header := make([]byte, headerSize)

	// Fills in header from the reader. ReadFull keeps calling until buffer is full
	if _, err := io.ReadFull(rd, header); err != nil {
		return Record{}, err
	}

	// Check the lengths and type before trusting them
	headerSum := crc32.Checksum(header[4:13], crcTable)

	if headerSum != binary.LittleEndian.Uint32(header[13:]) {
		return Record{}, ErrCorrupt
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
			err = io.ErrUnexpectedEOF // header was fine, eof here is a torn record
		}
		return Record{}, err
	}

	// Continue the header checksum over the key and value, as Encode did
	sum := crc32.Update(headerSum, crcTable, body)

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

// EncodedSize returns how many bytes a record with these lengths take on disk
func EncodedSize(keyLen, valLen int) int {
	return headerSize + keyLen + valLen
}
