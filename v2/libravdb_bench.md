# LibraVDB consumer benchmarks

These measurements use LibraVDB commit `9cbcb1f` on Linux amd64, Intel Core i3-10110U, Go 1.25.7, GOMAXPROCS=4. Both builds used temporary module replacements. Before used the local ApexJSON v2 snapshot immediately preceding automatic indexing and typed-map changes. After used the updated working tree. LibraVDB's pinned v2.0.4 release was not the baseline.

Each row reports the median of five 350 ms samples per build. The order alternated between runs. Numbers in the last two columns show before → after. Go heap metrics exclude the decoder's off-heap storage. [Raw observations](testdata/libravdb/samples.tsv) include each run.

| LibraVDB operation | Before | After | Heap B/op | Allocs/op |
|---|---:|---:|---:|---:|
| Relationship fields | 844.5 ns | 819.3 ns | 428 → 428 | 5 → 5 |
| SQL mutation JSON encoding | 909.9 ns | 903.8 ns | 128 → 128 | 1 → 1 |
| Graph statistics marshal | 41.530 µs | 18.545 µs | 22,984 → 5,130 | 528 → 6 |
| Graph statistics unmarshal | 35.664 µs | 17.111 µs | 12,726 → 9,650 | 270 → 14 |
| Raw JSON predicate, 1 key | 10.008 µs | 10.147 µs | 17 → 17 | 1 → 1 |
| Raw JSON predicate, 4 keys | 14.952 µs | 15.159 µs | 65 → 65 | 1 → 1 |
| Raw JSON predicate, 64 keys | 106.995 µs | 28.480 µs | 1,166 → 1,156 | 1 → 1 |
| Full SQL query, 1 key | 1.293 ms | 1.270 ms | 1,243,107 → 1,243,108 | 765 → 765 |
| Full SQL query, 64 keys | 1.457 ms | 1.468 ms | 1,334,676 → 1,334,675 | 897 → 897 |

The [benchmark overlay](testdata/libravdb/apex_consumer_test.go) calls LibraVDB's production functions with synthetic fixtures. Statistics contain 64 label counts and 64 edge-kind counts. The raw predicate calls `jsonAnyOrAll` on a 256-field document, querying keys near the end. The full query calls `db.Query` with `?&` against 32 matching JSONB rows and one nonmatching row, checking the result count. Database setup and inserts are outside timing.

The full query showed no clear speedup. LibraVDB can use native maps directly for materialized JSONB. In a separate heap profile of the updated 64-key SQL benchmark, the two `cloneMetadataValue` functions in LibraVDB and its single-file storage package accounted for 87.8% of sampled allocated bytes. That percentage measures allocations, not CPU time.

## Running the current checkout

From the v2 module, pass the path to a LibraVDB checkout. The script uses a temporary module file and Go test overlay. It leaves the consumer checkout unchanged.

```sh
./testdata/libravdb/run.sh ../../libraVDB
```
