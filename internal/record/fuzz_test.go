package record

import (
	"bytes"
	"testing"
)

func FuzzDecode(f *testing.F) {
	valid := Encode(Record{Type: TypePut, Key: []byte("name"), Value: []byte("andrew")})

	// Seeds: starting inputs the fuzzer mutates
	f.Add(valid)
	f.Add(Encode(Record{Type: TypeDelete, Key: []byte("name")}))
	f.Add([]byte{})
	f.Add(valid[:5])            // truncated header
	f.Add(valid[:headerSize+1]) // truncated body

	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := Decode(bytes.NewReader(data))
		if err != nil {
			return // rejecting bad input is fine, panicking is not
		}

		// Anything accepted must re-encode to the bytes that were read
		got := Encode(r)
		if !bytes.HasPrefix(data, got) {
			t.Errorf("re-encoded record = %x, not a prefix of input %x", got, data)
		}
	})
}
