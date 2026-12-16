package apexjson

import (
	"strconv"
	"testing"
)

func benchmarkStringLookup(b *testing.B, src []byte) {
	d, err := NewDecoder()
	if err != nil {
		b.Fatal(err)
	}
	defer d.Free()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := d.Parse(src); err != nil {
			b.Fatal(err)
		}
		if d.Get("property").Str() == "" {
			b.Fatal("missing property")
		}
	}
}

func BenchmarkStringLookup(b *testing.B) {
	b.Run("ASCII", func(b *testing.B) {
		benchmarkStringLookup(b, []byte(`{"created_at":123,"score":0.25,"property":"another example value"}`))
	})
	b.Run("UTF8", func(b *testing.B) {
		benchmarkStringLookup(b, []byte(`{"created_at":123,"score":0.25,"property":"東京 café 😀 café 北京"}`))
	})
	b.Run("Escaped", func(b *testing.B) {
		benchmarkStringLookup(b, []byte(`{"created_at":123,"score":0.25,"property":"東京\n\u00e9\ud83d\ude00 café"}`))
	})
}

func BenchmarkUnmarshalChangingValues(b *testing.B) {
	var m map[string]any
	inputs := [2][]byte{[]byte(`{"id":12345,"status":"busy","note":"first\nline"}`), []byte(`{"id":54321,"status":"idle","note":"next\nline"}`)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Unmarshal(inputs[i&1], &m); err != nil {
			b.Fatal(err)
		}
	}
}

// Use a distinct escaped value on every parse. No repeated-value cache hits.
func BenchmarkAppendStringChanging(b *testing.B) {
	d, err := NewDecoder()
	if err != nil {
		b.Fatal(err)
	}
	defer d.Free()
	src := make([]byte, 0, 96)
	var dst [96]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Reset()
		src = append(src[:0], `{"property":"line\n`...)
		src = strconv.AppendInt(src, int64(i), 10)
		src = append(src, '"', '}')
		if err := d.Parse(src); err != nil {
			b.Fatal(err)
		}
		if len(d.Get("property").AppendString(dst[:0])) < 6 {
			b.Fatal("missing value")
		}
	}
}
