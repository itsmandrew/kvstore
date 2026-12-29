package memtable_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/memtable"
	"github.com/itsmandrew/kvstore/internal/record"
)

func TestPutThenGet(t *testing.T) {
	m := memtable.New()
	m.Put([]byte("a"), []byte("1"))

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatalf("Get(a) found = false, want true")
	}

	if e.Type != record.TypePut {
		t.Fatalf("Get(a) type = %v, want %v", e.Type, record.TypePut)
	}

	if string(e.Value) != "1" {
		t.Fatalf("Get(a) value = %q, want %q", e.Value, "1")
	}

	if _, ok := m.Get([]byte("b")); ok {
		t.Fatalf("Get(b) found = true, want false")
	}
}

func TestDeleteIsATombstone(t *testing.T) {
	m := memtable.New()
	m.Put([]byte("a"), []byte("1"))
	m.Delete([]byte("a"))

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatalf("Get(a) found = false, want true (a tombstone is still an entry)")
	}

	if e.Type != record.TypeDelete {
		t.Fatalf("Get(a) type = %v, want %v", e.Type, record.TypeDelete)
	}

	if len(e.Value) != 0 {
		t.Fatalf("Get(a) value = %q, want empty", e.Value)
	}
}

func TestDeleteOfUnknownKeyIsStillATombstone(t *testing.T) {
	m := memtable.New()
	m.Delete([]byte("z"))

	e, ok := m.Get([]byte("z"))
	if !ok || e.Type != record.TypeDelete {
		t.Fatalf("Get(z) = (%v, %v), want a tombstone", e, ok)
	}
}

func TestIteratorIsSorted(t *testing.T) {
	m := memtable.New()

	// Written out of order on purpose.
	m.Put([]byte("c"), []byte("3"))
	m.Put([]byte("a"), []byte("1"))
	m.Put([]byte("d"), []byte("4"))
	m.Put([]byte("b"), []byte("2"))
	m.Delete([]byte("d")) // tombstone replaces the put

	want := []struct {
		key, value string
		typ        record.Type
	}{
		{"a", "1", record.TypePut},
		{"b", "2", record.TypePut},
		{"c", "3", record.TypePut},
		{"d", "", record.TypeDelete},
	}

	i := 0
	for it := m.Iterator(); it.Valid(); it.Next() {
		if i >= len(want) {
			t.Fatalf("iterator yielded extra key %q", it.Key())
		}
		w := want[i]
		if string(it.Key()) != w.key || string(it.Value()) != w.value || it.Type() != w.typ {
			t.Fatalf("entry %d = (%q, %q, %v), want (%q, %q, %v)",
				i, it.Key(), it.Value(), it.Type(), w.key, w.value, w.typ)
		}
		i++
	}

	if i != len(want) {
		t.Fatalf("iterator yielded %d entries, want %d", i, len(want))
	}
}

func TestIteratorOnEmptyMemtable(t *testing.T) {
	if memtable.New().Iterator().Valid() {
		t.Fatalf("Valid() = true on an empty memtable, want false")
	}
}

func TestSeek(t *testing.T) {
	m := memtable.New()
	m.Put([]byte("b"), []byte("2"))
	m.Put([]byte("d"), []byte("4"))
	m.Put([]byte("f"), []byte("6"))

	tests := []struct {
		name string
		seek string
		want []string // keys the iterator yields from the seek position on
	}{
		{"exact match", "d", []string{"d", "f"}},
		{"between keys", "c", []string{"d", "f"}},
		{"before all keys", "a", []string{"b", "d", "f"}},
		{"after all keys", "g", nil},
		{"last key", "f", []string{"f"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for it := m.Seek([]byte(tt.seek)); it.Valid(); it.Next() {
				got = append(got, string(it.Key()))
			}

			if !slices.Equal(got, tt.want) {
				t.Fatalf("Seek(%q) yielded %v, want %v", tt.seek, got, tt.want)
			}
		})
	}
}

func TestSeekOnEmptyMemtable(t *testing.T) {
	if memtable.New().Seek([]byte("a")).Valid() {
		t.Fatalf("Valid() = true on an empty memtable, want false")
	}
}

func TestSize(t *testing.T) {
	m := memtable.New()

	check := func(step string, want int) {
		t.Helper()
		if got := m.Size(); got != want {
			t.Fatalf("after %s: Size() = %d, want %d", step, got, want)
		}
	}

	check("new memtable", 0)

	m.Put([]byte("a"), []byte("111")) // 1 + 3
	check("put a=111", 4)

	m.Put([]byte("bb"), []byte("2")) // + 2 + 1
	check("put bb=2", 7)

	m.Put([]byte("a"), []byte("1")) // value 3 -> 1, key not counted again
	check("overwrite a with a shorter value", 5)

	m.Delete([]byte("bb")) // value 1 -> 0, key stays
	check("delete bb", 4)

	m.Delete([]byte("ccc")) // tombstone for a key never seen: + 3 + 0
	check("delete unknown ccc", 7)

	m.Put([]byte("bb"), []byte("xx")) // tombstone replaced by a put: value 0 -> 2
	check("put over a tombstone", 9)
}

func TestMatchesModel(t *testing.T) {
	const (
		seed1, seed2 = 1, 2
		steps        = 10_000
		keySpace     = 50
	)

	// A broken skip list can loop forever. Fail loudly instead of hanging.
	watchdog := time.AfterFunc(10*time.Second, func() {
		panic("TestMatchesModel hung: the skip list probably has a cycle")
	})
	defer watchdog.Stop()

	rng := rand.New(rand.NewPCG(seed1, seed2))
	m := memtable.New()
	model := map[string]memtable.Entry{}

	for step := 0; step < steps; step++ {
		key := fmt.Sprintf("k%02d", rng.IntN(keySpace))

		switch rng.IntN(3) {
		case 0: // Put
			value := fmt.Sprintf("v%d", step) // Unique per step, so stale value visibile
			m.Put([]byte(key), []byte(value))
			model[key] = memtable.Entry{Value: []byte(value), Type: record.TypePut}
		case 1: // Delete
			m.Delete([]byte(key))
			model[key] = memtable.Entry{Type: record.TypeDelete}
		case 2: // Get
			got, gotOK := m.Get([]byte(key))
			want, wantOK := model[key]

			if gotOK != wantOK || got.Type != want.Type || string(got.Value) != string(want.Value) {
				t.Fatalf("step %d (seed %d,%d): Get (%s) = (%v, %v), want (%v, %v)", step, seed1, seed2, key, got, gotOK, want, wantOK)
			}
		}
	}

	// Whole table check: same keys, same order, same entries, same size
	keys := make([]string, 0, len(model))
	wantSize := 0
	for k, e := range model {
		keys = append(keys, k)
		wantSize += len(k) + len(e.Value)
	}
	sort.Strings(keys)

	i := 0
	for it := m.Iterator(); it.Valid(); it.Next() {
		if i >= len(keys) {
			t.Fatalf("iterator yielded extra key %q", it.Key())
		}
		want := model[keys[i]]
		if string(it.Key()) != keys[i] || it.Type() != want.Type || string(it.Value()) != string(want.Value) {
			t.Fatalf("entry %d = (%q, %q, %v), want (%q, %q, %v)",
				i, it.Key(), it.Value(), it.Type(), keys[i], want.Value, want.Type)
		}
		i++
	}
	if i != len(keys) {
		t.Fatalf("iterator yielded %d entries, want %d", i, len(keys))
	}

	if m.Size() != wantSize {
		t.Fatalf("Size() = %d, want %d", m.Size(), wantSize)
	}
}

func TestConcurrentAccess(t *testing.T) {
	const (
		writers  = 8
		readers  = 4
		steps    = 5_000
		keySpace = 20 // keys per writer
	)

	watchdog := time.AfterFunc(30*time.Second, func() {
		panic("TestConcurrentAccess hung: probably a deadlock")
	})

	defer watchdog.Stop()

	m := memtable.New()
	models := make([]map[string]memtable.Entry, writers) // one model per writer

	// Each writer owns its own keys, so its final state is known exactly.
	var writerWG sync.WaitGroup
	for w := 0; w < writers; w++ {
		models[w] = map[string]memtable.Entry{}
		writerWG.Add(1)

		go func() {
			defer writerWG.Done()

			rng := rand.New(rand.NewPCG(uint64(w), 1))
			model := models[w]

			for step := 0; step < steps; step++ {
				key := fmt.Sprintf("w%d-k%02d", w, rng.IntN(keySpace))

				if rng.IntN(3) == 0 {
					m.Delete([]byte(key))
					model[key] = memtable.Entry{Type: record.TypeDelete}
				} else {
					value := fmt.Sprintf("v%d", step)
					m.Put([]byte(key), []byte(value))
					model[key] = memtable.Entry{Value: []byte(value), Type: record.TypePut}
				}
			}
		}()
	}
	// Reads hit any writer's keys while the writers are running
	stop := make(chan struct{})
	var readerWG sync.WaitGroup
	for r := 0; r < readers; r++ {
		readerWG.Add(1)

		go func() {
			defer readerWG.Done()
			rng := rand.New(rand.NewPCG(uint64(100+r), 1))

			for {
				select {
				case <-stop:
					return
				default:
				}
				key := fmt.Sprintf("w%d-k%02d", rng.IntN(writers), rng.IntN(keySpace))
				m.Get([]byte(key))
				m.Size()
			}
		}()
	}
	writerWG.Wait()
	close(stop)
	readerWG.Wait()

	// No one is writing now, so it is safe to iterate and compare
	merged := map[string]memtable.Entry{}
	for _, model := range models {
		maps.Copy(merged, model)
	}

	checkContents(t, m, merged)

}

// checkContents fails if m's iteration order, entries or Size differ from model.
func checkContents(t *testing.T, m *memtable.Memtable, model map[string]memtable.Entry) {
	t.Helper()

	keys := make([]string, 0, len(model))
	wantSize := 0
	for k, e := range model {
		keys = append(keys, k)
		wantSize += len(k) + len(e.Value)
	}
	sort.Strings(keys)

	i := 0
	for it := m.Iterator(); it.Valid(); it.Next() {
		if i >= len(keys) {
			t.Fatalf("iterator yielded extra key %q", it.Key())
		}

		want := model[keys[i]]
		if string(it.Key()) != keys[i] || it.Type() != want.Type || string(it.Value()) != string(want.Value) {
			t.Fatalf("entry %d = (%q, %q, %v), want (%q, %q, %v)",
				i, it.Key(), it.Value(), it.Type(), keys[i], want.Value, want.Type)
		}
		i++
	}

	if i != len(keys) {
		t.Fatalf("iterator yielded %d entries, want %d", i, len(keys))
	}

	if m.Size() != wantSize {
		t.Fatalf("Size() = %d, want %d", m.Size(), wantSize)
	}
}
