// Package storetest provides tests that every store.Store implementation must pass.
package storetest

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
)

// RunStoreSuite runs the shared Store tests. newStore must return a fresh,
// empty store each time it is called.
func RunStoreSuite(t *testing.T, newStore func(t *testing.T) store.Store) {
	t.Run("PutThenGet", func(t *testing.T) {
		s := newStore(t)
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
	})

	t.Run("Overwrite", func(t *testing.T) {
		s := newStore(t)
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
	})

	t.Run("DeleteThenGet", func(t *testing.T) {
		s := newStore(t)
		t.Cleanup(func() { _ = s.Close() })

		if err := s.Put([]byte("name"), []byte("andrew")); err != nil {
			t.Fatalf("Put() error = %v", err)
		}

		if err := s.Delete([]byte("name")); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}

		_, err := s.Get([]byte("name"))
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get() error = %v, want %v", err, store.ErrNotFound)
		}
	})

	t.Run("GetMissingKey", func(t *testing.T) {
		s := newStore(t)
		t.Cleanup(func() { _ = s.Close() })

		_, err := s.Get([]byte("name"))
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get() error = %v, want %v", err, store.ErrNotFound)
		}
	})

	t.Run("DeleteMissingKey", func(t *testing.T) {
		s := newStore(t)
		t.Cleanup(func() { _ = s.Close() })

		if err := s.Delete([]byte("never-stored")); err != nil {
			t.Errorf("Delete() error = %v, want nil", err)
		}
	})

	t.Run("EmptyValueVsMissingKey", func(t *testing.T) {
		s := newStore(t)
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
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("Get(missing) error = %v, want %v", err, store.ErrNotFound)
		}
	})

	t.Run("PutCopiesValue", func(t *testing.T) {
		s := newStore(t)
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
	})

	t.Run("GetCopiesValue", func(t *testing.T) {
		s := newStore(t)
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
	})

	t.Run("Concurrent", func(t *testing.T) {
		s := newStore(t)
		t.Cleanup(func() { _ = s.Close() })

		// Counter for "how many goroutines are still running" w/o this the test would finish
		// before the goroutines do
		var wg sync.WaitGroup

		// Loop that runs 50 times, each pass starts one goroutine
		for i := range 50 {
			wg.Add(1)
			// go starts the function that follows in a new goroutine (lightweight thread) that
			// runs at the same time as others.
			go func(i int) {

				// Subtracts 1 from the counter when this goroutine finishes, defer
				// makes it happen even if the function exits early
				defer wg.Done()

				for j := range 200 {
					// Only 10 keys, so the 50 goroutines keep hitting the same ones.
					key := fmt.Appendf(nil, "key-%d", j%10)
					value := fmt.Appendf(nil, "value-%d-%d", i, j)

					if err := s.Put(key, value); err != nil {
						t.Errorf("Put() error: %v", err)
					}

					// Another goroutine may have deleted the key, so ErrNotFound is fine.
					if _, err := s.Get(key); err != nil && !errors.Is(err, store.ErrNotFound) {
						t.Errorf("Get() error: %v", err)
					}

					if err := s.Delete(key); err != nil {
						t.Errorf("Delete() error: %v", err)
					}
				}
			}(i)
		}
		wg.Wait()
	})
}
