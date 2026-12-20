# Notes

## Step 1: Setup and tooling

### What I already know about databases
- Needs a primary key, based in table formats
- Very basic knowledge, have worked and had classes to this previously
- No deep understanding of how it works underneath, only know the surface level of how to query against it, writing, logging, reading, and etc. 
- Different database types I understand

### What I hope to learn
- Deep understanding of how a database is implemented
- Can benchmark these type of things and understand bottlenecks

## Step 2: In-memory store and API

### Pointers in Go: `&` and `*`

- `&` means "address of". It makes a pointer to something.
- `*` has two uses:
  - **In a type:** `*MemStore` means "a pointer to a `MemStore`".
  - **On a pointer value:** `*p` follows the pointer to the value (dereferencing).

```go
x := 5
p := &x          // p holds the address of x
fmt.Println(*p)  // 5
*p = 10          // x is now 10
```

### Why use a pointer receiver?

- **Without one**, Go copies the value on each method call. Changes to the copy wouldn't affect the original store.
- **With one**, every call works on the same store.
- Copying a struct that contains a `sync.RWMutex` would copy the lock, which is a bug. `go vet` warns about it.

### What's a mutex
- A mutex makes sure only one goroutine at a time runs a piece of code that touches shared data.

Why I need one?
- Go can run many gorouttines at the same time. MemStore holds a map, and Go maps aren't safe to read and write from multiple goroutines at once. If two goroutines write at the same time, Go can crash with error -> concurrent map writes. 
- -race will catch this bug

Basic Idea:
- Mutex works like a bathroom key:
- Lock() takes the key, if someone else has it, you wait
- Unlock() puts it back.

What is RWMutex?
RWMutex has two kinds of locks
- Read Lock, RLock() & RUnlock(), many readers can hold at once, as long as nobody is writing
- Write Lock, Lock(), Unlock(), one writer, with no readers or other writers

My plan is single writer, many readers.

More...
- Go slice shares memory; a pointer to an array, a length, and a capacity. Copying a slice copies the header, not the array. So two slices can point at the same bytes.


## Step 3: Record encoding

A record is one entry in the WAL: a single Put or Delete, turned into bytes you can write to the file.

Why you need it?
A file is just a stream of bytes, with no boundaries. If you write Put(a, 1) and then Put(b, 2), you'd get something like a1b2. When you read it back, you can't tell where one operation ends and the next begins.

A record adds structure so you can read the file back correctly"
[crc][keylen][valLen][type][key][value]

type - put or delete
keyLen, valLen - says how many bytes to read for thee key and value, so you know where the next record starts
key, value - the actual data
crc - a checksum over the rest. it tells you whether the record was written completely and correctly

What the checksum protects against?
If power dies while writing a record, only part of it reaches the disk. On restart, the checksum won't match, so you know that record is incomplete or corrupt. Then you can stop replaying and ignore it, instead of loading garbage into your store.

The checksum is a fingerprint of the record's contents.

When writing (Encode)
1. Build the cord: lengths, type, key and value.
2. Run all those bytes through the CRC math. You get a 4-byte number.
3. Store that number at the front of the record.

When reading (Decode)
1. Read the record back from the file.
2. Run the same bytes through the same math, which gives you a new number.
3. Compare it with the number stored at the front:
  - Same: the record is exactly was written
  - Different: something changed, Return ErrCorrupt

write: bytes -> CRC math -> 0xA1B2C3D4 (saved with the record)
read: bytes -> CRC math -> 0xA1B2C3D4 == saved? OK
                        -> 0xFFFF000 != saved? corrupt

How this ties in a big sense?

A database promises that data you were told is saved won't be lost or silently wrong, even if the power cuts out.

The problem: memory is fast but disappears on a crash. Disk keeps data but is slow, and a crash can leave a write half-done.

What this gives you:
- Durability: every change is written to disk first, so it can be replayed after a crash
- Trust in what's on disk: the checksum separates a good record from a half-written or damaged one, without it, replay would load garbage and you wouldn't show.
- Knowing where to stop: after a crash, the log's last record may be cut off. The error types tell you to keep everything before it and discard that last one.

Real databases like SQLite, Postgres and LevelDB rely on the same idea. This step is the foundation that the rest of your project builds on: WAL, crash recovery and compaction.


## Step 5: Durability and fsync

What fsync does is guarantee the data is physically saved to the disk, not just held in OS memory.

Before, Put returned success once the record was written to the log, but it might only have been in OS memory. Now it returns success only after the record is safely on disk.

We have 3 policies, SyncNever, SyncAlways, and SyncInterval.
Based off the benchmarks that we have we have the following results:

- SyncAlways, 3,530,058 ns/op
- SyncInterval (10 ms), 2,433 ns/op
- SyncNever 1,383 ns/op

What this shows:
- SyncAlways waits for the disk on every append. The ~3.5 ms is the disk round trip, which is far slower than memory.

- SyncInterval is almost as fast as SyncNever, because syncing happens in the background, once per 10 ms for all the writes in between.

- SyncNever is just memory copying, with no waiting on the disk.


The failure each policy allows (can lose after a power cut):
- SyncAlways: nothing confirmed
- SyncInterval: up to ~10ms of confirmed writes
- SyncNever: whatever the OS hadn't flushed yet


On macOS, fsync(2) only moves data to the drive, whose own cache may hold it or recorder it. F_FULLFSYNC asks the drive to flush too, which is slower. Go's File.SYnc on darwin uses F_FULLSYNC (falling back to fsync on file systems that don't support it), so SyncAlways is a full flsuh. That's the main reason it's 2500x slower than SyncNever.


## Step 6: Crash Recovery

A crash can stop a write halfway, so the log can end with part of a record. This is a torn write. On open, the store has to deal with it.

Torn vs corrupt:
- Torn tail: the file ends partway through a record. Cut it off with Truncate and carry on.
- Corrupt: the bytes are there but a checksum does not match. Refuse to open and leave the file alone. Skipping could bring back deleted keys or serve old values.

Header checksum:
The new record layout is [crc][keyLen][valLen][type][headerCRC][key][value].

What surprised me: a damaged length in the middle of the log looked exactly like a torn tail, so Open deleted the good records after it without any error. The header checksum catches a bad length before it is trusted.

Truncating matters: if the torn bytes stay in the file, the next append lands behind them, and the torn tail turns into mid-log corruption.

Failed writes and syncs:
After a write or fsync fails, the WAL refuses all later appends. We no longer know what is on disk. Reopen the store to write again.

SIGKILL test:
A child process writes in a loop and the parent kills it at a random time. Every acknowledged key must still be there. It passed 200 times.

This tests a process crash, NOT a power cut. The OS keeps written data when a process dies, so this test would pass even with SyncNever.

Still open: if a crash leaves zeros or junk at the end of the log, it counts as corruption and the store will not open.


## Step 7:

1. What compaction does
It rewrites the log with one record per live key, so the file shrinks and the data
stays the same.

2. How it's done safely (rename trick)
- Write the new log to wal.log.tmp -> sync it -> rename over wal.log -> sync the folder
- Rename is atomic, so a crash leaves either the old log or the new one.
- A leftover .tmp is deleted when the store opens.

3. The crash points I tested
- Half-written temp, complete temp before rename, and after rename. All of them recover
the same data

4. Failed reopen after the rename
- The store would be writing to a replaced file, so it refuses writes instead.

5. Automatic compaction
- We track logBytes and liveBytes in our DurableStore. It compacts when the log is big enough and the garbage share is over the ratio. It's off by default.

6. Blocking (the measurement test)
- Numbers (100,000 keys, 100-byte values, SyncNever, 3 runs on an Apple M4 Pro): Compact took 157, 165 and 190 ms. The slowest Get waited 157, 165 and 190 ms, within a few microseconds of the Compact time every run.
- What it means: a Get that arrives when Compact starts waits for the whole Compact. Readers are fully blocked, not slowed down.
- Caveat: SyncNever hides the cost of the fsyncs, so a real Compact with the default policy would block for longer.
- Why: Compact holds the write lock the whole time.

7. Why deletes can be dropped here
- With one log file, compaction replaces the whole log, so no older put come back.
- With several files or levels, an older file may still hold the put, so a delete record
must stay until it's safe

Why sync the directory after the rename
- Rename is atomic, so a crash can leave a half-swapped log. But it only changes the name in memory. A power cut before the OS saves it can brigng back the old name, so wal.log would point at the old log again and writes made after compaction would be lost.

- Same rule applies to files. A Write isn't durable until fsync on the file, and a Rename isn't durable until fsync on the folder that holds it. So Compact syncs the temp file's contents first, then renames it, then syncs the folder (syncDir)

EXAMPLE:
Put name=andrew, Put city=paris, Put name=andy, Delete city, Put lang=go
5 records
map: name=andy, lang=go

Compact:
1. Write map to wal.log.tmp: [name=andy][lang=go]
2. Sync the temp file
3. Rename tmp over wal.log (atomic)
4. Reopen wal.log
5. Sync the folder

wal.log: [name=andy][lang=go]
records
map: name=andy, lang=go
same, data
