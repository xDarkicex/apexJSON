package apexjson

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestAutomaticIndexLifetime(t *testing.T) {
	d, err := NewDecoderSizeAlign(4096, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	var src strings.Builder
	src.WriteString(`{"a":1,"\u0061":2,`)
	for i := range 256 {
		src.WriteString(`"field` + strconv.Itoa(i) + `":0,`)
	}
	src.WriteString(`"last":{"n":42}}`)
	for range 2 {
		if err := d.Parse([]byte(src.String())); err != nil {
			t.Fatal(err)
		}
		for range 4 {
			if d.Get("last", "n").Int() != 42 {
				t.Fatal("scan")
			}
		}
		if d.index.table != nil {
			t.Fatal("eager index")
		}
		for range 12 {
			if d.Get("missing").Exists() {
				t.Fatal("false hit")
			}
		}
		if d.index.table == nil || d.Get("a").Int() != 1 || d.Get("last", "n").Int() != 42 {
			t.Fatal("indexed lookup changed result")
		}
		if ok, err := d.SetPathRaw([]string{"last", "n"}, []byte("1234"), false); !ok || err != nil {
			t.Fatal(err)
		}
		if d.Get("last", "n").Int() != 1234 {
			t.Fatal("stale mutation")
		}
		d.Reset()
		if d.Get("a").Exists() || d.index.table != nil {
			t.Fatal("stale reset")
		}
	}
}

func TestAutomaticMapPaths(t *testing.T) {
	type record struct {
		Labels map[string]uint64
		Meta   map[string]any
		Names  map[string]string
	}
	orig := record{map[string]uint64{"large": math.MaxUint64, "small": 1}, map[string]any{"a": true, "b": float64(7)}, map[string]string{"foo": "bar"}}
	for i := range 64 {
		orig.Labels[strconv.Itoa(i)] = uint64(i)
	}
	for _, v := range []any{orig, &orig, orig.Labels, orig.Names, orig.Meta} {
		got, err := Marshal(v)
		want, _ := json.Marshal(v)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got %s want %s err %v", got, want, err)
		}
	}
	raw, err := Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var dst record
	if err := Unmarshal(raw, &dst); err != nil || !reflect.DeepEqual(dst, orig) {
		t.Fatal(err, dst)
	}
	if err := Unmarshal([]byte(`{"Labels":{"\u0061":1,"a":2}}`), &dst); err != nil || dst.Labels["a"] != 2 || dst.Labels["large"] != math.MaxUint64 {
		t.Fatal(err, dst)
	}
	for _, bad := range []string{"-1", "1.5", "18446744073709551616", "true"} {
		if err := Unmarshal([]byte(`{"a":`+bad+`}`), &dst.Labels); err == nil {
			t.Fatal(bad)
		}
	}
	if err := Unmarshal([]byte("null"), &dst.Labels); err != nil || dst.Labels != nil {
		t.Fatal(err, dst.Labels)
	}
}
