# ApexJSON v2 and Sonnet

Sonnet revision `239c7b6e4ce8` was pinned for this benchmark. Local comparison on Linux amd64, Intel Core i3-10110U, Go 1.25.7 with the jsonv2 experiment and GOMAXPROCS=4. Each cell is the median of five 350 ms runs. Both codecs used default options in the same binary. The benchmark checked decoded values and round trips before timing.

Run from the v2 module.

```sh
GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkSonnet$' -benchmem -benchtime=350ms -count=5
```

Each pair shows **ApexJSON / Sonnet**. The speed ratio divides the Sonnet time by the ApexJSON time. Above 1× favors ApexJSON. Go heap counts exclude memory mapped by the decoder and encoder. Timings include warm caches. ApexJSON can borrow immutable input strings.

Fresh cases reset the destination to its zero value on every iteration. Reuse cases preserve the destination after warm-up. MediumMapReuse alternates two input buffers with different IDs. LargeMapAlternate changes every row's name across two buffers. Large cases use the repository's roughly 1 MiB array of repeated records, wrapped in a rows object for map benchmarks. Both encoders return new byte slices.

## Decode

| Case | ns/op | Speed ratio | MB/s | Heap B/op | Allocs/op |
|---|---:|---:|---:|---:|---:|
| SmallStructFresh | 550.1 / 607.9 | 1.11× | 109.1 / 98.7 | 152 / 200 | 2 / 5 |
| SmallStructReuse | 414.0 / 497.7 | 1.20× | 144.9 / 120.5 | 0 / 128 | 0 / 3 |
| EscapedStructReuse | 518.7 / 557.1 | 1.07× | 131.1 / 122.0 | 16 / 128 | 1 / 3 |
| SmallMapFresh | 791.0 / 1,434.0 | 1.81× | 75.8 / 41.8 | 408 / 760 | 4 / 22 |
| MediumMapReuse | 4,109.0 / 6,057.0 | 1.47× | 115.6 / 78.4 | 0 / 4,056 | 0 / 107 |
| LargeStructsFresh | 2,543,500.0 / 3,782,547.0 | 1.49× | 412.2 / 277.2 | 566,096 / 1,098,093 | 5 / 19,977 |
| LargeStructsReuse | 2,418,557.0 / 3,755,806.0 | 1.55× | 433.5 / 279.2 | 0 / 532,805 | 0 / 19,975 |
| LargeMapFresh | 6,982,986.0 / 7,143,644.0 | 1.02× | 150.2 / 146.8 | 3,520,335 / 5,459,735 | 19,978 / 129,842 |
| LargeMapReuse | 5,715,372.0 / 7,412,612.0 | 1.30× | 183.5 / 141.4 | 0 / 5,459,399 | 0 / 129,840 |
| LargeMapAlternate | 5,567,898.0 / 7,487,900.0 | 1.34× | 188.3 / 140.0 | 852 / 5,459,399 | 0 / 129,840 |

## Encode

| Case | ns/op | Speed ratio | MB/s | Heap B/op | Allocs/op |
|---|---:|---:|---:|---:|---:|
| SmallStruct | 180.0 / 525.3 | 2.92× | 333.3 / 114.2 | 80 / 408 | 1 / 5 |
| EscapedStruct | 201.3 / 548.4 | 2.72× | 317.9 / 116.7 | 80 / 408 | 1 / 5 |
| MediumMap | 3,759.0 / 4,501.0 | 1.20× | 115.5 / 96.4 | 448 / 792 | 1 / 5 |
| LargeStructs | 2,019,340.0 / 2,431,789.0 | 1.20× | 519.2 / 431.2 | 1,048,576 / 1,048,944 | 1 / 5 |
| LargeMap | 5,584,939.0 / 5,805,757.0 | 1.04× | 187.7 / 180.6 | 1,048,596 / 1,048,965 | 1 / 5 |

Go reports whole allocations per operation. LargeMapAlternate showed a median of 852 B/op for ApexJSON despite displaying 0 allocs/op. That case still incurred heap traffic.
