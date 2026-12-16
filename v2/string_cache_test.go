package apexjson

import (
	"encoding/json"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestAppendStringAndEscapeCache(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	var dst [512]byte
	inputs := []string{
		`""`, `"alpha"`, `"東京 café"`, `"\b\f\n\r\t\/\\\""`,
		`"prefix\u00e9\ud83d\ude00后缀"`, `"\ud800X\udc00"`,
		"\"abc\xff\xc0\xafxyz\"", `"` + strings.Repeat(`\u0061`, 50) + `"`,
	}
	for _, input := range inputs {
		var want string
		if err := json.Unmarshal([]byte(input), &want); err != nil {
			t.Fatal(err)
		}
		if err := d.Parse([]byte(input)); err != nil {
			t.Fatal(err)
		}
		v := d.Root()
		if got := v.Str(); got != want {
			t.Fatalf("%q: got %q want %q", input, got, want)
		}
		dst[0] = '!'
		if got := string(v.AppendString(dst[:1])); got != "!"+want {
			t.Fatalf("%q: got %q", input, got)
		}
		d.Reset()
		if len(v.AppendString(dst[:1])) != 1 {
			t.Fatal("stale handle appended")
		}
	}
}

func TestEscapedStringRetention(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	buf := []byte(`{"na\u006de":"cat\n"}`)
	if err := d.Parse(buf); err != nil {
		t.Fatal(err)
	}
	saved := d.Get("name").Str()
	d.Reset()
	copy(buf, []byte(`{"na\u006de":"dog\n"}`))
	if err := d.Parse(buf); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if got := d.Get("name").Str(); got != "dog\n" {
					t.Errorf("read %q", got)
					return
				}
			}
		}()
	}
	wg.Wait()
	d.Free()
	runtime.GC()
	if saved != "cat\n" {
		t.Fatalf("retained string changed to %q", saved)
	}
}

func TestChangingStringNoAlloc(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	const prefix = `{"na\u006de":"`
	src := []byte(prefix + `A\n\u03bb"}`)
	var buf [32]byte
	n := testing.AllocsPerRun(100, func() {
		d.Reset()
		src[len(prefix)] = 'A' + (src[len(prefix)]-'A'+1)%26
		if err := d.Parse(src); err != nil {
			t.Fatal(err)
		}
		out := d.Get("name").AppendString(buf[:0])
		if len(out) != 4 || out[0] != src[len(prefix)] || string(out[1:]) != "\nλ" {
			t.Fatalf("unexpected value %q", out)
		}
	})
	if n != 0 {
		t.Fatalf("got %v allocations", n)
	}
}

func TestScalarCacheOwnership(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	d.doc.initScalarCache()
	c := d.doc.boxes
	if c == nil {
		t.Fatal("no cache")
	}
	var old any
	for _, str := range []string{"one", "two", "one", "two", "one", "two", "", "other", "one"} {
		raw := []byte(str)
		old = c.text(7, raw, tokenStringASCII, old)
		if old != str {
			t.Fatalf("got %v for %q", old, str)
		}
	}
	// Promote an owned copy, overwrite the source and evict both entries.
	buf := []byte("hello")
	old = c.text(7, buf, tokenStringASCII, old)
	saved := c.text(7, []byte("hello"), tokenStringASCII, old)
	copy(buf, "xxxxx")
	for _, txt := range []string{"cat", "dog", "fox"} {
		old = c.text(7, []byte(txt), tokenStringASCII, old)
	}
	if saved != "hello" {
		t.Fatal("cache retained caller memory")
	}
	for _, lit := range []string{"-0", "0", "-0", "123456789012345678", "-123456789012345678", "1.23", "1e4"} {
		want, _ := strconv.ParseFloat(lit, 64)
		f, err := parseFloatBytes([]byte(lit), 64)
		if err != nil {
			t.Fatal(err)
		}
		old = c.number(7, f, old)
		if math.Float64bits(old.(float64)) != math.Float64bits(want) {
			t.Fatalf("wrong bits for %q", lit)
		}
	}
}

func TestBoxedScalarEviction(t *testing.T) {
	d, err := NewDecoder()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	d.doc.initScalarCache()
	var m = make(map[string]any)
	for _, raw := range []string{`"\n"`, `"\t"`, `"\n"`, `"a"`, `"b"`, `"a"`, `"b"`, `0`, `-0`, `0`, `""`, `"\u0000"`, `"\n"`, `"\ud800"`} {
		src := []byte(`{"\u0061":` + raw + `}`)
		if err := d.Parse(src); err != nil {
			t.Fatal(err)
		}
		if _, err := decodeAnyMapReuse(&d.doc, d.root, src, m); err != nil {
			t.Fatal(err)
		}
		var want any
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatal(err)
		}
		if got := m["a"]; got != want {
			t.Fatalf("%s gave %v, want %v", raw, got, want)
		}
	}
}

func TestSmallArenaStringFallback(t *testing.T) {
	d, err := NewDecoderSize(256, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	if err := d.Parse([]byte(`"ok\t"`)); err != nil || d.Root().Str() != "ok\t" {
		t.Fatalf("small arena decode %v", err)
	}
	d.Free()
	if err := d.Parse([]byte("1")); err == nil {
		t.Fatal("allocated new segments after Free")
	}
}
