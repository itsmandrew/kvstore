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

func TestMemStore_DeleteMissingKey(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Delete([]byte("never-stored")); err != nil {
		t.Errorf("Delete() error = %v, want nil", err)
	}
}

func TestMemStore_EmptyValueVsMissingKey(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Put([]byte("empty"), []byte{}); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	got, err := s.Get([]byte("empty"))
	if err != nil {
		t.Fatalf("Get(empty) error = %v, want nil", err)
	}
	if len(got) != 0 {
		t.Errorf("Get(empty) = %q, want empty value", got)
	}

	_, err = s.Get([]byte("missing"))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(missing) error = %v, want %v", err, ErrNotFound)
	}
}

func TestMemStore_PutCopiesValue(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	value := []byte("andrew")
	if err := s.Put([]byte("name"), value); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	value[0] = 'X'

	got, err := s.Get([]byte("name"))
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	if !bytes.Equal(got, []byte("andrew")) {
		t.Fatalf("Get() = %q, want %q: store shares memory with the caller", got, "andrew")
	}
}

func TestMemStore_GetCopiesValue(t *testing.T) {
	s := NewMemStore()
	t.Cleanup(func() { _ = s.Close() })

	if err := s.Put([]byte("name"), []byte("andrew")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	got, err := s.Get([]byte("name"))
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	got[0] = 'X'

	got, err = s.Get([]byte("name"))
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	if !bytes.Equal(got, []byte("andrew")) {
		t.Fatalf("Get() = %q, want %q: store shares memory with the caller", got, "andrew")
	}
}
