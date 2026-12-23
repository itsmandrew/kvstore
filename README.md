# kvstore

A key-value store written from scratch in Go, built to learn how databases keep data safe.

## Overview

A key-value store saves a value under a key, so you can get it back, change it or delete it later. This one keeps its data safe across restarts and crashes by writing every change to a log on disk before applying it.

The project is built in two parts, following the same ideas as real systems such as Bitcask, LevelDB and RocksDB:

1. **A write-ahead log store:** record encoding with checksums, durability with `fsync`, crash recovery, compaction and concurrency.
2. **An LSM-tree:** an in-memory sorted table, sorted files on disk, bloom filters and background compaction.

The goal is not a fast or feature-complete database. The goal is to understand why each piece exists and what breaks without it. It uses only the Go standard library.

## How it works

```
Put / Delete  ->  append to the log on disk  ->  update the in-memory map
Get           ->  read from the in-memory map
Open          ->  replay the log to rebuild the map
```

The change is logged **before** it is applied, so it can be replayed after a restart.

## Usage

The store is currently a library inside this module (under `internal/`). The `kv` command-line tool is not built yet.

```go
s, err := store.OpenDurableStore("wal.log")
if err != nil {
	log.Fatal(err)
}
defer s.Close()

if err := s.Put([]byte("name"), []byte("andrew")); err != nil {
	log.Fatal(err)
}

value, err := s.Get([]byte("name")) // store.ErrNotFound if the key is missing
if err != nil {
	log.Fatal(err)
}
fmt.Println(string(value))

if err := s.Delete([]byte("name")); err != nil {
	log.Fatal(err)
}
```

## Durability

Choose when writes are forced to disk:

| Policy | Option | Can lose on power failure | Time per append* |
|---|---|---|---|
| Always (default) | none | no confirmed writes | ~3.5 ms |
| Interval | `wal.WithSyncInterval(d)` | roughly the last `d` of writes | ~2.4 µs (10 ms interval) |
| Never | `wal.WithSyncPolicy(wal.SyncNever)` | whatever the OS had not flushed | ~1.4 µs |

\* `BenchmarkAppend` on an Apple M4 Pro. On macOS, Go's `File.Sync` uses `F_FULLFSYNC`, which also flushes the drive's cache.

## Compaction

Overwrites and deletes leave old records in the log. Compaction rewrites the log with one record per live key.

```go
// Compact once, now
if err := s.Compact(); err != nil {
	log.Fatal(err)
}

// Or compact automatically once the log is at least 4 MiB and over half of it is garbage
s.SetAutoCompaction(4<<20, 0.5)
```

Automatic compaction is off by default.

It writes the new log to `wal.log.tmp`, syncs it, then renames it over the real log, so a crash leaves either the old log or the new one, never a mix. The folder is synced after the rename. A leftover `.tmp` file from a crash is deleted when the store opens.

If the new log cannot be opened after the swap, the store refuses further writes rather than lose them.

## Segmented store

`SegmentStore` keeps values on disk, so memory only holds the keys. The log is split into numbered files (`000001.log`, `000002.log`, ...) and only the newest one is written to.

```go
s, err := store.OpenSegmentStore("data", wal.WithMaxSegmentSize(4<<20))
if err != nil {
	log.Fatal(err)
}
defer s.Close()
```

```
Put   ->  append to the newest segment  ->  index[key] = {file, offset, size}
Get   ->  look up the location in the index, read that record from disk
Open  ->  replay every segment, oldest first, to rebuild the index
```

- **Rotation:** once the newest segment passes `WithMaxSegmentSize`, it is synced, closed, and a new segment starts. The folder is synced so the new file name survives a crash. Without that option the log never rotates.
- **Sync policies and errors:** `wal.WithSegmentSyncPolicy` and `wal.WithSegmentSyncInterval` work like the options in the durability table. After a failed write, sync or rotation, the store refuses all later writes, and `Close` reports a failed background sync.
- **Recovery:** a torn tail in the newest segment is cut off. A cut-off record in an older segment is an error, because rotation syncs a segment before closing it.
- **Merging:** `s.Merge()` rewrites the closed segments into one file that keeps only live records, then deletes the older ones. The newest (active) segment is never touched. The clean file is written to a `.log.tmp` file, synced, and renamed over the newest closed segment, so a crash leaves either the old log or the new one. It also keeps a tombstone for every deleted key, so a crash that leaves old segments next to the clean file cannot bring a deleted key back. It holds the store lock while it runs, and nothing calls it automatically yet.
- **Batches:** `b := store.NewBatch()`, then `b.Put` and `b.Delete`, then `s.Apply(b)`. Building a batch does not touch the store. `Apply` writes a begin record, the ops, then a commit record, as one unit, and updates the index only after the commit. On open, a batch with no commit record is dropped and cut off the log, even when it spans several segments. An op over the 16 MiB record limit is rejected before anything is written.
- **Group commit:** with the default sync policy, `Put`, `Delete` and `Apply` do not fsync on their own. Each one sends a request to a single worker goroutine. The worker takes every request that is waiting, writes them all, fsyncs once, updates the index, then replies. A call returns only after its data is on disk, so durability is the same as before. On an Apple M4 Pro, 300 puts from 64 writers cost about 0.13 ms each, against about 3.7 ms with one writer or before group commit. `Close` finishes the requests already queued, and later writes return `store.ErrClosed`. If an fsync fails, every request in that group gets the error, none of them reach the index, and the store refuses all later writes until it is reopened.

## Crash recovery

When the store opens, it replays the log:

- **Torn tail** (the file ends partway through a record): the partial record is cut off and the store opens.
- **Corruption** (a checksum does not match): the store refuses to open and leaves the file untouched.

After a failed write or `fsync`, the store refuses all later writes. Reopen it to continue.

## On-disk record format

Integers are little-endian. Checksums are CRC32 (Castagnoli).

| Bytes | Field | Notes |
|---|---|---|
| 0-3 | `crc` | covers lengths, type, key and value |
| 4-7 | `keyLen` | |
| 8-11 | `valLen` | |
| 12 | `type` | 1 = put, 2 = delete |
| 13-16 | `headerCRC` | covers `keyLen`, `valLen` and `type` |
| 17+ | key, then value | at most 16 MiB combined |

The header has its own checksum so that a damaged length is caught before it is trusted.

## Layout

```
cmd/kv/            command-line tool (placeholder)
internal/record/   record encoding and checksums
internal/wal/      append-only log, segmented log, replay, sync policies
internal/store/    in-memory, durable and segment stores, compaction
internal/memtable/ planned (part 2)
internal/sstable/  planned (part 2)
internal/lsm/      planned (part 2)
internal/testutil/ planned test helpers
NOTES.md           learning notes, step by step
```

## Development

Needs Go (version in `go.mod`) and `golangci-lint`.

```sh
make test    # all tests, with the race detector
make testsum # same tests, shown with gotestsum
make lint
make bench
make hooks   # run lint before every commit (pre-commit hook)

# fuzz the record decoder
go test -run='^$' -fuzz=FuzzDecode -fuzztime=30s ./internal/record
```

## Known limitations

- `DurableStore` holds all keys and values in memory. `SegmentStore` holds only the keys and their locations.
- `SegmentStore.Merge` keeps one tombstone per deleted key forever, and blocks reads and writes while it runs.
- A `.log.tmp` file left by a crash during a merge is ignored, and the next merge overwrites it.
- Nothing stops two processes opening the same log (no file lock).
- `DurableStore` does not sync the directory after it creates the log file.
- Junk or zeros left at the end of the log by a crash are treated as corruption, so the store will not open.
- `SegmentStore` readers wait while the worker fsyncs a group, because the worker holds the store lock through the fsync.
- `Merge`, `Close` and writes all share one lock, so a long `Merge` blocks writers too.
