package store

import "errors"

// ErrNotFound is returned by Get when the key DNE
var ErrNotFound = errors.New("store: key not found")

var ErrClosed = errors.New("store: closed")

// Store is a key value store
type Store interface {
	Get(key []byte) ([]byte, error)
	Put(key []byte, value []byte) error
	Delete(key []byte) error
	Close() error
}
