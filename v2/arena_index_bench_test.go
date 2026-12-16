package apexjson

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/xDarkicex/memory"
)

// Measure rebuilding separately from probing a previously built index.
func BenchmarkArenaIndex(b *testing.B) {
	for _, size := range []int{5, 768, 12288} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			src := make(map[string]int, size)
			keys := make([]string, size)
			misses := make([]string, size)
			for i := range keys {
				keys[i] = "field_" + strconv.Itoa(i)
				misses[i] = "other_" + strconv.Itoa(i)
				src[keys[i]] = i
			}
			raw, err := json.Marshal(src)
			if err != nil {
				b.Fatal(err)
			}
			d, err := NewDecoder()
			if err != nil {
				b.Fatal(err)
			}
			defer d.Free()
			if err = d.Parse(raw); err != nil {
				b.Fatal(err)
			}
			root := d.Root()
			arena, err := memory.NewArena(1<<20, 64)
			if err != nil {
				b.Fatal(err)
			}
			defer arena.Free()
			obj, err := root.MapIn(arena)
			if err != nil {
				b.Fatal(err)
			}
			for i, key := range keys {
				if !obj.Get(key).Exists() || obj.Get(key).Int() != int64(i) || obj.Get(misses[i]).Exists() {
					b.Fatal(key)
				}
			}
			for _, hit := range []bool{true, false} {
				query, name := keys, "Hit"
				if !hit {
					query, name = misses, "Miss"
				}
				b.Run(name, func(b *testing.B) {
					b.ReportAllocs()
					i := 0
					for b.Loop() {
						if obj.Get(query[i]).Exists() != hit {
							b.Fatal(query[i])
						}
						i++
						if i == len(query) {
							i = 0
						}
					}
				})
			}
			b.Run("Build", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					arena.Reset()
					index, err := root.MapIn(arena)
					if err != nil || index.Len() != size {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
