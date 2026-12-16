package apexjson

import (
	"hash/maphash"
	"math"
	"math/bits"
	"unicode/utf8"
	"unsafe"

	"github.com/xDarkicex/memory"
)

// Escapes shrink or preserve the raw length. Each malformed UTF-8 byte
// expands to a three-byte replacement rune. Reserve before writing so
// appendUnescaped cannot grow the destination onto the Go heap.
func textCapacity(raw []byte, flags tokenFlags) uint64 {
	n := uint64(len(raw))
	if flags&tokenStringASCII != 0 {
		return n
	}
	for len(raw) > 0 {
		r, width := utf8.DecodeRune(raw)
		if r == utf8.RuneError && width == 1 {
			n += 2
		}
		raw = raw[width:]
	}
	return n
}

// StringIn copies a decoded string into caller-owned storage. It survives
// decoder reuse and input changes. The caller must keep arena live and must
// not reset or free it while any copy of the returned string is in use.
func (v Value) StringIn(arena *memory.Arena) (string, error) {
	if !v.Exists() {
		return "", ErrStaleValue
	}
	if v.Type() != TypeString {
		return "", &ErrTypeMismatch{SrcKind: v.Type().String(), DstType: "string"}
	}
	if arena == nil {
		return "", memory.ErrInvalidSize
	}
	raw := v.Bytes()
	if len(raw) == 0 {
		return "", nil
	}
	flags := v.slab.flag(v.idx)
	size := textCapacity(raw, flags)
	if size > math.MaxInt {
		return "", memory.ErrInvalidSize
	}
	p, err := arena.Alloc(size)
	if err != nil {
		return "", err
	}
	dst := unsafe.Slice((*byte)(p), int(size))
	if stringNeedsUnescapeFlags(flags, raw) {
		dst = appendUnescaped(dst[:0], raw)
	} else {
		copy(dst, raw)
	}
	return bytesToString(dst), nil
}

// ArenaObject indexes an object without constructing a Go map. Its arena
// contains only offsets, decoded key bytes and tape indexes. The document
// reference stays in Go. Use the index only while both the source Value
// and the caller's arena are live.
type ArenaObject struct {
	owner *parsedDoc
	epoch uint64
	table unsafe.Pointer
	mask  uintptr
	keys  []byte
	count int
}

type arenaField struct {
	value      int32
	start, end uint32
}

// Group tags precede the fields in one allocation. A single group only
// reserves as many fields as there are pairs, filled from the lowest lane.
func (m *ArenaObject) field(group, lane uintptr) *arenaField {
	offset := (m.mask+1)*8 + (group*8+lane)*unsafe.Sizeof(arenaField{})
	return (*arenaField)(unsafe.Add(m.table, offset))
}

var objectHashSeed = maphash.MakeSeed()

// MapIn builds an immutable index of the object's immediate fields. Keys
// are decoded and the last duplicate wins. Resetting or freeing arena
// invalidates the index. Returned Values use the original document lifetime.
func (v Value) MapIn(arena *memory.Arena) (ArenaObject, error) {
	return v.buildIndex(arena, nil)
}

// Decoder lookups use the first occurrence and retain the backing storage.
// Public MapIn keeps the last occurrence and uses caller-owned storage.
func (v Value) buildIndex(arena *memory.Arena, scratch *[]byte) (ArenaObject, error) {
	if !v.Exists() {
		return ArenaObject{}, ErrStaleValue
	}
	if v.Type() != TypeObject {
		return ArenaObject{}, &ErrTypeMismatch{SrcKind: v.Type().String(), DstType: "object"}
	}
	if arena == nil {
		return ArenaObject{}, memory.ErrInvalidSize
	}
	s, src := v.slab, v.source()
	end := s.skip(v.idx)
	var pairs int
	var keyBytes uint64
	plain := true
	for c := v.idx + 1; c < end; c = s.skip(c + 1) {
		pairs++
		if s.flag(c)&(tokenStringASCII|tokenStringEscaped) != tokenStringASCII {
			plain = false
		}
	}
	if !plain {
		for c := v.idx + 1; c < end; c = s.skip(c + 1) {
			n := s.view(c)
			keyBytes += textCapacity(src[n.Start:n.End], n.Flags)
		}
	}
	m := ArenaObject{owner: v.owner, epoch: v.epoch}
	if pairs == 0 {
		return m, nil
	}
	// Leave a free slot so unsuccessful searches always terminate.
	groups := uint64(1) << bits.Len64((uint64(pairs)+5)/6-1)
	slots := groups * 8
	if groups == 1 {
		slots = uint64(pairs)
	}
	tableBytes := groups*8 + slots*uint64(unsafe.Sizeof(arenaField{}))
	const pad = unsafe.Alignof(uint64(0)) - 1
	size := tableBytes + keyBytes + uint64(pad)
	if keyBytes > math.MaxUint32 || size > math.MaxInt {
		return ArenaObject{}, memory.ErrInvalidSize
	}
	var base unsafe.Pointer
	if scratch == nil {
		p, err := arena.Alloc(size)
		if err != nil {
			return ArenaObject{}, err
		}
		base = p
	} else {
		// Geometric growth bounds retained storage across parses. Very
		// wide objects fall back to scanning instead of pinning large slabs.
		if size > 1<<20 {
			return ArenaObject{}, memory.ErrArenaExhausted
		}
		if uint64(len(*scratch)) < size {
			n := uint64(1) << bits.Len64(size-1)
			if n <= arena.Remaining()/2 {
				p, err := arena.Alloc(n)
				if err != nil {
					return ArenaObject{}, err
				}
				*scratch = unsafe.Slice((*byte)(p), int(n))
			} else {
				buf, err := s.pool.Allocate(n)
				if err != nil {
					return ArenaObject{}, err
				}
				*scratch = buf
			}
		}
		base = unsafe.Pointer(unsafe.SliceData(*scratch))
	}
	m.table = unsafe.Add(base, (-uintptr(base))&pad)
	m.mask = uintptr(groups - 1)
	clear(unsafe.Slice((*uint64)(m.table), int(groups)))
	// Borrow the source for plain ASCII keys. Otherwise keep all decoded
	// keys in one contiguous arena region so each field uses two offsets.
	m.keys = src
	if !plain {
		m.keys = unsafe.Slice((*byte)(unsafe.Add(m.table, uintptr(tableBytes))), int(keyBytes))[:0]
	}
	for c := v.idx + 1; c < end; c = s.skip(c + 1) {
		start, stop := s.start(c), s.end(c)
		if !plain {
			raw := src[start:stop]
			start = uint32(len(m.keys))
			if stringNeedsUnescapeFlags(s.flag(c), raw) {
				m.keys = appendUnescaped(m.keys, raw)
			} else {
				m.keys = append(m.keys, raw...)
			}
			stop = uint32(len(m.keys))
		}
		before := m.count
		slot := m.find(bytesToString(m.keys[start:stop]), true)
		if scratch != nil && before == m.count {
			continue
		}
		*slot = arenaField{value: c + 1, start: start, end: stop}
	}
	return m, nil
}

func (m *ArenaObject) find(key string, insert bool) *arenaField {
	const high = uint64(0x8080808080808080)
	const low = ^high
	var h, tag uint64
	if m.mask == 0 {
		// A single group needs no bucket hash. Compare full keys on
		// fingerprint collisions, bounded by the six-entry load limit.
		tag = 128
		if len(key) > 0 {
			tag |= (uint64(key[0])*31 + uint64(key[len(key)-1]) + uint64(len(key))*7) & 127
		}
	} else {
		h = maphash.String(objectHashSeed, key)
		tag = h>>57 | 0x80
	}
	for i := uintptr(h); ; i++ {
		group := i & m.mask
		word := (*uint64)(unsafe.Add(m.table, group*8))
		tags := *word
		// Exact zero-byte mask. Masking before addition prevents carries
		// between lanes, including when adjacent tags differ by one.
		x := tags ^ (tag * 0x0101010101010101)
		for hits := ^(((x & low) + low) | x | low); hits != 0; hits &= hits - 1 {
			f := m.field(group, uintptr(bits.TrailingZeros64(hits)>>3))
			if string(m.keys[f.start:f.end]) == key {
				return f
			}
		}
		if empty := high &^ tags; empty != 0 {
			if !insert {
				return nil
			}
			idx := bits.TrailingZeros64(empty) >> 3
			*word = tags | tag<<(idx*8)
			m.count++
			return m.field(group, uintptr(idx))
		}
	}
}

// Get returns a missing Value for absent fields or an invalidated document.
func (m ArenaObject) Get(key string) Value {
	if m.table == nil || m.owner.generation != m.epoch {
		return Value{}
	}
	slot := m.find(key, false)
	if slot == nil {
		return Value{}
	}
	return valueAt(m.owner, slot.value)
}

// Len returns the number of distinct fields in the live object.
func (m ArenaObject) Len() int {
	if m.owner == nil || m.owner.generation != m.epoch {
		return 0
	}
	return m.count
}
