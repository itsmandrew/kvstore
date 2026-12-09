package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestMeasureCompactBlocking(t *testing.T) {
	if testing.Short() {
		t.Skip("measurement, not a check")
	}

	s, err := OpenDurableStore(filepath.Join(t.TempDir(), "wal.log"), noSync)

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// 100,000 keys with 100-byte values
	value := make([]byte, 100)
	for i := range 100_000 {
		if err := s.Put(fmt.Appendf(nil, "key-%d", i), value); err != nil {
			t.Fatal(err)
		}
	}
	// A reader that keeps calling Get and remembers its slowest call
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var slowest time.Duration
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			begin := time.Now()
			_, _ = s.Get([]byte("key-1"))
			if d := time.Since(begin); d > slowest {
				slowest = d
			}
		}
	}()

	time.Sleep(10 * time.Millisecond) // Let reader get going
	begin := time.Now()
	if err := s.Compact(); err != nil {
		t.Fatal(err)
	}
	took := time.Since(begin)
	close(stop)
	wg.Wait()
	t.Logf("Compact took %v; the slowest Get waited %v", took, slowest)
}
