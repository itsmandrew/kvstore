package record

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		rec  Record
	}{
		{"put", Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")}},
		{"delete", Record{Type: TypeDelete, Key: []byte("name")}},
		{"empty key", Record{Type: TypePut, Key: []byte{}, Value: []byte("k")}},
		{"empty value", Record{Type: TypePut, Key: []byte("k"), Value: []byte{}}},
		{"large value", Record{Type: TypePut, Key: []byte("k"), Value: bytes.Repeat([]byte("x"), 1<<20)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := Encode(tt.rec)

			got, err := Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("Decode() error: %v", err)
			}

			if got.Type != tt.rec.Type {
				t.Fatalf("Type incorrect, got: %v, want: %v", got.Type, tt.rec.Type)
			}

			if !bytes.Equal(got.Key, tt.rec.Key) {
				t.Fatalf("Key incorrect, got: %.40q (len %d), want: %.40q (len %d)",
					got.Key, len(got.Key), tt.rec.Key, len(tt.rec.Key))
			}

			if !bytes.Equal(got.Value, tt.rec.Value) {
				t.Fatalf("Value incorrect, got: %.40q (len %d), want: %.40q (len %d)",
					got.Value, len(got.Value), tt.rec.Value, len(tt.rec.Value))
			}
		})
	}
}

func TestEncodeLength(t *testing.T) {
	r := Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")}
	if got, want := len(Encode(r)), headerSize+len(r.Key)+len(r.Value); got != want {
		t.Errorf("len(Encode()) = %d, want %d", got, want)
	}
}

func TestDecodeCorrupt(t *testing.T) {
	data := Encode(Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")})
	data[headerSize] ^= 0x01 // Flip one bit in the key

	_, err := Decode(bytes.NewReader(data))
	if !errors.Is(err, ErrCorrupt) {
		t.Errorf("Decode() error = %v, want %v", err, ErrCorrupt)
	}
}

func TestDecodeCleanEOF(t *testing.T) {
	_, err := Decode(bytes.NewReader(nil))
	if !errors.Is(err, io.EOF) {
		t.Errorf("Decode() error = %v, want %v", err, io.EOF)
	}
}

func TestDecodeTruncatedHeader(t *testing.T) {
	data := Encode(Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")})

	_, err := Decode(bytes.NewReader(data[:5]))

	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Decode() error = %v, want %v", err, io.ErrUnexpectedEOF)
	}

}

func TestDecodeTruncatedBody(t *testing.T) {
	data := Encode(Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")})

	_, err := Decode(bytes.NewReader(data[:headerSize+1]))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Decode() error = %v, want %v", err, io.ErrUnexpectedEOF)
	}
}

func TestDecodeTooLarge(t *testing.T) {
	data := Encode(Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")})

	binary.LittleEndian.PutUint32(data[8:], MaxRecordSize+1)

	// Keep the header checkSum valid, so the size limit is what rejects it
	binary.LittleEndian.PutUint32(data[13:], crc32.Checksum(data[4:13], crcTable))

	_, err := Decode(bytes.NewReader(data))
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("Decode() error = %v, want %v", err, ErrTooLarge)
	}

}
