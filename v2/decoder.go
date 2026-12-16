package apexjson

import (
	"github.com/xDarkicex/memory"
)

// Decoder parses JSON documents and exposes their AST.
//
// A Decoder owns an initial memory.Arena and a memory.Pool for off-heap
// tape segments. Reset retains all segments for reuse.
//
// The default arena is 64-byte aligned, suitable for SIMD scans on the tape columns.
// JSON node data lives in two places: the columnar tape (off-heap, arena) and
// the source bytes (caller-owned, passed in).
//
// Construction:
//
//	dec, err := apexjson.NewDecoder()
//	defer dec.Free()
//
// Repeated parses:
//
//	if err := dec.Parse(data); err != nil { ... }
//	v := dec.Get("users", "0", "name")
//	fmt.Println(v.Str())
//
// Decoders are NOT safe for concurrent use (the arena is
// single-producer). Use one Decoder per goroutine.
type Decoder struct {
	index        ArenaObject
	indexScratch []byte
	wideScans    uint8
	maps         *mapWorkspace
	doc          parsedDoc
	src          []byte
	root         int32
	err          error
}

// NewDecoder returns a Decoder with a 256KB off-heap arena backing an initial
// 4096 AST nodes. The tape grows on demand. Adjust with NewDecoderSize for larger
// or smaller workloads.
func NewDecoder() (*Decoder, error) {
	return NewDecoderSize(decoderDefaultArenaSize, decoderDefaultNodeCap)
}

// NewDecoderSize returns a Decoder with initial arena and node
// capacities. arenaSize is the off-heap memory pool size in bytes;
// nodeCap is the initial tape capacity. Growth retains additional chunks
// for subsequent parses until Free.
func NewDecoderSize(arenaSize uint64, nodeCap int) (*Decoder, error) {
	return NewDecoderSizeAlign(arenaSize, nodeCap, 64)
}

// NewDecoderSizeAlign is NewDecoderSize with a custom alignment.
func NewDecoderSizeAlign(arenaSize uint64, nodeCap int, align uint64) (*Decoder, error) {
	arena, err := memory.NewArena(arenaSize, align)
	if err != nil {
		return nil, err
	}
	d := &Decoder{}
	if err := d.doc.slab.initArena(arena, nodeCap); err != nil {
		_ = arena.Free()
		return nil, err
	}
	d.doc.slab.pool, err = newTapePool(align)
	if err != nil {
		d.doc.slab.free()
		return nil, err
	}
	d.doc.initEscapedStrings()
	return d, nil
}

const (
	decoderDefaultArenaSize = 256 * 1024 // 256KB arena
	decoderDefaultNodeCap   = 4096
)

// Parse decodes src into the Decoder's arena-backed AST. On success,
// the AST is accessible via Root and Get. On failure, Err returns the
// cause.
//
// Parse resets the arena — any Value returned from a previous Parse
// becomes invalid after the next Parse. Hold Values only across calls
// that don't re-parse.
func (d *Decoder) Parse(src []byte) error {
	d.err = nil
	d.index = ArenaObject{}
	d.wideScans = 0
	d.maps.reset()
	d.doc.releaseOwnedSource()
	d.doc.generation++
	d.src = src
	d.root = noNode

	// The columns and cache keys live for the decoder's entire lifetime.
	// Rewind only the writer. Each emitted node overwrites all its fields.
	d.doc.slab.reset()
	d.doc.src = src

	var p fusedParser
	p.reset(&d.doc, src)
	idx, ok := p.parseDocument()
	if !ok {
		if p.err != nil {
			d.err = p.err
		} else {
			d.err = &SyntaxError{Msg: "parse failed"}
		}
		return d.err
	}
	d.root = idx
	d.doc.root = idx
	return nil
}

// Reset invalidates all Values produced by the decoder, releases any
// mutation-owned source buffer, and rewinds the tape writer
// without parsing a sentinel document. The Decoder remains usable for a
// subsequent Parse call.
//
// Reset is intended for callers that pool decoders. It performs no heap
// allocation and does not release the decoder's arena.
func (d *Decoder) Reset() {
	if d == nil {
		return
	}
	d.doc.generation++
	d.doc.root = noNode
	d.root = noNode
	d.err = nil
	d.index = ArenaObject{}
	d.wideScans = 0
	d.maps.reset()
	d.doc.releaseOwnedSource()
	d.src = nil
	d.doc.src = nil
	if d.doc.slab.arena != nil {
		d.doc.slab.reset()
	}
}

// Free releases the arena and all pooled tape segments. After Free, the Decoder is
// unusable.
func (d *Decoder) Free() {
	d.maps = nil
	d.index = ArenaObject{}
	d.indexScratch = nil
	d.doc.generation++
	d.doc.root = noNode
	d.root = noNode
	d.doc.slab.reset()
	d.doc.releaseOwnedSource()
	if d.doc.sourceScratch != nil {
		d.doc.sourceScratch.Free()
		d.doc.sourceScratch = nil
		d.doc.sourceScratchCap = 0
	}
	d.doc.slab.free()
	d.doc.escaped = nil
	d.doc.boxes = nil
	d.src = nil
	d.doc.src = nil
}

// Err returns the first error from the most recent Parse.
func (d *Decoder) Err() error { return d.err }

// Root returns the root value of the most recent successful Parse, or
// a zero Value on failure.
func (d *Decoder) Root() Value {
	if d.err != nil || d.root == noNode {
		return Value{}
	}
	return valueAt(&d.doc, d.root)
}

// Get follows object keys and array indexes without materializing the tree.
func (d *Decoder) Get(path ...string) Value { return d.GetPath(path) }

// GetPath is like Get but takes a pre-built path.
func (d *Decoder) GetPath(path []string) Value {
	if d.err != nil || d.root == noNode {
		return Value{}
	}
	// Repeated lookups in wide objects justify building a fingerprint
	// index. Keep the first few queries and small objects on the scanner.
	if len(path) == 0 || d.doc.slab.n < 33 || d.doc.slab.kind(d.root) != nodeObject {
		return d.doc.lookup(d.root, path)
	}
	if d.index.table != nil && d.index.epoch != d.doc.generation {
		d.index = ArenaObject{}
		d.wideScans = 0
	}
	if d.index.table != nil {
		v := d.index.Get(path[0])
		if !v.found || len(path) == 1 {
			return v
		}
		return d.doc.lookup(v.idx, path[1:])
	}
	idx := objectValueForKey(&d.doc, d.root, path[0])
	if d.wideScans < 8 && (idx == noNode || idx-d.root >= 32) {
		d.wideScans++
		if d.wideScans == 8 {
			d.index, _ = d.Root().buildIndex(d.doc.slab.arena, &d.indexScratch)
		}
	}
	if idx == noNode {
		return Value{}
	}
	return d.doc.lookup(idx, path[1:])
}
