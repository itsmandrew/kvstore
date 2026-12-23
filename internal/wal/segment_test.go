package wal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/record"
)

// recordingFile writes down each call it gets, and does nothing else
type recordingFile struct {
	file
	calls []string
}

func (f *recordingFile) Write(p []byte) (int, error) {
	f.calls = append(f.calls, "write")
	return len(p), nil
}

func (f *recordingFile) Sync() error {
	f.calls = append(f.calls, "sync")
	return nil
}

func (f *recordingFile) Close() error {
	f.calls = append(f.calls, "close")
	return nil
}

// spyFile records the order of Sync and Close calls, then does the real thing
type spyFile struct {
	file
	events *[]string
}

func (f *spyFile) Sync() error {
	*f.events = append(*f.events, "sync")
	return f.file.Sync()
}

func (f *spyFile) Close() error {
	*f.events = append(*f.events, "close")
	return f.file.Close()
}

func TestRotateSyncsOldSegmentBeforeClosing(t *testing.T) {
	w, err := OpenDir(t.TempDir(), WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	defer func() {
		if err := w.Close(); err != nil {
			t.Errorf("Close() error: %v", err)
		}
	}()

	var events []string
	w.f = &spyFile{file: w.f, events: &events}

	r := record.Record{Type: record.TypePut, Key: []byte("key"), Value: []byte("value")}

	for i := 0; i < 4; i++ { // Triggers rotations
		if _, err := w.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	// 4 appends + 1 sync from rotate, then close
	want := []string{"sync", "sync", "sync", "sync", "sync", "close"}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}

}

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
		if _, err := w.Append(r); err != nil {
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
		if _, err := w.Append(r); err != nil {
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

	if _, err := w.Append(extra); err != nil {
		t.Fatalf("Append() after reopen error: %v", err)
	}

	want = append(want, extra)

	// Replay must return all 11 records, oldest first
	var got []record.Record
	_, err = w.Replay(func(r record.Record) error {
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

func TestSegmentedAppendSyncsByDefault(t *testing.T) {
	f := &fakeFile{}
	s := &SegmentedWAL{f: f}

	if _, err := s.Append(record.Record{Type: record.TypePut, Key: []byte("a")}); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	want := []string{"write", "sync"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}
}

func TestSegmentedAppendDoesNotSyncWithSyncNever(t *testing.T) {
	f := &fakeFile{}
	s := &SegmentedWAL{f: f}
	WithSegmentSyncPolicy(SyncNever)(s)

	if _, err := s.Append(record.Record{Type: record.TypePut, Key: []byte("a")}); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	want := []string{"write"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}
}

func TestSegmentedSyncIntervalSyncsUntilClose(t *testing.T) {
	f := &signalFile{synced: make(chan struct{}, 1)}
	s := &SegmentedWAL{f: f}

	WithSegmentSyncInterval(time.Millisecond)(s)
	s.startSyncLoop()

	select {
	case <-f.synced:
	case <-time.After(5 * time.Second):
		t.Fatal("no background sync")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	select { // Clear any signal sent before Close returned
	case <-f.synced:
	default:
	}

	select {
	case <-f.synced:
		t.Error("synced after Close: goroutine still running")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestOpenDirStartsSyncLoopForInterval(t *testing.T) {
	s, err := OpenDir(t.TempDir(), WithSegmentSyncInterval(time.Millisecond))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	if s.stop == nil {
		t.Errorf("sync loop was not started")
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
}

func TestOpenDirRejectsNonPositiveInterval(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Millisecond} {
		s, err := OpenDir(t.TempDir(), WithSegmentSyncInterval(d))
		if err == nil {
			_ = s.Close()
			t.Errorf("OpenDir() with interval %v: want error, got nil", d)
		}
	}
}

func TestSyncLoopAndRotationDoNotRace(t *testing.T) {
	s, err := OpenDir(t.TempDir(), WithMaxSegmentSize(100), WithSegmentSyncInterval(time.Microsecond))

	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	r := record.Record{Type: record.TypePut, Key: []byte("key"), Value: []byte("value")}

	for i := 0; i < 100; i++ { // 25 rotations
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
}

func TestCloseSyncUnflushedRecordsForInterval(t *testing.T) {
	f := &recordingFile{}
	s := &SegmentedWAL{f: f}

	WithSegmentSyncInterval(time.Hour)(s)
	s.startSyncLoop()

	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}

	if _, err := s.Append(r); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	want := []string{"write", "sync", "close"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v, want %v", f.calls, want)
	}
}

func TestAppendReturnsWhereTheRecordLives(t *testing.T) {
	// 21-byte records ("k0"/"v0"), rotating at 100 bytes: 5 per segment
	s, err := OpenDir(t.TempDir(), WithMaxSegmentSize(100))

	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	r := record.Record{Type: record.TypePut, Key: []byte("k0"), Value: []byte("v0")}
	size := record.EncodedSize(len(r.Key), len(r.Value)) // 21

	var got []Location

	for i := 0; i < 6; i++ {
		loc, err := s.Append(r)
		if err != nil {
			t.Fatalf("Append() error: %v", err)
		}
		got = append(got, loc)
	}

	want := []Location{
		{FileID: 1, Offset: 0, Size: size},
		{FileID: 1, Offset: 21, Size: size},
		{FileID: 1, Offset: 42, Size: size},
		{FileID: 1, Offset: 63, Size: size},
		{FileID: 1, Offset: 84, Size: size},
		{FileID: 2, Offset: 0, Size: size}, // the 5th record filled segment 1
	}

	if !slices.Equal(got, want) {
		t.Errorf("locations = %v, want %v", got, want)
	}
}

func TestReadReturnsTheRecordAtLocation(t *testing.T) {
	// 21-byte records, rotating at 100 bytes; 5 in segment 1, the rest in segment 2
	s, err := OpenDir(t.TempDir(), WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	var recs []record.Record
	var locs []Location

	for i := 0; i < 7; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}

		loc, err := s.Append(r)
		if err != nil {
			t.Fatalf("Append() error: %v", err)
		}
		recs = append(recs, r)
		locs = append(locs, loc)
	}

	for i := len(locs) - 1; i >= 0; i-- {
		got, err := s.Read(locs[i])
		if err != nil {
			t.Fatalf("Read(%v) error: %v", locs[i], err)
		}

		if !reflect.DeepEqual(got, recs[i]) {
			t.Errorf("Read(%v) = %v, want %v", locs[i], got, recs[i])
		}
	}
}

func TestAppendWorksAfterRead(t *testing.T) {
	s, err := OpenDir(t.TempDir())
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	r := record.Record{Type: record.TypePut, Key: []byte("a"), Value: []byte("1")}
	loc, err := s.Append(r)
	if err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	if _, err := s.Read(loc); err != nil {
		t.Fatalf("Read() error: %v", err)
	}

	if _, err := s.Append(r); err != nil {
		t.Errorf("Append() after Read error: %v", err)
	}
}

func TestReplayWithLocationMatchesAppend(t *testing.T) {
	// 21-byte records, rotating at 100 bytes: 5 in segment 1, the rest in segment 2
	s, err := OpenDir(t.TempDir(), WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var want []Location
	for i := 0; i < 7; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		loc, err := s.Append(r)
		if err != nil {
			t.Fatalf("Append() error: %v", err)
		}
		want = append(want, loc)
	}

	var got []Location
	_, err = s.ReplayWithLocation(func(loc Location, _ record.Record) error {
		got = append(got, loc)
		return nil
	})
	if err != nil {
		t.Fatalf("ReplayWithLocation() error: %v", err)
	}

	if !slices.Equal(got, want) {
		t.Errorf("replayed locations = %v, want %v", got, want)
	}
}

func TestClosedSegmentsExcludesTheActiveOne(t *testing.T) {
	// 21-byte records, rotating at 100 bytes: 5 per segment
	s, err := OpenDir(t.TempDir(), WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	// Fresh log has only the active segment, so nothing is closed
	got, err := s.ClosedSegments()
	if err != nil {
		t.Fatalf("ClosedSegments() error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("fresh log: ClosedSegments() = %v, want none", got)
	}

	// 12 records fill segments 1 and 2, and put 2 records in segment 3
	for i := 0; i < 12; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	got, err = s.ClosedSegments()
	if err != nil {
		t.Fatalf("ClosedSegments() error: %v", err)
	}

	if want := []int{1, 2}; !slices.Equal(got, want) {
		t.Errorf("ClosedSegments() = %v, want %v", got, want)
	}
}

func TestMergeWriterReplacesTheTargetSegment(t *testing.T) {
	dir := t.TempDir()
	// 21-byte records, rotating at 100 bytes: segments 1 and 2 are full, 3 is active
	s, err := OpenDir(dir, WithMaxSegmentSize(100))

	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	for i := 0; i < 12; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	m, err := s.BeginMerge(2)
	if err != nil {
		t.Fatalf("BeginMerge() error: %v", err)
	}

	var recs []record.Record
	var locs []Location
	for i := 0; i < 3; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("m%d", i)),
			Value: []byte(fmt.Sprintf("w%d", i)),
		}
		loc, err := m.Append(r)
		if err != nil {
			t.Fatalf("merge Append() error: %v", err)
		}
		recs = append(recs, r)
		locs = append(locs, loc)
	}

	// Before commit: the work is in a temp file and seg 2 is untouched
	if _, err := os.Stat(segmentPath(dir, 2) + ".tmp"); err != nil {
		t.Errorf("temp file missing before Commit: %v", err)
	}

	if info, err := os.Stat(segmentPath(dir, 2)); err != nil || info.Size() != 105 {
		t.Errorf("segment 2 changed before Commit: %v, %v", info, err)
	}

	if err := m.Commit(); err != nil {
		t.Fatalf("Commit() error: %v", err)
	}

	// After commit, no temp file, and segment 2 holds exactly the 3 merged records
	if _, err := os.Stat(segmentPath(dir, 2) + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp file still there after Commit: %v", err)
	}

	if info, err := os.Stat(segmentPath(dir, 2)); err != nil || info.Size() != 63 {
		t.Errorf("segment 2 after Commit: %v, %v; want 63 bytes", info, err)
	}

	for i, loc := range locs {
		want := Location{FileID: 2, Offset: int64(i * 21), Size: 21}
		if loc != want {
			t.Errorf("location %d = %v, want %v", i, loc, want)
		}
		got, err := s.Read(loc)
		if err != nil {
			t.Errorf("Read(%v) = %v, %v; want %v", loc, got, err, recs[i])
		}
	}
}

func TestRemoveSegmentsDeletesClosedOnes(t *testing.T) {
	dir := t.TempDir()
	// 21-byte records, rotating at 100 bytes, seg 1 & 2 are closed, 3 is active
	s, err := OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	for i := 0; i < 12; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	// A closed segment is deleted
	if err := s.RemoveSegments([]int{1}); err != nil {
		t.Fatalf("RemoveSegments([1]) error: %v", err)
	}
	ids, err := listSegments(dir)
	if err != nil {
		t.Fatalf("listSegments() error: %v", err)
	}

	if want := []int{2, 3}; !slices.Equal(ids, want) {
		t.Errorf("segments = %v, want %v", ids, want)
	}

	// Removing it again is fine, so an interrupted merge can be retried
	if err := s.RemoveSegments([]int{1}); err != nil {
		t.Errorf("RemoveSegments([1]) a second time error: %v", err)
	}

	// Active segment is refused and stays on disk
	if err := s.RemoveSegments([]int{3}); err == nil {
		t.Error("RemoveSegments([3]) removed the active segment, want an error")
	}

	if _, err := os.Stat(segmentPath(dir, 3)); err != nil {
		t.Errorf("active segment is gone: %v", err)
	}
}

func TestMergeWriterAbortRemovesTheTempFile(t *testing.T) {
	dir := t.TempDir()

	// 21-byte records, rotating at 100 bytes: seg 1 & 2 are full, 3 is active
	s, err := OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Errorf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })

	for i := 0; i < 12; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}

	m, err := s.BeginMerge(2)
	if err != nil {
		t.Fatalf("BeginMerge() error: %v", err)
	}

	if _, err := m.Append(record.Record{Type: record.TypePut, Key: []byte("m0"), Value: []byte("w0")}); err != nil {
		t.Fatalf("merge Append() error: %v", err)
	}

	if err := m.Abort(); err != nil {
		t.Fatalf("Abort() error: %v", err)
	}

	// Scratch file is gone, segment 2 is exactly as it was
	if _, err := os.Stat(segmentPath(dir, 2) + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp file still there after Abort: %v", err)
	}

	if info, err := os.Stat(segmentPath(dir, 2)); err != nil {
		t.Errorf("segment 2 changed by an aborted merge: %v, %v", info, err)
	}

	// New merge can start afterwards
	m2, err := s.BeginMerge(2)
	if err != nil {
		t.Fatalf("BeginMerge() after Abort error: %v", err)
	}

	if err := m2.Abort(); err != nil {
		t.Errorf("second Abort() error: %v", err)
	}

}

func TestBeginMergeRefusesSegmentsThatAreNotClosed(t *testing.T) {
	dir := t.TempDir()
	// 21-byte records, rotating at 100 bytes: segments 1 and 2 are full, 3 is active
	s, err := OpenDir(dir, WithMaxSegmentSize(100))
	if err != nil {
		t.Fatalf("OpenDir() error: %v", err)
	}

	t.Cleanup(func() { _ = s.Close() })
	for i := 0; i < 12; i++ {
		r := record.Record{
			Type:  record.TypePut,
			Key:   []byte(fmt.Sprintf("k%d", i)),
			Value: []byte(fmt.Sprintf("v%d", i)),
		}
		if _, err := s.Append(r); err != nil {
			t.Fatalf("Append() error: %v", err)
		}
	}
	// 0 is not a real ID, 3 is the active segment, 4 doesn't exist yet
	for _, id := range []int{0, 3, 4} {
		if m, err := s.BeginMerge(id); err == nil {
			_ = m.Abort()
			t.Errorf("BeginMerge(%d) succeeded, want an error", id)
		}
	}

	// Refused merge must not leave a scratch file behind
	tmps, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}

	if len(tmps) != 0 {
		t.Errorf("refused merges left temp files: %v", err)
	}
}

func TestAppendNoSyncDefersTheSyncToSync(t *testing.T) {
	f := &fakeFile{}
	s := &SegmentedWAL{f: f}

	r := record.Record{Type: record.TypePut, Key: []byte("a")}
	for range 3 {
		if _, err := s.AppendNoSync(r); err != nil {
			t.Fatalf("AppendNoSync() error: %v", err)
		}
	}

	want := []string{"write", "write", "write"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls after 3 appends = %v, want %v", f.calls, want)
	}

	if err := s.Sync(); err != nil {
		t.Fatalf("Sync() error: %v", err)
	}

	want = append(want, "sync")
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls after Sync = %v, want %v", f.calls, want)
	}
}

func TestFlushSyncsOnlyUnderSyncAlways(t *testing.T) {
	tests := []struct {
		name string
		opt  SegmentOption
		want []string
	}{
		{"always (default)", nil, []string{"sync"}},
		{"never", WithSegmentSyncPolicy(SyncNever), nil},
		{"interval", WithSegmentSyncInterval(time.Hour), nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFile{}
			s := &SegmentedWAL{f: f}
			if tt.opt != nil {
				tt.opt(s)
			}

			if err := s.Flush(); err != nil {
				t.Fatalf("Flush() error: %v", err)
			}

			if !slices.Equal(f.calls, tt.want) {
				t.Errorf("calls = %v, want %v", f.calls, tt.want)
			}
		})
	}
}
