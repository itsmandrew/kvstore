# kvstore

A key-value store written from scratch in Go, to learn how databases keep data safe. It only uses the standard library and gotestsum for testing suite.

## Quick start
```
go build -o kv ./cmd/kv

./kv put <key-name> <value-name>
./kv get <key-name>
./kv del <key-name>
./kv stats
./kv compact
```

Options go before the command:

| Flag | Default | Meaning |
|---|---|---|
| `-dir` | `data` | folder that holds the store |
| `-segment-size` | 4194304 | start a new log file after this many bytes |


`stats` prints `keys`, `segments`, `bytes` (the whole log) and `live bytes` (the latest
record of each key). The gap between the last two is garbage that `compact` removes.
`compact` merges closed segments, so it only has work once the log has rotated.

Exit codes: `0` worked, `1` the store failed (for example, key not found), `2` bad command line.


## Architecture

```
cmd/kv            command line: parses flags, calls the store, sets the exit code
   |
internal/store    SegmentStore: key -> location index, batches, group commit worker
   |
internal/wal      SegmentedWAL: numbered log files, rotation, fsync, merge, open-file cache
   |
internal/record   one record on disk: length-prefixed, CRC32 checksummed
```

The values live on disk and only the keys live in memory. The index maps each key to `{file, offset, size}` of its latest record. This is the Bitcask design. `DurableStore` is the earlier version that keeps everything in memory, and it is still in the repo.

**Write path** (`Put`, `Delete`, `Apply`):

```
caller -> request on a queue -> one worker takes everything waiting
       -> append each record (no fsync) -> ONE fsync for the group
       -> update the index -> reply to every caller
```

**Read path** (`Get`):

```
caller -> index lookup -> read that record from an open segment file
       -> check the checksum -> return the value
```

**Open:**

```
replay every segment, oldest first -> rebuild the index
-> hold batch records until their commit -> drop a batch with no commit
-> cut off a torn tail
```

## Guarantees

- **Durable.** With the default sync policy, a write returns only after its data is fsynced. Other policies (`SyncNever`, an interval) trade that for speed.
- **Crash safe.** A write cut off by a crash (a torn tail) is cut off on open. A record whose checksum does not match makes the store refuse to open, and the file is left alone.
- **Batches are all or nothing.** `Apply` writes a begin record, the ops, then a commit record. On open, a batch without a commit is dropped, even if it spans several segments.
- **Group commit.** Many writers share one fsync, and each call still waits for its data to be on disk.
- **A failed fsync fails the whole group.** None of those writes become visible, and the store refuses all later writes until it is reopened.
- **One process at a time.** A `LOCK` file in the data folder is locked while a store is open. A second process gets `folder is in use by another store` (exit code 1) right away, instead of waiting or corrupting the log. Retry if you need to.
- **No deleted key comes back.** `Merge` keeps a tombstone for every deleted key, so a crash that leaves old segments behind cannot undelete it.

## Benchmarks

`make bench` runs them all, and `make bench-sync` prints the durable-write table. Apple M4 Pro, 100-byte values, 100,000 keys, one goroutine, fsync off (`SyncNever`) so the disk's speed does not hide the store's own cost.

| Benchmark | Time per op | Throughput | Allocs |
|---|---|---|---|
| Sequential write | 2.9 µs | 38 MB/s | 7 (530 B) |
| Random write | 3.0 µs | 38 MB/s | 7 (438 B) |
| Random read | 0.77 µs | 130 MB/s | 3 (200 B) |
| Mixed 80% read / 20% write | 1.5 µs | 65 MB/s | 3 (241 B) |

With fsync on (the default), a write must reach the disk before it returns:

| Writers | Time per put |
|---|---|
| 1 | 4.0 ms |
| 64 | 0.16 ms |

64 writers share fsyncs, so each put costs about 25x less than one writer paying a full fsync alone.

A CPU profile of random read showed 69% of the time in `os.Open`, because every `Get` reopened its segment file. Keeping the files open made reads about 12x faster (10 µs to 0.8 µs).

## Known limitations

- Readers wait while the worker fsyncs a group, because it holds the store lock.
- `Merge` blocks reads and writes while it runs, and it never touches the newest segment, so garbage there stays until the log rotates.
- `Merge` keeps one tombstone per deleted key forever.
- Junk or zeros left at the end of the log by a crash are treated as corruption, so the store will not open.
- A `.log.tmp` file left by a crash during a merge is ignored, and the next merge overwrites it.
