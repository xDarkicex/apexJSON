//go:build goexperiment.jsonv2

package apexjson

import (
	"bytes"
	stdv2 "encoding/json/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/sugawarayuuta/sonnet"
)

// Run from v2 with GOEXPERIMENT=jsonv2 go test -run '^$' -bench '^BenchmarkStdlibV2$' -benchmem -count=5
// Both implementations use their default options and the same immutable
// inputs. Compare complete values before timing, including on buffer changes.
func BenchmarkStdlibV2(b *testing.B) {
	benchmarkCodecPair(b, "StdlibV2", func(src []byte, dst any) error { return stdv2.Unmarshal(src, dst) }, func(v any) ([]byte, error) { return stdv2.Marshal(v) })
}

func BenchmarkSonnet(b *testing.B) {
	benchmarkCodecPair(b, "Sonnet", sonnet.Unmarshal, sonnet.Marshal)
}

func benchmarkCodecPair(b *testing.B, name string, decode func([]byte, any) error, encode func(any) ([]byte, error)) {
	codecs := []struct {
		name   string
		decode func([]byte, any) error
		encode func(any) ([]byte, error)
	}{
		{"ApexJSON", Unmarshal, Marshal},
		{name, decode, encode},
	}
	escaped := bytes.Replace(benchSmall, []byte("alice"), []byte(`al\nice\u03bb`), 1)
	changed := bytes.Replace(benchMedium, []byte("12345"), []byte("54321"), 1)
	largeMap := append(append([]byte(`{"rows":`), benchLarge1MiB...), '}')
	for _, tc := range []struct {
		name           string
		src, alternate []byte
		typ            reflect.Type
		fresh, encode  bool
	}{
		{"SmallStructFresh", benchSmall, nil, reflect.TypeFor[benchPerson](), true, false},
		{"SmallStructReuse", benchSmall, nil, reflect.TypeFor[benchPerson](), false, true},
		{"EscapedStructReuse", escaped, nil, reflect.TypeFor[benchPerson](), false, true},
		{"SmallMapFresh", benchSmall, nil, reflect.TypeFor[map[string]any](), true, false},
		{"MediumMapReuse", benchMedium, changed, reflect.TypeFor[map[string]any](), false, true},
		{"LargeStructsFresh", benchLarge1MiB, nil, reflect.TypeFor[[]benchLargeRecord](), true, false},
		{"LargeStructsReuse", benchLarge1MiB, nil, reflect.TypeFor[[]benchLargeRecord](), false, true},
		{"LargeMapFresh", largeMap, nil, reflect.TypeFor[map[string]any](), true, false},
		{"LargeMapReuse", largeMap, nil, reflect.TypeFor[map[string]any](), false, true},
		{"LargeMapAlternate", largeMap, bytes.ReplaceAll(largeMap, []byte("alice"), []byte("bruno")), reflect.TypeFor[map[string]any](), false, false},
	} {
		want := reflect.New(tc.typ).Interface()
		if err := stdv2.Unmarshal(tc.src, want); err != nil {
			b.Fatal(err)
		}
		for _, codec := range codecs {
			b.Run("Decode/"+tc.name+"/"+codec.name, func(b *testing.B) {
				dst := reflect.New(tc.typ)
				inputs := [2][]byte{tc.src, tc.alternate}
				if inputs[1] == nil {
					inputs[1] = tc.src
				}
				for _, src := range inputs {
					expected := reflect.New(tc.typ).Interface()
					if err := stdv2.Unmarshal(src, expected); err != nil {
						b.Fatal(err)
					}
					if err := codec.decode(src, dst.Interface()); err != nil {
						b.Fatal(err)
					}
					if !reflect.DeepEqual(dst.Interface(), expected) {
						b.Fatal("decoded value differs from standard library")
					}
				}
				out := dst.Interface()
				target := dst.Elem()
				b.ReportAllocs()
				b.SetBytes(int64(len(tc.src)))
				i := 0
				for b.Loop() {
					if tc.fresh {
						target.SetZero()
					}
					if err := codec.decode(inputs[i&1], out); err != nil {
						b.Fatal(err)
					}
					i++
				}
			})
			if !tc.encode {
				continue
			}
			b.Run("Encode/"+strings.TrimSuffix(tc.name, "Reuse")+"/"+codec.name, func(b *testing.B) {
				value := reflect.ValueOf(want).Elem().Interface()
				buf, err := codec.encode(value)
				if err != nil {
					b.Fatal(err)
				}
				roundTrip := reflect.New(tc.typ).Interface()
				if err := stdv2.Unmarshal(buf, roundTrip); err != nil {
					b.Fatal(err)
				}
				if !reflect.DeepEqual(roundTrip, want) {
					b.Fatal("encoded output changed the value")
				}
				b.ReportAllocs()
				b.SetBytes(int64(len(buf)))
				for b.Loop() {
					if _, err := codec.encode(value); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
