package apexjson

import (
	"errors"
	"strings"
	"testing"

	"github.com/xDarkicex/memory"
)

func TestSegmentedTapeFirstGrowth(t *testing.T) {
	// Give AllocsPerRun a fresh decoder for every call, including its warmup.
	const runs = 4
	var ds [runs + 1]*Decoder
	for i := range ds {
		d, err := NewDecoderSize(4096, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Free()
		ds[i] = d
	}
	// Root, key and array fill the initial tape. The next array spans
	// two chunks and closes after the innermost chunk has been allocated.
	src := []byte(`{"a":[[` + strings.Repeat("0,", tapeChunkSize) + `42]],"z":false}`)
	i := 0
	if n := testing.AllocsPerRun(runs, func() {
		d := ds[i]
		i++
		if err := d.Parse(src); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("first growth allocated %v objects per parse", n)
	}
	d := ds[0]
	s := &d.doc.slab
	if len(s.meta) != 3 || s.directory == nil || s.directory[0] == nil || s.directory[1] == nil || s.directory[2] != nil {
		t.Fatal("unexpected segment layout")
	}
	first, second := s.directory[0], s.directory[1]
	if s.skip(3) != 3+tapeChunkSize+2 || s.end(3) != uint32(len(src)-12) {
		t.Fatalf("bad close across chunks: %v len %d", s.view(3), len(src))
	}
	if v := d.Get("a", "0", "65536"); v.Int() != 42 {
		t.Fatalf("last value %.30s", v.RawJSON())
	}
	it := d.Get("a", "0").ArrayIter()
	count := 0
	for it.Next() {
		count++
	}
	if count != tapeChunkSize+1 {
		t.Fatalf("iterated %d elements", count)
	}
	z := d.Get("z")
	if err := z.SetInt(12345); err != nil || z.Int() != 12345 {
		t.Fatalf("fixed mutation %.30s %v", z.RawJSON(), err)
	}
	if err := z.SetRaw([]byte(`{"x":5}`)); err != nil || d.Get("z", "x").Int() != 5 {
		t.Fatalf("reparse %v", err)
	}
	d.Reset()
	if err := d.Parse(src); err != nil {
		t.Fatal(err)
	}
	if first != s.directory[0] || second != s.directory[1] || d.Get("z").Type() != TypeBool {
		t.Fatal("chunks not reused")
	}
	d.Free()
	if s.directory != nil || s.pool != nil || s.arena != nil {
		t.Fatal("retained freed tape")
	}
}

func TestSegmentAllocationFailure(t *testing.T) {
	d, err := NewDecoderSize(4096, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	s := &d.doc.slab
	s.pool.Free()
	s.pool, err = memory.NewPool(memory.AllocatorConfig{PoolSize: 512 << 10, SlabSize: 512 << 10}, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Parse([]byte("[1]")); !errors.Is(err, memory.ErrPoolExhausted) || d.Root().Exists() {
		t.Fatalf("growth error %v", err)
	}
	if err = d.Parse([]byte("42")); err != nil || d.Root().Int() != 42 {
		t.Fatalf("reuse after error %v", err)
	}
}

func BenchmarkSegmentedParse(b *testing.B) {
	d, err := NewDecoderSize(32<<10, 1024)
	if err != nil {
		b.Fatal(err)
	}
	defer d.Free()
	b.ReportAllocs()
	b.SetBytes(int64(len(benchLarge1MiB)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := d.Parse(benchLarge1MiB); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPooledDecodeAcrossSegments(t *testing.T) {
	src := []byte(`{"k":[` + strings.Repeat("1,", decoderDefaultNodeCap+tapeChunkSize) + `{"last":42}]}`)
	var dst map[string]any
	for range 2 {
		if err := Unmarshal(src, &dst); err != nil {
			t.Fatal(err)
		}
		list := dst["k"].([]any)
		if len(list) != decoderDefaultNodeCap+tapeChunkSize+1 || list[len(list)-1].(map[string]any)["last"] != float64(42) {
			t.Fatal("missing final object")
		}
	}
}
