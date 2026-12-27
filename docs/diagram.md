# Architecture

```
                    WRITE PATH                              READ PATH
                    ──────────                              ─────────
   Put(k, v) / Delete(k)                                    Get(k)
        │                                                      │
        ▼                                                      ▼
 ┌─────────────┐                                      ┌─────────────────┐
 │ 1. WAL      │ append + fsync                       │ 1. Memtable     │ newest data
 └─────┬───────┘                                      └───────┬─────────┘
       ▼                                                      │ miss
 ┌─────────────┐                                              ▼
 │ 2. Memtable │ sorted, in memory                    ┌─────────────────┐
 └─────┬───────┘                                      │ 2. Immutable    │ being flushed
       │ full (e.g. 4 MiB)                            │    memtable     │
       ▼                                              └───────┬─────────┘
 ┌─────────────┐                                              │ miss
 │ 3. Freeze   │ becomes immutable; new memtable              ▼
 │             │ + new WAL take writes                ┌─────────────────┐
 └─────┬───────┘                                      │ 3. L0 SSTables  │ overlap, so check
       ▼                                              │  (newest first) │ every one, bloom
 ┌─────────────┐                                      └───────┬─────────┘ filter skips most
 │ 4. Flush    │ write NNN.sst.tmp, fsync, rename             │ miss
 └─────┬───────┘                                              ▼
       ▼                                              ┌─────────────────┐
 ┌─────────────┐                                      │ 4. L1, L2, ...  │ no overlap, so one
 │ 5. Manifest │ add the new SSTable to the live list │                 │ file per level
 └─────┬───────┘                                      └───────┬─────────┘
       ▼                                                      │ miss
 ┌─────────────┐                                              ▼
 │ 6. Delete   │ old WAL, its data is now in the SSTable   not found
 │    old WAL  │
 └─────────────┘            Background: compaction merges L0 → L1 → L2, drops old versions
```
