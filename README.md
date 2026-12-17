![ApexJSON — a redlining speedometer](docs/images/banner.svg)

# ApexJSON

ApexJSON is an unsafe-first, pure-Go JSON engine for workloads where parsing cost, allocation pressure, and memory layout matter.

The current engine lives in the v2 module:

```text
github.com/xDarkicex/apexJSON/v2
```

> **v1 is 100% deprecated.** The root `github.com/xDarkicex/apexJSON`
> package is retained only as historical code. It receives no new features or
> performance work. Use `github.com/xDarkicex/apexJSON/v2` for the native
> engine, or `github.com/xDarkicex/apexJSON/v2/compat` for an
> `encoding/json`-shaped migration surface.

## Get started

The v2 module requires Go 1.25.7 or newer:

```bash
go get github.com/xDarkicex/apexJSON/v2
```

Choose an API for the work you need:

| Goal | API |
| --- | --- |
| Decode into a Go value | `Unmarshal` |
| Encode a Go value | `Marshal`, `AppendMarshal`, `AppendMarshalPtr` |
| Query or edit a reusable document | `NewDecoder`, `Parse`, `Get`, `SetPathRaw` |
| Migrate from `encoding/json` | `v2/compat` |

![JSON decoding paths](docs/images/decode-flow.svg)

For an `encoding/json`-shaped migration surface, use the compatibility
facade:

```go
import json "github.com/xDarkicex/apexJSON/v2/compat"
```

The facade provides the familiar `Marshal`, `MarshalIndent`, `Unmarshal`,
`NewEncoder`, and `NewDecoder(io.Reader)` APIs. It also exposes `Token`,
`More`, `Buffered`, `UseNumber`, `DisallowUnknownFields`, `SetIndent`, and
`SetEscapeHTML`. Its normal `Decode` path uses ApexJSON's direct decoder, and
its token path builds tokens from ApexJSON's off-heap tape. The adapter reads
`io.Reader` input incrementally, compacts consumed bytes, and preserves
stdlib-shaped errors when a native fast path rejects a value. Strict options
that are not represented in the native decoder use a narrow fallback for that
operation. Use the native `v2` package when you want the reusable off-heap
decoder, lazy values, iterators, mutation, and pointer-oriented
zero-allocation paths.

Compatibility is an on-ramp, not the native hot-path API. It keeps the familiar
`encoding/json` surface while routing ordinary work through ApexJSON. Native
features such as reusable off-heap decoders, lazy values, iterators, and
copy-on-write mutation are available from the main `v2` package.

### Compatibility behavior

The compatibility `Decoder` is a real ApexJSON-backed stream adapter:

- `NewDecoder(r)` reads incrementally from `io.Reader` instead of calling
  `io.ReadAll`.
- It keeps only the current buffered values, compacts consumed prefixes, and
  maintains absolute positions through `InputOffset`.
- Normal typed `Decode` uses ApexJSON's direct decoder. If that fast path
  rejects a value, the operation is retried through `encoding/json` so callers
  receive the standard error type and message.
- `Token` parses the current value through the off-heap tape and copies string
  and key tokens before the stream buffer is compacted.
- `DisallowUnknownFields` and interface-number decoding use the standard
  decoder for that individual operation where native flags do not yet exist.

The compatibility surface may allocate for stream ownership, token
materialization, and narrow fallbacks. Use the native `v2` APIs for reusable
off-heap parsing and allocation-sensitive hot paths.

It is built around three ideas:

- direct typed decoding when the destination type is known;
- a reusable off-heap, structure-of-arrays tape for queries and iteration;
- unsafe pointer and offset operations on the hot paths, with ordinary Go fallbacks for complex values.

The baseline implementation uses portable SWAR scanning. It does not require SIMD instructions, generated code, a JIT, or architecture-specific assembly.

## What makes ApexJSON different

### Direct typed decoding

`Unmarshal` uses a fused scanner and writes supported typed values directly into the destination. It avoids building an intermediate AST when the destination can be handled by the direct decoder.

```go
package main

import (
	"fmt"

	apexjson "github.com/xDarkicex/apexJSON/v2"
)

type Record struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Active bool    `json:"active"`
	Score  float64 `json:"score"`
}

func main() {
	var records []Record
	if err := apexjson.Unmarshal(input, &records); err != nil {
		panic(err)
	}
	fmt.Println(records[0].Name)
}
```

The direct path supports scalar fields, strings, structs, pointers, arrays, and slices. Unsupported or custom-marshaler-heavy destinations fall back to the complete tape-backed decoder so correctness behavior is preserved.

### Native zero-copy raw JSON

The native package provides `apexjson.RawMessage` for trusted embedded JSON:

```go
var payload apexjson.RawMessage
if err := apexjson.Unmarshal(src, &payload); err != nil {
	panic(err)
}

dst, err := apexjson.AppendMarshalPtr(dst[:0], &payload)
```

`RawMessage` borrows the validated input span on unmarshal and appends that
span directly on marshal. With a reusable destination capacity, these paths
are zero-allocation. Keep the source buffer alive and immutable while the raw
message is in use; call `payload.Clone()` when an owned copy is required.

This is intentionally different from plain `[]byte`, which retains JSON's
binary-data convention and encodes as a base64 string. The compatibility
package keeps `encoding/json.RawMessage` semantics for migration callers.

### Off-heap reusable tape

`Decoder` parses into an arena-backed structure-of-arrays tape. The logical node metadata is stored in dense columns:

```text
meta   uint16  // kind + flags
starts uint32
ends   uint32
skips  int32
```

This is a 14-byte logical node footprint without a linked node object or per-node Go pointer. Skip offsets allow subtree navigation without recursively walking every child. The arena is reused across parses, keeping parser metadata out of the Go heap and avoiding steady-state GC work.

```go
dec, err := apexjson.NewDecoder()
if err != nil {
	panic(err)
}
defer dec.Free()

if err := dec.Parse(data); err != nil {
	panic(err)
}

userID := dec.Get("user", "id").Int()
name := dec.Get("user", "name").Str()
fmt.Println(userID, name)
```

`NewDecoder` starts with 4,096 tape nodes. Object keys, containers, and scalar values each use one node. When the initial columns fill, the decoder adds off-heap chunks of 65,536 nodes through `memory.Pool`. Existing nodes stay in place. Each chunk holds 896 KiB of column data. The pool maps virtual memory in 56 MiB slabs on demand and retains chunks across `Parse` and `Reset` until `Free`. Pool bookkeeping is allocated when the decoder is created. Growth errors are returned by `Parse`.

Use `NewDecoderSize` to avoid growth when you know the expected document size.

```go
dec, err := apexjson.NewDecoderSize(
	64<<20, // off-heap arena bytes
	1<<20,  // initial tape nodes
)
```

`Decoder` is reusable but not safe for concurrent use. Use one decoder per goroutine.

### Zero-allocation navigation

`Decoder.Get` and `Decoder.GetPath` return lazy `Value` handles into the tape and source buffer. They do not materialize maps or interface trees.

For a stream of distinct escaped strings, reuse a destination buffer. `AppendString` appends decoded UTF-8 and leaves the destination unchanged for missing or non-string values. It needs no allocation when the destination has enough capacity.

```go
var scratch [256]byte
value := dec.Get("property")
text := value.AppendString(scratch[:0])
// Consume text before reusing scratch.
_ = text
```

`Value.Str()` borrows clean input. For repeated escaped strings up to 64 encoded bytes, a decoder with spare arena space can reuse immutable decoded strings. A cache miss may allocate. The decoder retains up to 16 such strings across resets. Use `Free` when retiring a decoder.

For repeated traversal, use the iterators:

```go
obj := dec.Root()
it := obj.ObjectIter()
for it.Next() {
	fmt.Println(it.Key(), it.Value().Type())
}

items := dec.Get("items")
ait := items.ArrayIter()
for ait.Next() {
	item := ait.Value()
	_ = item.Bytes()
}
```

The iterator methods are designed for zero-allocation traversal. `Value.Map()` and `Value.Array()` intentionally materialize Go collections and therefore allocate; use `ObjectIter` and `ArrayIter` when allocation-free traversal matters.

The package-level helpers are convenient for one-shot access:

```go
value := apexjson.Get(data, "request", "user", "id")
if value.Exists() {
	fmt.Println(value.Int())
}
```

Reuse one `Decoder` for repeated queries. After eight long scans or misses on a sufficiently large root object, `Get` and `GetPath` automatically build a fingerprint index. This preserves first-match lookup semantics. The decoder reuses index storage across parses and falls back to scanning if the index would exceed 1 MiB or storage is unavailable.

### Fresh map contents on a reused decoder

Use `dec.DecodeMap(src)` when each document must replace every field and the application finishes reading the map before decoding the next document. Reuse one decoder per worker and call `dec.Free()` when the worker exits.

```go
row, err := dec.DecodeMap(src)
if err != nil {
    return err
}
fmt.Println(row["id"])
```

Treat the entire result as read-only. Keep the source immutable. The next `DecodeMap`, `Parse`, `Reset` or `Free` invalidates the result, even on a failed parse. Use `Unmarshal` into a nil map for independently retained maps. Input strings can still borrow source bytes in either mode.

The decoder clears and reuses native Go maps and arrays. These remain visible to the GC and retain capacity until `Free`. New shapes, cache misses and larger values can allocate. The tape uses off-heap storage. For selective access, use `Parse` and `Get` to skip map construction entirely.

Run `GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkFreshMapStorage$' -benchtime=500ms -count=5` from `v2` to compare allocation rates and process-wide GC cycles after warm-up.

### Arena-backed object lookups and strings

Use `Value.MapIn` when you need several random lookups in one object. It builds a read-only hash table in a caller-supplied `*memory.Arena` from `github.com/xDarkicex/memory`. The table checks eight key fingerprints at a time and confirms matches against the full key. Objects with only unescaped ASCII keys borrow the source bytes. Other objects store decoded keys in the arena. Keep the source immutable and the decoder and arena live during lookups. Duplicate keys resolve to the last value. `Get` returns a lazy `Value`, and `Len` counts distinct keys.

```go
arena, err := memory.NewArena(64<<10, 64)
if err != nil {
    return err
}
defer arena.Free()

fields, err := dec.Root().MapIn(arena)
if err != nil {
    return err
}
name, err := fields.Get("name").StringIn(arena)
if err != nil {
    return err
}
dec.Reset() // fields is now stale, name is still valid
fmt.Println(name)
```

`StringIn` copies and decodes even on a cache miss. The string survives decoder reuse and input changes. **Finish using the index and every arena string before calling `arena.Reset()` or `arena.Free()`.** This includes strings retained in Go map keys, interfaces or other goroutines. Access to released storage can crash the process. The index also requires a live source document. Both methods return errors on insufficient space.

For ordinary `Unmarshal` results, large dynamic documents group strings and numbers in typed blocks. A result can keep its block alive after the decoder returns to the pool. Normal Go maps still own their buckets and can allocate.

## Unsafe mutation and copy-on-write

Parsed values can be updated without converting the document into a tree of Go maps. The first variable-size mutation copy-on-write clones the borrowed source into the decoder's off-heap arena, then reparses and republishes the affected document state.

```go
userName := dec.Get("user", "name")
if err := userName.SetString("Ada"); err != nil {
	panic(err)
}

count := dec.Get("user", "login_count")
if err := count.SetInt(42); err != nil {
	panic(err)
}
```

For hand-written byte kernels, `MutateUnsafe` exposes a temporary pointer to the value's JSON span:

```go
err := count.MutateUnsafe(func(ptr unsafe.Pointer, n int) {
	// The callback must preserve the span length and leave valid JSON.
	bytes := unsafe.Slice((*byte)(ptr), n)
	_ = bytes
})
```

`MutateBytes` provides the same temporary alias as a byte slice. The alias is valid only during the callback. Invalid candidates are rejected without corrupting the live document, and old `Value` handles are invalidated after reparses or variable-size mutations.

### Native path mutation

The reusable decoder also supports path-aware mutation without materializing a
Go object tree:

```go
path := []string{"profile", "login_count"}
changed, err := dec.SetPathRaw(path, []byte(`42`), true)
if err != nil {
	panic(err)
}
_ = changed

changed, err = dec.InsertPathRaw(
		[]string{"items", "1"},
		[]byte(`{"id":3}`),
		false, // insert before array element 1
)
if err != nil {
	panic(err)
}
```

`SetPathRaw` replaces an existing value and, when requested, creates only a
missing final object key. Missing intermediate paths are valid no-ops. Array
indexes support zero-based, negative, and out-of-range PostgreSQL-compatible
behavior: positive out-of-range creation appends and negative out-of-range
creation prepends. `InsertPathRaw` inserts before or after an array element;
existing object keys are valid no-ops. An empty `SetPathRaw` path replaces the
root; an empty `InsertPathRaw` path is a valid no-op.

Both methods require `replacement` to contain exactly one valid JSON value.
They build a candidate in off-heap storage, validate it through the native
tape parser, and publish it only after parsing succeeds. The caller's input
and replacement slices are never modified. Failed mutations leave the live
document and existing `Value` handles unchanged; successful path mutations
reparse the document and make previously acquired handles stale. Reacquire
values from `Root()` or `GetPath()` after a successful mutation.

`Value.RawJSON()` returns the complete borrowed JSON span, including quotes for
strings and delimiters for objects and arrays:

```go
raw := dec.Get("payload").RawJSON()
```

`RawJSON` does not allocate or materialize a tree. Its slice aliases decoder
source storage and is invalid after `Parse`, `Reset`, `Free`, or any mutation
that reparses the document. Keep the input buffer alive for borrowed values.

All decoder mutation APIs follow the same concurrency rule as parsing: a
single `Decoder` must not be used concurrently; use one decoder per goroutine.

## Marshal paths

ApexJSON caches type metadata, JSON key prefixes, field offsets, and operation classifications. Struct fields are read through unsafe offsets rather than repeated `reflect.Value.Field` operations.

```go
data, err := apexjson.Marshal(record)

dst := make([]byte, 0, 1024)
dst, err = apexjson.AppendMarshal(dst, record)

// Concrete pointer path: avoids interface-based value dispatch.
dst, err = apexjson.AppendMarshalPtr(dst, &record)
```

For plain slices of primitive/string structs, the encoder uses a specialized flat loop over the cached stride and offsets. It bypasses the generic per-field operation dispatcher while retaining the generic path for nested structs, pointers, maps, slices, interfaces, `omitempty`, and custom marshalers.

`AppendMarshalPtr` can run with zero allocations when `dst` already has enough capacity. `Marshal` returns an owned byte slice and may allocate the result buffer; zero allocation is not possible when a new result must be returned to the caller.

### The dynamic fast path

A `map[string]any` — the shape a JSON document becomes once it is decoded into `any` — is encoded without reflection. A type switch supplies the concrete type statically, so the map is iterated with Go's native `range` and its values are dispatched through the same cached type table the typed path uses. There is no `reflect.Value`, no `MapKeys`, and no copy of the map's values out one at a time.

The scratch holding the sorted entries lives on the stack for maps of up to sixteen entries, so a document full of small objects allocates nothing per object. Larger maps sort their keys and look the values back up, because a comparison closure over a pointer-bearing slice costs more than the lookups it saves.

The reflect path remains for everything else — named types, custom marshalers, channels and functions. It is the fallback, not the common case.

Decoding has the same shape. The parser builds an off-heap tape with no reflection in it, and `map[string]any` and `any` destinations are materialized by walking that tape directly. A destination of either concrete type is reached through the pointer, so the reflect-free path does not build a `reflect.Value` for it either.

## Memory and ownership

![Decoder value lifetime](docs/images/lifetime.svg)

- AST/tape columns and reusable parser scratch memory are backed by `github.com/xDarkicex/memory` arenas.
- The input `[]byte` is borrowed by parsed values and should remain alive and unchanged while those values are in use.
- Clean strings and map keys may alias the input bytes. Keep the buffer unchanged for as long as those strings or keys are in use.
- Pooled dynamic decoding caches up to two boxed scalars per slot across 64 slots. Lookup keys live in the arena. Go retains ownership of string and interface results. Unique values, cache misses, cold pools, and newly materialized maps or slices can allocate.
- `Decoder.Free` releases the arena and segment pool and invalidates values obtained from that decoder.
- A `Value` retained across `Parse` or a variable-size mutation becomes stale and reports no live data.
- Off-heap storage removes parser metadata from normal Go heap accounting; it does not make returned byte slices, Go destinations, or explicitly materialized maps allocation-free.

## Performance model

ApexJSON is optimized for different costs through the API the caller already needs:

| Workload | Preferred API | Internal strategy |
| --- | --- | --- |
| Typed structs and record batches | `Unmarshal` | Direct scanner and unsafe destination writes |
| Reusable document access | `Decoder.Parse` | Fused SWAR/scalar parser and off-heap SoA tape |
| Repeated path queries | `Decoder.Get` / `GetPath` | Lazy tape navigation and subtree skips |
| Allocation-free traversal | `ObjectIter` / `ArrayIter` | Cursor movement over skip offsets |
| In-place document edits | `Value.Set*` / `Mutate*` | Off-heap copy-on-write source and reparsed tape |
| Typed serialization | `Marshal` / `AppendMarshalPtr` | Cached unsafe field plans and flat primitive kernels |
| Generic maps and interfaces | `Marshal` / `Unmarshal` | Native type-switch dispatch, a stack scratch, and no reflection on the hot path |

There are no public parser modes to configure. The entry point expresses the operation, while the implementation selects the appropriate internal path.

## Benchmarking

Benchmarks are workload- and machine-dependent, especially on systems with shared CPU contention. The repository reports throughput, latency, bytes allocated, allocation count, and parser-stage timings rather than treating one headline number as universal.

Run the v2 tests and benchmarks from the v2 module:

```bash
cd v2
go test ./...
go test -run '^$' -bench . -benchmem -count=5
```

To compare ApexJSON with the Go 1.25 standard library's experimental `encoding/json/v2`, run this from `v2`:

```bash
GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkStdlibV2$' -benchmem -benchtime=350ms -count=5
```

`BenchmarkStdlibV2` uses each package's default `Marshal` and `Unmarshal` options and checks decoded results and round trips before timing. Fresh runs zero the destination on every iteration. Reuse runs keep the destination after warm-up. The medium map alternates IDs and the large alternate case changes every row's name across two input buffers. Go's allocation metrics exclude off-heap storage. ApexJSON may borrow input strings, so keep input buffers immutable while reading results.

See the [LibraVDB before and after benchmarks](v2/libravdb_bench.md) for consumer and full SQL query measurements.

The [LibraVDB upgrade guide](v2/LIBRAVDB_HANDOFF.md) covers dependency updates, API lifetimes and suggested consumer changes.

See the [Go 1.25.7 comparison results](v2/stdlib_v2_bench.md) for timings and allocations. The older `BenchmarkCompare*` cases labeled `JSONv2` use the separate `github.com/go-json-experiment/json` module.

Run the same cases against [Sonnet](v2/sonnet_bench.md) with `GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkSonnet$' -benchmem -benchtime=350ms -count=5` from `v2`.

The comparison benchmarks include large record arrays, typed decode, marshal, append marshal, parser stages, dynamic decode, and query paths. Percentile latency collection is opt-in:

```bash
APEXJSON_RUN_LATENCY=1 \
APEXJSON_LATENCY_SAMPLES=3000 \
go test -run TestCompareTypedLatency1MiB -v
```

When comparing libraries, report the full tuple: GB/s, ns/op, p50, p99, p99.9, B/op, allocs/op, and retained memory. Run competing implementations under the same workload and hardware conditions.

### Measured results

Apple M2, Go 1.27.1, `-benchmem`. The "before" column is the previous release; "after" is this one. Each figure is the minimum of ten interleaved runs of both builds, so the two columns saw the same machine load — on a shared box, single runs are not comparable and the deltas are worth more than the absolutes.

| Workload | | ns/op | GB/s | B/op | allocs/op |
| --- | --- | ---: | ---: | ---: | ---: |
| Marshal, small struct | before | 119.4 | 0.503 | 144 | 2 |
| | **after** | **117.8** | **0.509** | 144 | 2 |
| Marshal, generic map | before | 1336.0 | — | 1112 | 36 |
| | **after** | **362.4** | — | **256** | **1** |
| Marshal, 1 MiB struct array | before | 1084380 | 0.967 | 1048605 | 2 |
| | **after** | **1046124** | **1.002** | 1048604 | 2 |
| Marshal, 1 MiB as a generic map | before | 8924191 | — | 11153396 | 229714 |
| | **after** | **2617354** | — | **5241562** | **30** |
| Unmarshal into `map[string]any` | before | 480.7 | — | 480 | 9 |
| | **after** | **429.5** | — | 480 | 9 |
| Unmarshal into `any` | before | 490.2 | — | 480 | 9 |
| | **after** | **420.3** | — | 480 | 9 |

The struct path is unchanged because it was already reflection-free: field reads go through cached offsets, not `reflect.Value.Field`. What changed is the dynamic path, which used to pay `reflect.copyVal` for every value in every map.

Against the other engines, on the same runs:

| Workload | ApexJSON | encoding/json | GoJSON | go-json-experiment/json |
| --- | ---: | ---: | ---: | ---: |
| Marshal, small struct | 117.8 ns | 172.0 ns | 109.4 ns | 289.0 ns |
| Marshal, generic map | **362.4 ns** | 940.1 ns | 763.4 ns | 898.1 ns |
| Marshal, 1 MiB as a generic map | **2.62 ms** | 6.18 ms | 4.62 ms | 2.82 ms |
| Unmarshal into `map[string]any` | **429.5 ns** | 1066.0 ns | 554.0 ns | 805.1 ns |
| Unmarshal into `any` | **420.3 ns** | 775.9 ns | 563.3 ns | 610.9 ns |

ApexJSON is ahead on every dynamic workload and still behind GoJSON on small structs, where GoJSON's per-type encoder cache edges out the cached field plans.

## Current scope

ApexJSON is actively optimized and its public surface is still evolving. It currently prioritizes:

- portable SWAR before architecture-specific SIMD;
- unsafe pointer arithmetic and cached metadata on hot paths;
- off-heap arena reuse and minimal GC interaction;
- structure-of-arrays metadata for navigation and skipping;
- correctness-preserving fallbacks for complex Go types;
- zero allocation where the API and ownership model allow it.

It is not yet a generated-code or SIMD engine. Those may become future implementation details, but the portable engine is intended to remain useful on its own.

## License

The repository does not currently include a license file. Consult the project owner for licensing terms.
