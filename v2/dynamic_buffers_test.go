package apexjson

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestDynamicMarshalOwnership(t *testing.T) {
	for _, n := range []int{1024, marshalScratchCapacity + 32} {
		value := map[string]any{"rows": []any{strings.Repeat("a", n)}}
		out, err := Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		value["rows"] = strings.Repeat("b", n)
		other, err := Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		clear(other)
		if !bytes.Equal(out, want) {
			t.Fatalf("output changed for %d bytes", n)
		}
	}
}

func TestWideMapScratchReuse(t *testing.T) {
	for _, n := range []int{17, 4100, 33, 16} {
		inner := make(map[string]string)
		outer := make(map[string]any)
		for i := range n {
			k := strconv.Itoa(i)
			inner[k] = k
			outer[k] = i
		}
		outer["inner"] = inner
		want, err := json.Marshal(outer)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 0, len(want))
		for range 3 {
			buf, err = AppendMarshal(buf[:0], outer)
			if err != nil || !bytes.Equal(buf, want) {
				t.Fatalf("wide map with %d keys failed, err=%v", n, err)
			}
		}
	}
}

func TestDirectRecordGrowth(t *testing.T) {
	type record struct{ Text string }
	var rows []record
	for _, count := range []int{0, 8, 9, 2000, 1} {
		src := "[" + strings.Repeat(`{"Text":"abcd"},`, count) + `{"Text":"last"}]`
		if err := Unmarshal([]byte(src), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != count+1 || rows[count].Text != "last" {
			t.Fatalf("incorrect result at %d", count)
		}
		if err := Unmarshal([]byte("[]"), &rows); err != nil || rows == nil || len(rows) != 0 {
			t.Fatal("empty array")
		}
	}
}

func TestLargeTextCacheCollisions(t *testing.T) {
	c := scalarCache{keys: new([64]scalarKeys)}
	c.result.enabled = true
	var old any = "previous"
	for i, value := range []string{"abc", "axc", "abc", "ayc", "axc", "azc", "abc"} {
		old = c.text(int32(i), []byte(value), tokenStringASCII, old)
		if old != value {
			t.Fatalf("got %q, want %q", old, value)
		}
	}
}

func BenchmarkAppendMarshalLargeDynamicMap(b *testing.B) {
	src := append(append([]byte(`{"rows":`), benchLarge1MiB...), '}')
	var v map[string]any
	if err := Unmarshal(src, &v); err != nil {
		b.Fatal(err)
	}
	dst, err := Marshal(v)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		dst, err = AppendMarshal(dst[:0], v)
		if err != nil {
			b.Fatal(err)
		}
	}
}
