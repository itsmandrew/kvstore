# Reasoning

We are building out the LSM-tree for the following technical reasons:

1. My write path already looks like an LSM's. We have an append-only WAL, group commit, segments, and a merge step. An LSM keeps all of that. A B-tree would throw it away and replace it with in-place page updates, a page cache and split logic.

2. Writes stay sequential: We measured 3 us per write with fsync off, and group commit brought synced puts from about 4 ms to about 0.16 ms. A B-tree's random in-place writes would give up that advantage.

3. LSM-tree fixes our known limits: Keys become sorted, so range scans work. The index shrinks to one entry per block, so it no longer has to fit in RAM. Opening a store reads a footer, not every record.

4. Crash safety is simpler. SSTables are immutable and use the same .tmp + fsync + rename trick we already built. A B-tree needs split-safe recovery, which is harder to get right.


Cost we are accepting:
- Reads may check several files, so you need bloom filters and compaction
- Compaction rewrites data in the background (write amplification), which we will measure.
