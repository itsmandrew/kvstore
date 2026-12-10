package wal

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

func TestRotationHappensAtTheLimit(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close() error: %v", err)
		}
	})

	r := record.Record{Type: record.TypePut, Key: []byte("key"), Value: []byte("value")}
	size := int64(record.EncodedSize(len(r.Key), len(r.Value))) // 25

	for i := 0; i < 5; i++ {
		if err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	// 4 records fill segment 1 exactly (100 bytes), the 5th starts segment 2
	want := map[string]int64{
		"000001.log": 4 * size,
		"000002.log": 1 * size,
	}

	for name, wantSize := range want {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("Stat(%s) error: %v", name, err)
		}
		if info.Size() != wantSize {
			t.Errorf("%s is %d bytes, want %d", name, info.Size(), wantSize)
		}
	}
}

func TestReplayReadsAllSegmentsInOrder(t *testing.T) {
	dir := t.TempDir()

	var want []record.Record

	for i := 0; i < 10; i++ {
		want = append(want, record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		})
	}

	// Write the first 10 records across several segments, then close
	w, err := OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	for _, r := range want {
		if err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// Reopen and add one more, must continue in the newest segment
	w, err = OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("reopen error: %v", err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close() error: %v", err)
		}
	})

	extra := record.Record{Type: record.TypePut, Key: []byte("k10"), Value: []byte("v10")}

	if err := w.Append(extra); err != nil {
		t.Fatalf("Append() after reopen error: %v", err)
	}

	want = append(want, extra)

	// Replay must return all 11 records, oldest first
	var got []record.Record
	err = w.Replay(func(r record.Record) error {
		got = append(got, r)
		return nil
	})

	if err != nil {
		t.Fatalf("Replay() error: %v", err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replayed %d records, want %d (or order differs)\ngot:  %v\nwant: %v", len(got), len(want), got, want)
	}
}
