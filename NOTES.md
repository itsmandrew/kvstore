# Lab notes

What I built in each step, why it exists, and what went wrong. Part 1 is a key-value store
with a write-ahead log. Part 2 (the LSM tree) is next.

## Step 1: Setup

- Go modules, `internal/` packages, `make test` (with `-race`), `make lint`, a pre-commit lint hook and CI.
- **Why `-race` from day one:** retrofitting race fixes later is painful. It caught real bugs in step 8.

## Step 2: In-memory store and API

- `Store` interface (`Get`, `Put`, `Delete`, `Close`) and `MemStore` (a map plus an `RWMutex`).
- Bytes are copied on `Put` and `Get`, so callers cannot change what is stored.
- One shared test suite, `RunStoreSuite`, runs against every store. `MemStore` is the oracle in random tests.

## Step 3: Record encoding

- Record: `crc | keyLen | valLen | type | headerCRC | key | value`, little-endian, CRC32.
- The checksum tells a good record from a half-written or damaged one. Without it, replay would load garbage.
- A max record size (16 MiB) stops a corrupt length from allocating gigabytes. A fuzz test checks that decode never panics.

## Step 4: Write-ahead log

- **Rule:** log first, apply second. If the log write fails, leave memory alone.
- Append writes the record at the end. Replay reads until a clean EOF and rebuilds the state.
- Tested by reopening, and by a randomized test (10,000 ops over 100 keys, reopening every 1,000) against `MemStore`.

## Step 5: Durability

- `write()` returning does not mean the data is on disk. `fsync` does. Three policies: always, interval, never.
- `BenchmarkAppend`: about 3.5 ms always, 2.4 µs interval, 1.4 µs never. On macOS, Go's `File.Sync` uses `F_FULLFSYNC`, which flushes the drive's cache too. That is why "always" is so slow.

## Step 6: Crash recovery

- **Torn tail** (file ends mid-record): cut it off and carry on. **Corrupt** (checksum mismatch): refuse to open, because skipping could bring back deleted keys.
- **Surprise:** a damaged length in the middle of the log looked exactly like a torn tail, so open deleted the good records after it. The header checksum fixed that.
- A SIGKILL test (200 runs) tests a process crash, not a power cut. The OS keeps written data when a process dies, so it would pass even with no fsync.

## Step 7: Compaction

- Rewrite the log with one record per live key: write `wal.log.tmp`, sync it, rename over the log, sync the folder. Rename is atomic, so a crash leaves the old log or the new one.
- Syncing the folder matters: a rename is not durable until the directory is fsynced.
- **Measured:** compaction blocks readers for its whole run, about 160 to 190 ms for 100,000 keys.

## Step 8: Segments, batches and group commit

- **Segments:** the log is split into numbered files and only the newest is written. Only keys live in memory, with `key -> {file, offset, size}`. A torn tail is cut off only in the newest segment.
- **Merge:** rewrites closed segments into one file. It must keep a tombstone per deleted key, or a crash that leaves old files behind could undelete a key.
- **Batches:** `Begin`, the ops, `Commit`. A commit marker alone is not enough, because replay needs to know where a batch starts. On open, a batch with no commit is dropped.
- **Group commit:** one worker takes every waiting request, writes them all, fsyncs once, then replies. 64 writers went from 3.7 ms to 0.13 ms per put. One writer is unchanged.
- **Bugs the tests found:**
  - Cutting back a torn batch that spanned a rotation truncated the wrong file and corrupted the log.
  - A failed batch followed by a normal `Put` lost that `Put` on reopen. Fix: check op sizes before writing anything.
  - Receiving from a closed channel returns nil forever, so the worker crashed on nil requests at `Close`.
  - A bare `break` inside a `select` only leaves the `select`, so the worker spun forever.

## Step 9: CLI, benchmarks and profiling

- `kv put | get | del | stats | compact`, with `-dir` and `-segment-size`. Exit codes: 0 worked, 1 store failure, 2 bad usage.
- Single-writer benchmarks, fsync off: sequential write 2.9 µs, random write 3.0 µs, random read 0.77 µs, mixed 80/20 1.5 µs.
- **Profiling:** random read was 10 µs, three times slower than a write. pprof put 69% of the time in `os.Open`, because every `Get` reopened its segment. Keeping the files open made reads about 12x faster.
- **The catch:** a cached handle goes stale when `Merge` replaces a file. A `Get` then returns the wrong value with no error. The stress test caught it (`record: corrupt`), so handles are dropped when a segment is replaced or deleted.
- My first benchmark had `wg.Wait()` inside the loop that starts the writers, so "64 writers" ran one at a time.

## Step 11: Memtable (skip list)

- A skip list in `internal/memtable`: max height 12, p = 0.5. Level 0 is the full sorted list, upper levels are express lanes. Search is O(log n) with no rebalancing.
- A delete is a tombstone entry, never a removal. `Get` returns `(Entry, found)`, so "deleted" (stop searching) stays distinct from "never seen" (keep looking in older files).
- `Size()` counts key and value bytes, so the store can decide when to flush. An overwrite changes it by the difference in value length.
- **Differential test:** 10,000 random ops on 50 keys against a plain map, then a full ordered comparison. I broke the code three ways to check it. A wrong comparison in `Get` and a wrong `Size` update were both caught. Swapping the two link lines made a node point at itself, and the test hung instead of failing, so it now has a 10 second watchdog.
- **Locking:** one `RWMutex`. Many readers, one writer. A concurrent test failed under `-race` before the lock and passes after.
- **Iterators are not locked.** Walking one while writes happen is not allowed, so a full memtable must be frozen before it is flushed.
- **What a lock-free version would need:**
  - Atomic pointers for every `next[i]`, with atomic loads in every walk.
  - Build a node completely, then publish it with one pointer swing.
  - Link with compare-and-swap, level 0 first, and retry from a fresh walk when it fails.
  - Never remove nodes (tombstones already do this). Overwriting becomes an atomic swap to an immutable entry. `size` and `height` become atomics.
  - Go's garbage collector handles freeing nodes, which is the hard part in C++.
- **Why I did not build it:** the store has one writer (the group commit worker), so the only contention is readers against one writer. An `RWMutex` is enough. (Inferred, not measured.)

## Still open

- No file lock, readers wait during an fsync, and `Merge` blocks everything.
