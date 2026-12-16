package apexjson

import (
	"math"
	"strings"
	"testing"
	"unsafe"
)

func TestDecoderTapeGrowth(t *testing.T) {
	d, err := NewDecoderSizeAlign(32<<10, 1024, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Free()
	// The first overflow is on an object key, with the root still open.
	wide := []byte(`{"a":[0],` + strings.Repeat(`"x":1,`, 2500) + `"last":42}`)
	if err := d.Parse(wide); err != nil {
		t.Fatal(err)
	}
	if d.Get("last").Int() != 42 || d.Get("a", "0").Int() != 0 || d.doc.slab.skip(0) != int32(d.doc.slab.n) {
		t.Fatal("lost nodes during growth")
	}
	const depth = 12000
	deep := []byte(strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth))
	if err := d.Parse(deep[:len(deep)-1]); err == nil {
		t.Fatal("accepted incomplete array")
	}
	if err := d.Parse(deep); err != nil {
		t.Fatal(err)
	}
	s := &d.doc.slab
	if s.n != depth+1 || s.skip(0) != depth+1 || uintptr(s.startBase)%32 != 0 {
		t.Fatal("incorrect grown tape")
	}
	arena := s.arena
	if n := testing.AllocsPerRun(20, func() {
		if err := d.Parse(wide); err != nil {
			t.Fatal(err)
		}
	}); n != 0 || s.arena != arena {
		t.Fatalf("tape reuse allocated %v times", n)
	}
}

func TestWordScanLanes(t *testing.T) {
	for offset := 0; offset < 8; offset++ {
		for lane := 0; lane < 8; lane++ {
			for c := 0; c < 256; c++ {
				buf := [24]byte{}
				for i := range buf {
					buf[i] = '5'
				}
				i := offset + lane
				buf[i] = byte(c)
				want := offset + 8
				if c < '0' || c > '9' {
					want = i
				}
				if got := swFindNonDigitInt(buf[:], offset, offset+8); got != want {
					t.Fatalf("digit %x at %d got %d", c, i, got)
				}
				buf[offset+8] = '"'
				want = offset + 8
				if c < 32 || c == '"' || c == '\\' {
					want = i
				}
				got, ascii := swFindStringEventMetaInt(buf[:], offset, offset+9)
				if got != want || ascii != (c < 128) {
					t.Fatalf("string %x at %d got %d %v", c, i, got, ascii)
				}
			}
		}
	}
	if i, ascii := swFindStringEventMetaInt([]byte("abc\"\xffxxx"), 0, 8); i != 3 || !ascii {
		t.Fatal("included bytes after quote")
	}
	var aligned [2]uint64
	b := unsafe.Slice((*byte)(unsafe.Pointer(&aligned[0])), 16)
	copy(b, " !              ")
	if swSkipWS(b, 0, 16) != 1 || swFindByteNot(b, 0, 16, ' ') != 1 {
		t.Fatal("borrow across byte lanes")
	}
}

func TestDynamicReuseChanges(t *testing.T) {
	var m map[string]any
	for _, input := range []string{`{"a":[0,"x",3]}`, `{"a":[-0,"y",4]}`, `{"a":[-0,"z"]}`} {
		if err := Unmarshal([]byte(input), &m); err != nil {
			t.Fatal(err)
		}
	}
	a := m["a"].([]any)
	if len(a) != 2 || !math.Signbit(a[0].(float64)) || a[1] != "z" {
		t.Fatal(a)
	}
	var nums []int
	if err := Unmarshal([]byte("[1,2,3,4,5,6,7,8,9,10]"), &nums); err != nil || len(nums) != 10 || nums[9] != 10 {
		t.Fatal(nums, err)
	}
}
