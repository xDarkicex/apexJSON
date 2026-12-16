package apexjson

import (
	"encoding/json"
	"errors"
	"hash/maphash"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/xDarkicex/memory"
)

func TestArenaObjectAndString(t *testing.T) {
	a, err := memory.NewArena(1<<16, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Free()
	d, err := NewDecoderSize(4096, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	src := []byte(`{"":null,"a":1,"\u0061":2,"hello":"x\n\ud83d\ude00","nested":{"key":4},"raw":"clean"}`)
	if err := d.Parse(src); err != nil {
		t.Fatal(err)
	}
	var saved, clean string
	var index ArenaObject
	if n := testing.AllocsPerRun(50, func() {
		a.Reset()
		if _, err := a.Alloc(1); err != nil {
			t.Fatal(err)
		}
		index, err = d.Root().MapIn(a)
		if err != nil {
			t.Fatal(err)
		}
		if index.Len() != 5 || index.Get("a").Int() != 2 || !index.Get("").IsNull() || index.Get("missing").Exists() {
			t.Fatal("invalid index")
		}
		saved, err = index.Get("hello").StringIn(a)
		if err != nil {
			t.Fatal(err)
		}
		clean, err = index.Get("raw").StringIn(a)
		if err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("%v heap allocations", n)
	}
	nested, err := index.Get("nested").MapIn(a)
	if err != nil || nested.Get("key").Int() != 4 {
		t.Fatal("nested lookup", err)
	}
	d.Free()
	clear(src)
	runtime.GC()
	if index.Len() != 0 || nested.Get("key").Exists() {
		t.Fatal("stale index")
	}
	if saved != "x\n😀" || clean != "clean" {
		t.Fatal("strings did not outlive decoder", saved, clean)
	}
}

func TestArenaBoundsAndUTF8(t *testing.T) {
	a, err := memory.NewArena(8192, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Free()
	tiny, err := memory.NewArena(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer tiny.Free()
	root := Get([]byte("{\"\xff\":\"\xc0\xff\",\"empty\":\"\"}"))
	if _, err := root.MapIn(tiny); !errors.Is(err, memory.ErrArenaExhausted) {
		t.Fatal(err)
	}
	obj, err := root.MapIn(a)
	if err != nil {
		t.Fatal(err)
	}
	v := obj.Get("�")
	if _, err := v.StringIn(tiny); !errors.Is(err, memory.ErrArenaExhausted) {
		t.Fatal(err)
	}
	if got, err := v.StringIn(a); got != "��" || err != nil {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := obj.Get("empty").StringIn(tiny); got != "" || err != nil {
		t.Fatal(got, err)
	}
	if _, err := root.StringIn(a); err == nil {
		t.Fatal("accepted object as string")
	}
	if _, err := v.MapIn(a); err == nil {
		t.Fatal("accepted string as object")
	}
}

func TestArenaObjectProbes(t *testing.T) {
	a, err := memory.NewArena(1<<20, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Free()
	src := map[string]int{}
	for i := range 3000 {
		src[strconv.Itoa(i)] = i
	}
	raw, err := json.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := Get(raw).MapIn(a)
	if err != nil || obj.Len() != len(src) {
		t.Fatal(obj.Len(), err)
	}
	for key, want := range src {
		v := obj.Get(key)
		if !v.Exists() || int(v.Int()) != want {
			t.Fatal(key, v.Int())
		}
	}
}

func TestResultBlockLifetime(t *testing.T) {
	// Keep only interior pointers from several blocks, force decoder reuse
	// and collection, then verify that data and dynamic types survived.
	var src strings.Builder
	src.WriteString(`{"items":[`)
	for i := range 513 {
		if i > 0 {
			src.WriteByte(',')
		}
		src.WriteString(`["row` + strconv.Itoa(i) + `","escaped\n` + strconv.Itoa(i) + `",` + strconv.Itoa(i) + `,-0]`)
	}
	src.WriteString(`]}`)
	var keep []any
	for range 3 {
		var obj map[string]any
		if err := Unmarshal([]byte(src.String()), &obj); err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 15, 16, 31, 32, 511, 512} {
			row := obj["items"].([]any)[i].([]any)
			keep = append(keep, row...)
		}
	}
	runtime.GC()
	for i := 0; i < len(keep); i += 4 {
		n := []int{0, 15, 16, 31, 32, 511, 512}[(i/4)%7]
		if keep[i] != "row"+strconv.Itoa(n) || keep[i+1] != "escaped\n"+strconv.Itoa(n) || keep[i+2] != float64(n) || !math.Signbit(keep[i+3].(float64)) {
			t.Fatalf("corrupt row %d: %v", n, keep[i:i+4])
		}
	}
}

func BenchmarkArenaObject(b *testing.B) {
	d, err := NewDecoder()
	if err != nil {
		b.Fatal(err)
	}
	defer d.Free()
	if err = d.Parse(benchMedium); err != nil {
		b.Fatal(err)
	}
	root := d.Root()
	a, err := memory.NewArena(8192, 64)
	if err != nil {
		b.Fatal(err)
	}
	defer a.Free()
	b.Run("Map", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if root.Map()["name"].Str() != "example" {
				b.Fatal("name")
			}
		}
	})
	b.Run("MapIn", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			a.Reset()
			m, err := root.MapIn(a)
			if err != nil || m.Get("name").Str() != "example" {
				b.Fatal(err)
			}
		}
	})
}

func TestIndependentMapKeys(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	buf := []byte(`{"first":1,"second":2,"third":3}`)
	if err := d.Parse(buf); err != nil {
		t.Fatal(err)
	}
	m := d.Root().Map()
	d.Reset()
	clear(buf)
	runtime.GC()
	for _, key := range []string{"first", "second", "third"} {
		if v, ok := m[key]; !ok || v.Exists() {
			t.Fatalf("wrong key or stale value %s", key)
		}
	}
}

func BenchmarkStringInChanging(b *testing.B) {
	d, err := NewDecoder()
	if err != nil {
		b.Fatal(err)
	}
	defer d.Free()
	arena, err := memory.NewArena(1024, 64)
	if err != nil {
		b.Fatal(err)
	}
	defer arena.Free()
	src := make([]byte, 0, 80)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d.Reset()
		arena.Reset()
		src = append(src[:0], `"line\n`...)
		src = strconv.AppendInt(src, int64(i), 10)
		src = append(src, '"')
		if err := d.Parse(src); err != nil {
			b.Fatal(err)
		}
		name, err := d.Root().StringIn(arena)
		if err != nil || len(name) < 6 || name[4] != '\n' {
			b.Fatal("bad name", err)
		}
	}
}

func TestResultBlockInterning(t *testing.T) {
	var b resultBlocks
	for range 100 {
		if b.text([]byte("same"), false) != "same" || b.number(3.5) != 3.5 {
			t.Fatal("incorrect repeated scalar")
		}
	}
	if b.strings.next != 1 || b.numbers.next != 1 {
		t.Fatal("repeated scalars consumed extra block slots")
	}
	// Identical ends and length produce the same bucket.
	for _, s := range []string{"abcd1efgh", "abcd2efgh", "abcd1efgh", "", "a", "ab", "abc"} {
		if got := b.text([]byte(s), false); got != s {
			t.Fatalf("got %q, want %q", got, s)
		}
	}
	for _, bits := range []uint64{0, 1 << 63, 0, 1<<32 | 1, 0} {
		got := b.number(math.Float64frombits(bits)).(float64)
		if math.Float64bits(got) != bits {
			t.Fatalf("got %x, want %x", math.Float64bits(got), bits)
		}
	}
}

func TestArenaFingerprintCollisions(t *testing.T) {
	a, err := memory.NewArena(4096, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Free()
	// All six fields share their first and last bytes and length.
	raw := []byte(`{"aaa":0,"aba":1,"aca":2,"ada":3,"aea":4,"afa":5}`)
	for pad := range 8 {
		a.Reset()
		if pad != 0 {
			if _, err := a.Alloc(uint64(pad)); err != nil {
				t.Fatal(err)
			}
		}
		m, err := Get(raw).MapIn(a)
		if err != nil || m.Len() != 6 || m.Get("aga").Exists() {
			t.Fatal(err)
		}
		for i := range 6 {
			v := m.Get(string([]byte{'a', byte('a' + i), 'a'}))
			if !v.Exists() || v.Int() != int64(i) {
				t.Fatal(i)
			}
		}
	}
	// Fill the last group, spill into the first, then replace a key
	// behind the full group using its equivalent escaped spelling.
	keys := make([]string, 0, 11)
	for i := 0; len(keys) < 11; i++ {
		k := "k" + strconv.Itoa(i)
		if maphash.String(objectHashSeed, k)&1 == 1 {
			keys = append(keys, k)
		}
	}
	var buf strings.Builder
	buf.WriteByte('{')
	for i, k := range keys[:10] {
		buf.WriteString(`"` + k + `":` + strconv.Itoa(i) + ",")
	}
	buf.WriteString(`"\u006b` + keys[9][1:] + `":99}`)
	a.Reset()
	m, err := Get([]byte(buf.String())).MapIn(a)
	if err != nil || m.Len() != 10 || m.Get(keys[9]).Int() != 99 || m.Get(keys[10]).Exists() {
		t.Fatal("wrapped group lookup", err)
	}
}
