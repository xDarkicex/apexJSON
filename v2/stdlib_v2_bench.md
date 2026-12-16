# ApexJSON v2 and Go's encoding/json/v2

Local comparison on Linux amd64, Intel Core i3-10110U, Go 1.25.7 with the jsonv2 experiment and GOMAXPROCS=4. Each cell is the median of five 350 ms runs. Both codecs used default options in the same binary. The benchmark checked decoded values and round trips before timing.

Run from the v2 module.

```sh
GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkStdlibV2$' -benchmem -benchtime=350ms -count=5
```

Each pair shows **ApexJSON / standard library**. The speed ratio divides the standard library time by the ApexJSON time. Above 1× favors ApexJSON. Go heap counts exclude memory mapped by the decoder and encoder. Timings include warm caches. ApexJSON can borrow immutable input strings.

Fresh cases reset the destination to its zero value on every iteration. Reuse cases preserve the destination after warm-up. MediumMapReuse alternates two input buffers with different IDs. LargeMapAlternate changes every row's name across two buffers. Large cases use the repository's roughly 1 MiB array of repeated records, wrapped in a rows object for map benchmarks. Both encoders return new byte slices.

## Decode

| Case | ns/op | Speed ratio | MB/s | Heap B/op | Allocs/op |
|---|---:|---:|---:|---:|---:|
| SmallStructFresh | 549.0 / 1,035.0 | 1.89× | 109.3 / 58.0 | 152 / 112 | 2 / 3 |
| SmallStructReuse | 402.0 / 822.2 | 2.05× | 149.2 / 73.0 | 0 / 0 | 0 / 0 |
| EscapedStructReuse | 558.4 / 1,002.0 | 1.79× | 121.8 / 67.8 | 16 / 16 | 1 / 1 |
| SmallMapFresh | 792.3 / 1,909.0 | 2.41× | 75.7 / 31.4 | 408 / 576 | 4 / 13 |
| MediumMapReuse | 3,592.0 / 13,844.0 | 3.85× | 132.2 / 34.3 | 0 / 2,808 | 0 / 99 |
| LargeStructsFresh | 2,624,303.0 / 8,246,527.0 | 3.14× | 399.6 / 127.2 | 566,096 / 2,654,092 | 5 / 19 |
| LargeStructsReuse | 2,658,729.0 / 7,529,702.0 | 2.83× | 394.4 / 139.2 | 0 / 0 | 0 / 0 |
| LargeMapFresh | 6,503,932.0 / 11,161,464.0 | 1.72× | 161.2 / 93.9 | 3,520,337 / 4,820,633 | 19,978 / 109,869 |
| LargeMapReuse | 5,242,519.0 / 12,334,840.0 | 2.35× | 200.0 / 85.0 | 0 / 4,154,615 | 0 / 109,853 |
| LargeMapAlternate | 5,407,916.0 / 12,014,913.0 | 2.22× | 193.9 / 87.3 | 0 / 4,154,609 | 0 / 109,853 |

## Encode

| Case | ns/op | Speed ratio | MB/s | Heap B/op | Allocs/op |
|---|---:|---:|---:|---:|---:|
| SmallStruct | 177.7 / 615.5 | 3.46× | 337.7 / 97.5 | 80 / 128 | 1 / 2 |
| EscapedStruct | 207.2 / 646.5 | 3.12× | 308.9 / 99.0 | 80 / 128 | 1 / 2 |
| MediumMap | 3,632.0 / 6,426.0 | 1.77× | 119.5 / 67.5 | 448 / 600 | 1 / 11 |
| LargeStructs | 2,079,575.0 / 5,076,887.0 | 2.44× | 504.2 / 206.5 | 1,048,576 / 1,048,621 | 1 / 2 |
| LargeMap | 5,287,846.0 / 6,338,662.0 | 1.20× | 198.3 / 165.4 | 1,048,598 / 1,125,756 | 1 / 5 |

## Reusing the output buffer

On the same large dynamic map, `AppendMarshal(dst[:0], v)` measured **0 B/op and 0 allocs/op** in all five runs, with a median of 5.25 ms/op (199.8 MB/s). The caller supplied enough capacity for the full encoded result. Reusing that buffer overwrites the previous output.

```sh
GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkAppendMarshalLargeDynamicMap$' -benchmem -benchtime=350ms -count=5
```

The Go 1.25.7 [Marshal implementation](https://github.com/golang/go/blob/go1.25.7/src/encoding/json/v2/arshal.go#L174-L182) uses a buffered encoder and clones its output. ApexJSON stages dynamic containers in its existing 2 MiB arena and copies the completed document into an independent result. Larger documents can grow onto the heap. Pool misses and wide maps can also allocate.
