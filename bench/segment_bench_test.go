package bench

import (
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

func BenchmarkSegmentStorePutSync(b *testing.B) {
	for _, writers := range []int{1, 64} {
		b.Run(fmt.Sprintf("writers=%d", writers), func(b *testing.B) {
			// Default policy: sync on every write
			s, err := store.OpenSegmentStore(b.TempDir())

			if err != nil {
				b.Fatalf("OpenSegmentStore() error: %v", err)
			}

			b.Cleanup(func() { _ = s.Close() })

			value := make([]byte, 100)
			var next atomic.Int64
			var wg sync.WaitGroup

			b.ResetTimer()
			for range writers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						i := next.Add(1)
						if i > int64(b.N) {
							return
						}
						if err := s.Put(fmt.Appendf(nil, "key-%d", i), value); err != nil {
							b.Error(err)
							return
						}
					}
				}()
			}
			wg.Wait()
		})
	}
}

func BenchmarkSegmentStoreSeqWrite(b *testing.B) {
	s, err := store.OpenSegmentStore(b.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever))

	if err != nil {
		b.Fatalf("OpenSegmentStore() error: %v", err)
	}

	b.Cleanup(func() { _ = s.Close() })

	// Build the keys first, so timer measures the store and not fmt.
	keys := make([][]byte, b.N)
	for i := range keys {
		keys[i] = fmt.Appendf(nil, "key-%09d", i)
	}

	value := make([]byte, 100)

	b.SetBytes(int64(len(keys[0]) + len(value)))
	b.ReportAllocs()
	b.ResetTimer()

	for i := range b.N {
		if err := s.Put(keys[i], value); err != nil {
			b.Fatalf("Put() error: %v", err)
		}
	}
}

func BenchmarkSegmentStoreRandWrite(b *testing.B) {
	s, err := store.OpenSegmentStore(b.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever))

	if err != nil {
		b.Fatalf("OpenSegmentStore() error: %v", err)
	}
	b.Cleanup(func() { _ = s.Close() })

	// Fixed set of keys, so random picks overwrite each other like real traffic.
	const keyspace = 100_000
	pool := make([][]byte, keyspace)

	for i := range pool {
		pool[i] = fmt.Appendf(nil, "key-%09d", i)
	}
	// Pick the order up front, w/ a fixed seed, so every run does the same work
	rng := rand.New(rand.NewPCG(1, 2))
	picks := make([]int, b.N)

	for i := range picks {
		picks[i] = rng.IntN(keyspace)
	}

	value := make([]byte, 100)

	b.SetBytes(int64(len(pool[0]) + len(value)))
	b.ReportAllocs()
	b.ResetTimer()
	for _, p := range picks {
		if err := s.Put(pool[p], value); err != nil {
			b.Fatalf("Put() error: %v", err)
		}
	}
}

func BenchmarkSegmentStoreRandRead(b *testing.B) {
	s, err := store.OpenSegmentStore(b.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever))

	if err != nil {
		b.Fatalf("OpenSegmentStore() error: %v", err)
	}

	b.Cleanup(func() { _ = s.Close() })

	// Load every key once, outside the timer. Gets then have something to find.
	const keyspace = 100_000
	value := make([]byte, 100)
	pool := make([][]byte, keyspace)

	for i := range pool {
		pool[i] = fmt.Appendf(nil, "key-%09d", i)
		if err := s.Put(pool[i], value); err != nil {
			b.Fatalf("Put() error: %v", err)
		}
	}

	// Pick the order up front, with a fixed seed, so every run does the same work.
	rng := rand.New(rand.NewPCG(1, 2))
	picks := make([]int, b.N)

	for i := range picks {
		picks[i] = rng.IntN(keyspace)
	}

	b.SetBytes(int64(len(value)))
	b.ReportAllocs()
	b.ResetTimer()

	for _, p := range picks {
		got, err := s.Get(pool[p])
		if err != nil {
			b.Fatalf("Get(%s) error: %v", pool[p], err)
		}
		if len(got) != len(value) {
			b.Fatalf("Get(%s) returned %d bytes, want %d", pool[p], len(got), len(value))
		}
	}
}

func BenchmarkSegmentStoreMixed(b *testing.B) {
	s, err := store.OpenSegmentStore(b.TempDir(),
		wal.WithSegmentSyncPolicy(wal.SyncNever))

	if err != nil {
		b.Fatalf("OpenSegmentStore() error: %v", err)
	}

	b.Cleanup(func() { _ = s.Close() })

	// Load every key once, outside the timer, so reads find something.
	const keyspace = 100_000
	value := make([]byte, 100)
	pool := make([][]byte, keyspace)

	for i := range pool {
		pool[i] = fmt.Appendf(nil, "key-%09d", i)
		if err := s.Put(pool[i], value); err != nil {
			b.Fatalf("Put() error: %v", err)
		}
	}

	// Decide every operation up front, with a fixed seed: which key and whether
	// it is a write (20%) or a read (80%)
	rng := rand.New(rand.NewPCG(1, 2))
	picks := make([]int, b.N)
	writes := make([]bool, b.N)

	for i := range picks {
		picks[i] = rng.IntN(keyspace)
		writes[i] = rng.IntN(100) < 20
	}

	b.SetBytes(int64(len(value)))
	b.ReportAllocs()
	b.ResetTimer()

	for i, p := range picks {
		if writes[i] {
			if err := s.Put(pool[p], value); err != nil {
				b.Fatalf("Put() error: %v", err)
			}
			continue
		}
		if _, err := s.Get(pool[p]); err != nil {
			b.Fatalf("Get(%s) error: %v", pool[p], err)
		}
	}
}
