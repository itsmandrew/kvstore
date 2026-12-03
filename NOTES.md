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
2. Run all those bytes through the CRC math. You get a 4-byte numberr.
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
