package store

import (
	"bytes"

	"github.com/itsmandrew/kvstore/internal/record"
)

// Batch collects puts and deletes that SegmentStore.Apply writes as one unit:
// after a crash, either all of them are there or none are.
type Batch struct {
	ops []record.Record
}

// NewBatch returns an empty Batch.
func NewBatch() *Batch {
	return &Batch{}
}

// Put adds a put to the batch. It copies key and value.
func (b *Batch) Put(key, value []byte) {
	b.ops = append(b.ops, record.Record{
		Type:  record.TypePut,
		Key:   bytes.Clone(key),
		Value: bytes.Clone(value),
	})
}

// Delete adds a delete to the batch. It copies key.
func (b *Batch) Delete(key []byte) {
	b.ops = append(b.ops, record.Record{
		Type: record.TypeDelete,
		Key:  bytes.Clone(key),
	})
}
