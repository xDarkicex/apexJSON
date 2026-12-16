package apexjson

import (
	"math"
	"sync"
	"unsafe"

	"github.com/xDarkicex/memory"
)

// Only keep owned immutable results. A database reader may overwrite its
// input or return the decoder to a pool immediately after using the value.
// A raw key is copied inline so it never pins the rest of the document.
const shortText = 64

type textKey struct {
	bytes [shortText]byte
	size  uint8
}

func (k *textKey) matches(raw []byte) bool {
	return int(k.size) == len(raw) && string(k.bytes[:k.size]) == string(raw)
}

func (k *textKey) set(raw []byte) {
	k.size = uint8(copy(k.bytes[:], raw))
}

// Concurrent readers of the same parsed value can share decoded escapes.
// Clean text never enters the cache or takes the lock.
type escapedStrings struct {
	mu     sync.Mutex
	keys   *[16]textKey
	values [16]string
}

// Put pointer-free lookup keys in unused tape arena space. Keep strings
// and interfaces visible to Go so eviction never invalidates a result.
// Tiny custom arenas can still decode without the optional cache.
func (d *parsedDoc) initEscapedStrings() {
	if keys, err := memory.ArenaAlloc[[16]textKey](d.slab.arena); err == nil {
		d.escaped = &escapedStrings{keys: keys}
	}
}

func (c *escapedStrings) lookup(idx int32, raw []byte) string {
	if c == nil || len(raw) > shortText {
		return bytesToString(decodeEscaped(raw))
	}
	c.mu.Lock()
	i := idx & 15
	if !c.keys[i].matches(raw) {
		c.keys[i].set(raw)
		c.values[i] = bytesToString(decodeEscaped(raw))
	}
	text := c.values[i]
	c.mu.Unlock()
	return text
}

// Materializing a scalar into any normally allocates a box. Repeated rows
// tend to put the same few values at the same tape indexes. Keep a bounded
// history only on pooled Unmarshal decoders. Never mutate a published box.
type scalarKeys struct {
	raw  [2]textKey
	next uint8
}
type scalarCache struct {
	result resultBlocks
	keys   *[64]scalarKeys
	values [64][2]any
}

func (d *parsedDoc) initScalarCache() {
	if keys, err := memory.ArenaAlloc[[64]scalarKeys](d.slab.arena); err == nil {
		d.boxes = &scalarCache{keys: keys}
	}
}

func (cache *scalarCache) text(idx int32, raw []byte, flags tokenFlags, old any) any {
	prev, reuse := old.(string)
	escaped := stringNeedsUnescapeFlags(flags, raw)
	if !reuse && cache != nil && cache.result.enabled {
		return cache.result.text(raw, escaped)
	}
	if !escaped {
		if reuse && len(prev) == len(raw) && unsafe.StringData(prev) == unsafe.SliceData(raw) {
			return old
		}
		if len(raw) > shortText || cache == nil {
			return bytesToString(raw)
		}
	} else if len(raw) > shortText || cache == nil {
		return bytesToString(decodeEscaped(raw))
	}
	// Across large arrays the tape index wraps repeatedly. Group repeated
	// text by content instead. Full key comparison resolves collisions.
	if cache.result.enabled && len(raw) > 0 {
		idx = int32(textBucket(raw))
	}
	slot := &cache.keys[idx&63]
	values := &cache.values[idx&63]
	for i := range slot.raw {
		if slot.raw[i].matches(raw) {
			if _, ok := values[i].(string); ok {
				return values[i]
			}
			// A second occurrence justifies owning a copy of a clean string.
			values[i] = string(raw)
			return values[i]
		}
	}
	i := slot.next
	slot.next ^= 1
	slot.raw[i].set(raw)
	if escaped {
		values[i] = bytesToString(decodeEscaped(raw))
		return values[i]
	}
	values[i] = nil
	return bytesToString(raw)
}

func (cache *scalarCache) number(idx int32, f float64, old any) any {
	bits := math.Float64bits(f)
	prev, reuse := old.(float64)
	if reuse && math.Float64bits(prev) == bits {
		return old
	}
	if cache == nil {
		return f
	}
	if cache.result.enabled {
		return cache.result.number(f)
	}
	// When the destination has its own box, retain its previous value for
	// alternating rows. Fresh maps can reuse the last immutable number too.
	values := &cache.values[idx&63]
	prior := values[0]
	if reuse {
		values[0] = old
		cache.keys[idx&63].raw[0].size = 0
	}
	if x, ok := prior.(float64); ok && math.Float64bits(x) == bits {
		return prior
	}
	if reuse {
		return f
	}
	values[0] = f
	cache.keys[idx&63].raw[0].size = 0
	return values[0]
}
