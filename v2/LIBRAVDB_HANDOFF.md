# LibraVDB upgrade guide for ApexJSON v2

Start with the dependency upgrade alone. Measure it before changing how LibraVDB stores or owns JSON. The [consumer results](libravdb_bench.md) and [benchmark overlay](testdata/libravdb/apex_consumer_test.go) use LibraVDB `9cbcb1f` and synthetic inputs. The baseline includes earlier local optimizations beyond the pinned v2.0.4 release.

## 1. Upgrade and establish a baseline

1. Record the consumer's current module version with `go list -m github.com/xDarkicex/apexJSON/v2`. Run the existing SQL and graph tests and save benchmark output on the pinned version.
2. Review and merge the ApexJSON PR. From LibraVDB, set `APEX_REV` to the merged commit SHA or the published v2 module version. Run the commands below. A commit SHA works before a release tag exists. Check the resolved version and any replacement in the module listing.
3. Commit the consumer's module changes separately from call-site changes. Keep the import path ending in `/v2`. The root package is deprecated.

```sh
go get "github.com/xDarkicex/apexJSON/v2@${APEX_REV}"
go list -m -json github.com/xDarkicex/apexJSON/v2
git diff -- go.mod go.sum
go test ./libravdb ./internal/graph ./internal/storage/singlefile
go test -race ./libravdb -run '^Test(SQLJSON|JSONB|JSONEncode|CostModel|SQLMultiPath)'
go test ./libravdb -run '^$' -bench 'Benchmark(SQLJSON|SQLMultiPath|JSONB)' -benchmem -benchtime=350ms -count=5
```

To test a local ApexJSON checkout before merging, run `./v2/testdata/libravdb/run.sh /path/to/libraVDB` from the ApexJSON repository. That script always selects the local checkout through a temporary module replacement. To measure a pinned dependency with the same overlay, omit the replacement step in a temporary copy of the script.

## 2. What existing calls gain

- `CostModelGraphStats.MarshalJSON` and `UnmarshalJSON` in `libravdb/costmodel_scaffold.go` already use the new counter-map paths. Keep the conversion between integer edge kinds and string JSON keys. The native specialization is for the exact type `map[string]uint64`. The 64-label, 64-kind fixture dropped from 528 to 6 allocations on encode and 270 to 14 on decode.
- `Marshal` uses reusable scratch for dynamic containers and cached map-bearing struct plans. The returned bytes remain caller-owned. `Unmarshal` skips redundant lookups on fresh scalar fields and can reuse existing native containers. Missing keys in a reused destination may survive. A nil destination map gives independently retained map storage. Clean decoded strings and keys may still borrow input bytes.
- `Decoder.Get` and `GetPath` adapt to repeated root-object lookups. After eight long scans or misses on a sufficiently large tape, they try a fingerprint index with a 1 MiB limit and fall back to scanning on failure. Lookups preserve the first duplicate. The index is rebuilt for a new document. The segmented tape grows beyond the initial node capacity and retains segments for reuse. Deep parsing still uses stack and memory. Keep application resource limits.

## 3. Choose an API by lifetime

| Consumer need | API and ownership |
|---|---|
| Inspect a few fields | Reuse one decoder per worker. Call `Parse` once, then `Get` or `GetPath`. Check `Exists` and `Type` before typed reads. |
| Walk every row or property once | Use `ArrayIter` or `ObjectIter` over the parsed value. `ObjectIter.KeyBytes` and `Key` expose raw escaped key text. Preserve decoded-key semantics if keys can contain escapes. |
| Probe many keys in a nested object | `Value.MapIn(arena)` produces a read-only `ArenaObject` with `Get` and `Len`. It resolves duplicates to the **last** value. Use it only where that matches the consumer contract. Keep both the decoder and the caller arena alive. |
| Read fresh native map contents immediately | `dec.DecodeMap(src)` clears stale fields recursively and reuses decoder-owned maps and arrays. Treat the entire tree as read-only. It expires on the next decode, parse, reset or free, even on a failed parse. JSON null returns a nil map. |
| Decode text into an existing buffer | `buf = value.AppendString(buf[:0])` appends decoded UTF-8. Check the type first because a missing or non-string value leaves the buffer unchanged. |
| Retain text beyond a parse | `value.StringIn(arena)` copies decoded bytes into a caller-owned arena. That string survives decoder reuse until the arena resets or is freed. Copy to owned Go storage for longer lifetimes. |
| Encode to an existing writer buffer | Assign the returned slice from `AppendMarshal` or `AppendMarshalPtr`. Reset length only when beginning a new output. Finish downstream reads before recycling the backing array. |
| Change one JSON path | Use `SetPathRaw` or `InsertPathRaw` on a worker-owned decoder. Reacquire values after mutation. Copy committed bytes before returning the decoder if the result escapes. |

Keep source buffers immutable for the lifetime of all borrowed results. Never share a decoder concurrently. Reset before returning it to a worker pool. Call `Free` on retirement and consider retiring outliers after unusually large documents. Native map buckets remain visible to the GC. Warm zero-allocation measurements exclude mmap storage, cold setup, growth and cache misses.

## 4. Suggested consumer changes, in order

1. **Profile metadata ownership first.** The full 64-key SQL query stayed near 1.46 ms and 897 allocations. The storage and collection versions of `cloneMetadataValue` accounted for about 88% of sampled allocated bytes. Trace `internal/storage/singlefile/engine.go`, `libravdb/collection.go` and `cloneMetadataForVirtualColumns` in `libravdb/cte_execute.go`. Check whether projection can happen before the first deep copy, or whether an already owned projection can transfer to the next stage. Preserve ownership across locks, snapshots, transaction boundaries, returned rows and concurrent writes. Do not simply remove both clones.
2. **Keep raw JSON lazy where it already exists.** In `libravdb/json_sql.go`, compare `jsonAnyOrAll` on raw input versus an already materialized tree. The 64-key raw case improved 3.76×. Keep native map lookups for existing trees. Avoid serializing a map just to parse it. In `internal/graph/edge_predicate.go`, reuse one parse across all predicates against the same edge. Avoid a second manual index for repeated root probes.
3. **Check write and output boundaries.** Follow the existing append pattern in `internal/pgwire/results.go` and `libravdb/sql_merge.go`. Consider `AppendMarshal` in `internal/graph/properties.go` after the version byte when the final envelope owns its backing array. Preserve canonical encoding and error behavior. Verify that transaction, SDK and network sinks copy or finish using the bytes before reuse.
4. **Keep owned relationship maps where they escape.** `relationshipFields` in `libravdb/sql_multi_path_traversal.go` adds IDs, type and weight. The resulting maps can coexist in a returned slice. Keep independent maps there. Apply the same check to `sql_multi_path_match.go` and `sql_merge.go`. Reserve `DecodeMap` for read-only, single-document scopes. For streaming multiple rows, copy any fields that survive the next parse.

For every migration, compare returned values and errors before timing. Test changed keys, shorter arrays, escaped and duplicate keys, nulls, failed parses, buffer reuse, snapshot isolation and reopen. Report end-to-end query latency, bytes and allocations per operation, GC cycles, and resident memory under realistic worker counts. Revert a call-site change if its isolated win costs more in the full query.
