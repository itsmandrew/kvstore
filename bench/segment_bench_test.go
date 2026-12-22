package bench

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/itsmandrew/kvstore/internal/store"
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
				wg.Wait()
			}
		})
	}
}
