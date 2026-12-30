# SSTable format

A proposal for the on-disk format. Status: draft, nothing is built yet (step 11).

An SSTable is one file that holds key-value pairs sorted by key. It is written once and never changed.

## File layout

```
┌───────────────────────────────┐ offset 0
│ data block 0   (~4 KiB)       │
│ data block 1                  │
│ ...                           │
│ data block N                  │
├───────────────────────────────┤
│ bloom block                   │  filter over every key in the file
├───────────────────────────────┤
│ index block                   │  one entry per data block
├───────────────────────────────┤
│ footer (fixed 40 bytes)       │  always the last 40 bytes
└───────────────────────────────┘
```

## Data block entry

The shape matches the WAL record, so the `record` package can be reused to encode and decode it.

```
┌────────┬────────┬────────┬──────┬─────┐
│ keyLen │ valLen │ type   │ key  │ val │
│ 4 B    │ 4 B    │ 1 B    │ ...  │ ... │
└────────┴────────┴────────┴──────┴─────┘
type: 1 = put, 2 = delete (tombstone, valLen = 0)
```

- Entries are sorted by key.
- Each block ends with a 4-byte CRC over the whole block (one checksum per block, not per entry).
- An entry never spans two blocks, so a read touches exactly one block.

## Index block

```
entry 0: lastKeyLen | lastKey | blockOffset | blockSize
entry 1: ...
...
crc (4 B)
```

`lastKey` is the last key in that data block. To find key `k`, binary-search for the first entry whose `lastKey >= k`. That is the only block that can hold `k`.

## Footer

Fixed size, so the reader can find everything by reading the last 40 bytes first.

```
┌─────────────┬─────────────┬──────────────┬─────────────┬─────────┬───────┐
│ bloomOffset │ bloomSize   │ indexOffset  │ indexSize   │ version │ magic │
│ 8 B         │ 8 B         │ 8 B          │ 8 B         │ 4 B     │ 4 B   │
└─────────────┴─────────────┴──────────────┴─────────────┴─────────┴───────┘
```

`magic` is a constant (for example `0x4B565354`). The reader rejects any file whose magic does not match.

Until bloom filters exist (step 14), the writer sets `bloomOffset` and `bloomSize` to 0. A `bloomSize` of 0 means the file has no bloom block, and the reader skips that step.

## Read flow

```
1. read the last 40 bytes      → footer (check magic and version)
2. read the bloom block        → "definitely not here?" → stop
3. read the index block        → binary search for the one block
4. read that data block        → verify crc, search inside it
```

In practice the bloom and index blocks are read once when the table is opened and kept in memory.

## Write flow

```
1. write entries in sorted order, cutting a new data block at ~4 KiB
2. write the bloom block
3. write the index block
4. write the footer
5. fsync the .tmp file, then rename it to its final name
```

Same `.tmp` + fsync + rename trick as `Merge`. A crash before the rename leaves a `.tmp` file that is ignored.

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Block size | 4 KiB | Matches the OS page size, so one block read is one disk page. Bigger blocks shrink the index but read more bytes per `Get`. |
| Prefix compression | No | Saves space but makes entries harder to search. Can be added later. |
| Checksum | One CRC per block | A bit flip is caught when that block is read, without paying a CRC per entry. |
| Tombstones | Stored as entries (type 2) | Compaction needs them to shadow older puts. |
| Entries across blocks | Never | A read touches exactly one block. |
| Entries larger than a block | Rejected | Keeps blocks fixed-size and the reader simple. |

## Large entries

An entry must fit in one block. The writer rejects anything larger, and `Put` returns an error before anything is written.

- Limit: 9 bytes of entry header + key + value + 4 bytes of block CRC must be `<=` the block size (4 KiB).
- Rejecting early means a bad `Put` never reaches the WAL, so the memtable flush can never fail on size later.
- Cost: this is a much smaller limit than the WAL's 16 MiB record cap. The LSM store has to enforce the smaller limit up front.

## Invariants to test

- Keys are strictly increasing within a table.
- Every key in a data block is `<=` that block's `lastKey` in the index, and greater than the previous block's `lastKey`.
- A flipped byte in a data block, the index, or the footer returns an error, never wrong data.
- A put followed by a newer put for the same key returns the newer value (across tables).
- A tombstone shadows an older put for the same key.
- A key that was never written is not found.
- An entry larger than one block is rejected, and nothing is written for it.
