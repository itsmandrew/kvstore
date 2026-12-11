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
internal/wal/      append-only log, replay, sync policies
internal/store/    in-memory and durable stores, compaction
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
make lint
make bench
make hooks   # run lint before every commit (pre-commit hook)

# fuzz the record decoder
go test -run='^$' -fuzz=FuzzDecode -fuzztime=30s ./internal/record
```

## Known limitations

- All keys and values are held in memory.
- Nothing stops two processes opening the same log (no file lock).
- The directory is not synced after the log file is created.
- Junk or zeros left at the end of the log by a crash are treated as corruption, so the store will not open.
