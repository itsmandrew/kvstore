package store

import (
	"bytes"
	"errors"
	"testing"
)

func TestMemStore_PutThenGet(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Put([]byte("name"), []byte("andrew")); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	got, err := s.Get([]byte("name"))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	want := []byte("andrew")
	if !bytes.Equal(got, want) {
		t.Errorf("Get() = %q, want %q", got, want)
	}
}

func TestMemStore_Overwrite(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Put([]byte("name"), []byte("josh")); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	if err := s.Put([]byte("name"), []byte("andrew")); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	got, err := s.Get([]byte("name"))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	want := []byte("andrew")

	if !bytes.Equal(got, want) {
		t.Errorf("Get() = %q, want %q", got, want)
	}
}

func TestMemStore_DeleteThenGet(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Put([]byte("name"), []byte("andrew")); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	if err := s.Delete([]byte("name")); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	_, err := s.Get([]byte("name"))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() error = %v, want %v", err, ErrNotFound)
	}
}

func TestMemStore_GetMissingKey(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	_, err := s.Get([]byte("name"))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Get() error = %v, want %v", err, ErrNotFound)
	}
}
