package apexjson

import (
	"bytes"
	"encoding/json"
	"reflect"
	"runtime"
	"testing"
)

func TestDecodeMapFresh(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	for range 3 {
		for _, input := range []string{
			`{"rows":[{"a":1,"b":true},{"a":2}],"unused":1}`,
			`{"rows":[{"a":3},{"b":"x"}]}`,
			`{"rows":[[],[1,2,{"nested":true}],{},[["s"]]]}`,
			`{"x":{"a":1},"x":{"b":2},"names":["a","b"],"names":["c"]}`,
			`{"rows":[],"x":{},"name":"a\nb"}`, `null`, `{}`,
		} {
			var want map[string]any
			if err := json.Unmarshal([]byte(input), &want); err != nil {
				t.Fatal(err)
			}
			got, err := d.DecodeMap([]byte(input))
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s got %v want %v err %v", input, got, want, err)
			}
		}
		for _, bad := range []string{"[]", "{", `{"rows":[{},1e999]}`} {
			if _, err := d.DecodeMap([]byte(bad)); err == nil {
				t.Fatal(bad)
			}
		}
		d.Reset()
	}
}

func BenchmarkFreshMapStorage(b *testing.B) {
	src := append(append([]byte(`{"rows":`), benchLarge1MiB...), '}')
	alt := bytes.ReplaceAll(src, []byte("alice"), []byte("bruno"))
	for _, mode := range []string{"Owned", "Decoder", "DecoderAlternate"} {
		b.Run(mode, func(b *testing.B) {
			d, err := NewDecoder()
			if err != nil {
				b.Fatal(err)
			}
			if mode != "Owned" {
				defer d.Free()
			}
			inputs := [2][]byte{src, src}
			if mode == "DecoderAlternate" {
				inputs[1] = alt
			}
			for _, input := range inputs {
				var want map[string]any
				if err := Unmarshal(input, &want); err != nil {
					b.Fatal(err)
				}
				got, err := d.DecodeMap(input)
				if err != nil || !reflect.DeepEqual(got, want) {
					b.Fatal("wrong result", err)
				}
			}
			if mode == "Owned" {
				d.Free()
				d = nil
			}
			runtime.GC()
			var start, end runtime.MemStats
			runtime.ReadMemStats(&start)
			b.SetBytes(int64(len(src)))
			b.ReportAllocs()
			var m map[string]any
			i := 0
			for b.Loop() {
				if mode == "Owned" {
					m = nil
					err = Unmarshal(src, &m)
				} else {
					_, err = d.DecodeMap(inputs[i&1])
				}
				if err != nil {
					b.Fatal(err)
				}
				i++
			}
			runtime.ReadMemStats(&end)
			b.ReportMetric(float64(end.NumGC-start.NumGC)/float64(b.N), "GC/op")
		})
	}
}
