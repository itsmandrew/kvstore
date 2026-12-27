# B-Tree vs LSM Tree

Both are ways to store sorted keys on disk. They differ in when they do the sorting work.


B-Tree: a sorted filing cabinet
- Data lives in pages (fixed-size blocks) arranged as a tree. The top pages say "keys A to M go left, N to Z go right" and the bottom pages (leaves) hold the data.
- Every key has exactly one home. A write finds that home and changes it in place.
- The data is always sorted on disk.
- Used by most traditional databases (Postgres, MySQL, SQLite).


LSM Tree: a pile of sorted notes, tidied up later.
- A write goes into memory (the memtable, plus the WAL for safety). Nothing on disk is edited.
- When memory fills up, it's written out as one new sorted, immutable file (an SSTable).
- Over time you collect many files. A background job (compaction) merges them, drops old versions and deletes, and keeps the count low.
- A key may exist in several files, and the newest one wins.
- Used by LevelDB, RocksDB, Cassandra.


Comparisons:

WRITE:
  - B-tree: find the page, change it in place
  - LSM-tree: append to the WAL, insert into memory

DISK WRITES:
  - B-tree: random
  - LSM-tree: sequential

READ:
  - B-tree: look in 1 place
  - LSM-tree: check memory, then possible several files

CLEANUP:
  - B-tree: none (stays sorted)
  - LSM-tree: compaction, in the background

Trade-off:
- A B-tree does the sorting work at write time, so reads are cheap and writes are costly
- An LSM does the sorting work later, in batches, so writes are cheap and reads and compaction cost more.


Read, write and space amplification:
- Write amplification: bytes written to disk for each byte the user wrote.
- Read amplification: how many places (pages or files) a single Get has to check.
- Space amplification: bytes on disk compared to the size of the live data.
- You can't minimize all three. Improving one makes another worse.
  - B-tree: low read amplification (a few pages). High write amplification (a whole page rewritten per small change). Moderate space amplification (pages are partly empty after splits).
  - LSM-tree: low write amplification at write time (sequential appends), but compaction rewrites data later. Higher read amplification (several files). Higher space amplification (old versions and tombstones until compaction).
  - Compaction is the dial. Compacting more often lowers read and space amplification and raises write amplification.

Why both designs need a WAL:
- B-tree: a page split touches several pages. A crash halfway leaves a torn, inconsistent tree. The WAL records the change first, so recovery can finish or undo it.
- LSM-tree: the memtable lives only in RAM, so a crash loses it. The WAL is the durable copy. On open, replay it to rebuild the memtable. Once the memtable is flushed to an SSTable, its WAL is deleted.
- In both, the WAL is sequential appends, which is cheap. It turns "random write that might tear" into "append now, apply later."

Where my current implementation fits:
- My current Bitcask store is neither, it's an append-only log (like an LSM's write side) with a hash index (no sorted order). Part 2 gives my store the sorted structure.

LSM vocabulary:
- Memtable: sorted in-memory buffer that takes writes
- SSTable: an immutable, sorted file on disk.
- Tombstone: a delete marker. The key can't just vanish, because older files may still hold it.
- Compaction: merging files to drop old versions and tombstones.
- Bloom filter: a quick "this key is definitely not in the file", which saves reads.
- Sparse index: one index entry per block, not per key.
- Manifest: the list of which SSTables are live.


CORE CONCEPTS:
1. What does a B-tree do on a write, and why is that slow on disk?
- A B-tree updates data in place. It walks from the root to the leaf page that owns the key, changes that page, and writes the whole page back (often 4 to 16 KiB). If the page is full, it splits the page and updates the parent too.

- This is slow on disk for three reasons:
  - Random I/O: each key lands on a different page, so the writes are scattered.
  - Write amplification: a whole page is rewritten to change a 100-byte value.
  - Double writes: a split touches several pages, so a crash mid-split can corrupt the tree. B-trees therefore also keep a WAL, and every write happens twice.

2. What does an LSM do instead, and what does it pay for later?
- An LSM never edits data on disk. A write goes to the WAL (sequential append, for durability) and into the memtable (sorted, in memory). When the memtable is full, it's written out as a new immutable SSTable in one sequential pass.

- Writes are fast because every disk write is an append or a bulk sequential write, and nothing is changed in place.

- It pays for this later in three ways:
  - Slower reads: a key may be in the memtable or any of several SSTables, so a Get may check many places. Bloom filters and compaction reduce this.
  - Compaction work: a background job rewrites the same data many times as it merges files. This is write amplification, moved out of the write path and into the background.
  - Extra space: old versions and tombstones stay on disk until compaction removes them.


3. What does our Bitcask store give up?
- No range scans. A hash index has no key order, so "all keys from a to f" or "everything with prefix user:" means checking every key.
- The whole index must fit in RAM. There is one in-memory entry per key. With enough keys the process runs out of memory, no matter how small the data on disk is.
- Slow startup: opening replays every record in every segment to rebuild the index. Startup time grows with the amount of data.
- Whole-store merges: merge rewrites every live record using the full in-memory index. There is no cheap sorted merge of small files.


4. Why is an LSM read slower, and what makes it fast again?
- Why slower: the newest value for a key could be in the memtable or in any SSTable, and the same key may exist in several files. A Get checks them from newest to oldest and stops at the first hit. A key that doesn't exist is the worst case, because it has to check everything.

What fixes it:
- Bloom filters. Each SSTable keeps a small filter that says "this key is definitely not here" or "maybe here". That skips most files, and misses become cheap.
- Compaction: it merges files, so fewer files exist to check, and old versions are dropped.
- Sparse index: inside a file, a binary search over the index block finds the one data block that could hold the key, so a file costs one block read, not a scan.
- Block cache, hot blocks stay in memory.

One line summary: a B-tree pays on every write so reads are cheap. An LSM makes writes cheap and pays later, in reads and in background compaction.


WTF is an SSTable?
- An SSTable (Sorted String Table) is a file on disk that holds key-value pairs sorted by key. It is written once and never changed.

Three properties:
- Sorted: keys are in order, so you can binary-search or read a range.
- Immutable: once written, the file is never edited. To change a key you write a newer value into a newer SSTable. This is why crashes are easy to handle, since a half-written file is just discarded.
- Self-contained: carries its own index, so you can find a key without reading the whole file.

Questions:
1. Why do we need the sorted structure when hashing is already efficient?
  - We don't need it for Get and Put. A hash index is fast for single-key lookups, and for those operations, the Bitcask store is already good. Sorting buys you other things.

  - Range and ordered scans: "all keys from user:100 to user:200" or "everything starting with order:" can't be done with a hash. Keys are scattered, so you'd have to check every key. With sorted data you find the start and read forward.

  - The index doesn't have to fit in RAM. Bitcask keeps one entry per key in memory. With 1 billion keys, that's GBs of RAM. A sorted file needs only a sparse index (one entry per block, not per key), because sorted order lets you binary-search to the right block and scan inside it.
