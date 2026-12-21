package store

import (
	"bytes"

	"github.com/itsmandrew/kvstore/internal/record"
)

type Batch struct {
	ops []record.Record
}

func NewBatch() *Batch {
	return &Batch{}
}

func (b *Batch) Put(key, value []byte) {
	b.ops = append(b.ops, record.Record{
		Type:  record.TypePut,
		Key:   bytes.Clone(key),
		Value: bytes.Clone(value),
	})
}

func (b *Batch) Delete(key []byte) {
	b.ops = append(b.ops, record.Record{
		Type: record.TypeDelete,
		Key:  bytes.Clone(key),
	})
}
