package wal

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
)

func BenchmarkAppend(b *testing.B) {
	policies := []struct {
		name string
		opts []Option
	}{
		{"SyncAlways", nil}, // Default
		{"SyncInterval", []Option{WithSyncInterval(10 * time.Millisecond)}},
		{"SyncNever", []Option{WithSyncPolicy(SyncNever)}},
	}

	r := record.Record{Type: record.TypePut, Key: []byte("key"), Value: []byte("value")}

	for _, p := range policies {
		b.Run(p.name, func(b *testing.B) {
			w, err := Open(filepath.Join(b.TempDir(), "wal.log"), p.opts...)
			if err != nil {
				b.Fatalf("Open() error: %v", err)
			}
			b.Cleanup(func() { _ = w.Close() })
			b.ResetTimer()
			for range b.N {
				if err := w.Append(r); err != nil {
					b.Fatalf("Append() error: %v", err)
				}
			}
		})
	}
}
