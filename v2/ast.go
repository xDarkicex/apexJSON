package apexjson

import (
	"math"
	"unsafe"

	"github.com/xDarkicex/memory"
)

// Node kinds — JSON has exactly six value kinds plus the invalid sentinel.
const (
	nodeInvalid nodeKind = iota
	nodeObject
	nodeArray
	nodeString
	nodeNumber
	nodeTrue
	nodeFalse
	nodeNull
)

type nodeKind uint8

func (k nodeKind) String() string {
	switch k {
	case nodeObject:
		return "object"
	case nodeArray:
		return "array"
	case nodeString:
		return "string"
	case nodeNumber:
		return "number"
	case nodeTrue:
		return "true"
	case nodeFalse:
		return "false"
	case nodeNull:
		return "null"
	}
	return "invalid"
}

// nodeView is a temporary scalar view used by reflection-heavy decode error
// and dispatch branches. It is never stored in the tape.
type nodeView struct {
	Kind  nodeKind
	Flags tokenFlags
	Start uint32
	End   uint32
	Skip  int32
}

const noNode = int32(-1)

// nodeSize is the raw byte cost of one logical entry across the four columns.
// Callers may use it to size an arena; allocNodeColumns adds each column's
// alignment slack separately.
var nodeSize = int(unsafe.Sizeof(uint16(0)) + unsafe.Sizeof(uint32(0)) +
	unsafe.Sizeof(uint32(0)) + unsafe.Sizeof(int32(0)))

// nodeColumns is the physical tape layout. Each column is a dense typed
// array, which lets scans that need one field avoid loading the other fields.
// kind and flags share one uint16 metadata column because both are byte-sized
// attributes of the same node. The slices point into memory.Arena storage.
type nodeColumns struct {
	meta   []uint16
	starts []uint32
	ends   []uint32
	skips  []int32
}

// slab is the AST storage. It is a true structure-of-arrays tape: there is no
// []node backing array and no per-node pointer. n is kept separately so an
// arena-backed column can retain its full capacity without exposing stale
// entries as part of the current document.
type slab struct {
	nodeColumns
	n           int
	arena       *memory.Arena
	base, limit int // global index range of the active write segment
	pool        *memory.Pool
	directory   *tapeDirectory
	metaBase    unsafe.Pointer
	startBase   unsafe.Pointer
	endBase     unsafe.Pointer
	skipBase    unsafe.Pointer
}

func (s *slab) reset() {
	s.n = 0
	if s.base != 0 {
		s.useInitialColumns()
	}
}

func (s *slab) useInitialColumns() {
	s.base, s.limit = 0, len(s.meta)
	s.metaBase = unsafe.Pointer(&s.meta[0])
	s.startBase = unsafe.Pointer(&s.starts[0])
	s.endBase = unsafe.Pointer(&s.ends[0])
	s.skipBase = unsafe.Pointer(&s.skips[0])
}

func (s *slab) len() int { return s.n }

func (s *slab) metadata(idx int32) uint16 {
	if uint(idx) < uint(len(s.meta)) {
		return s.meta[idx]
	}
	c, i := s.segment(idx)
	return c.meta[i]
}
func (s *slab) kind(idx int32) nodeKind   { return nodeKind(s.metadata(idx) & 0xff) }
func (s *slab) flag(idx int32) tokenFlags { return tokenFlags(s.metadata(idx) >> 8) }
func (s *slab) setMetadata(idx int32, meta uint16) {
	if uint(idx) < uint(len(s.meta)) {
		s.meta[idx] = meta
		return
	}
	c, i := s.segment(idx)
	c.meta[i] = meta
}
func (s *slab) start(idx int32) uint32 {
	if uint(idx) < uint(len(s.starts)) {
		return s.starts[idx]
	}
	c, i := s.segment(idx)
	return c.starts[i]
}
func (s *slab) end(idx int32) uint32 {
	if uint(idx) < uint(len(s.ends)) {
		return s.ends[idx]
	}
	c, i := s.segment(idx)
	return c.ends[i]
}
func (s *slab) skip(idx int32) int32 {
	if uint(idx) < uint(len(s.skips)) {
		return s.skips[idx]
	}
	c, i := s.segment(idx)
	return c.skips[i]
}
func (s *slab) view(idx int32) nodeView {
	if uint(idx) < uint(len(s.meta)) {
		m := s.meta[idx]
		return nodeView{nodeKind(m & 0xff), tokenFlags(m >> 8), s.starts[idx], s.ends[idx], s.skips[idx]}
	}
	c, i := s.segment(idx)
	m := c.meta[i]
	return nodeView{nodeKind(m & 0xff), tokenFlags(m >> 8), c.starts[i], c.ends[i], c.skips[i]}
}

func (s *slab) newLeaf(kind nodeKind, start, end uint32) int32 {
	return s.appendFixedNode(kind, 0, start, end)
}

func (s *slab) newLeafFlags(kind nodeKind, start, end uint32, flags tokenFlags) int32 {
	return s.appendFixedNode(kind, flags, start, end)
}

func (s *slab) openContainer(kind nodeKind, start uint32) int32 {
	return s.appendFixedNode(kind, 0, start, start)
}

func (s *slab) closeContainer(idx int32, end uint32) {
	if uint(idx) < uint(len(s.meta)) {
		s.ends[idx], s.skips[idx] = end, int32(s.n)
		return
	}
	c, i := s.segment(idx)
	c.ends[i], c.skips[i] = end, int32(s.n)
}

// parseValue and parseObject must reserve space before every value and key.
// The active column pointers cover [base, limit), including on reuse.
func (s *slab) appendFixedNode(kind nodeKind, flags tokenFlags, start, end uint32) int32 {
	i := s.n
	off := uintptr(i - s.base)
	*(*uint16)(unsafe.Add(s.metaBase, off<<1)) =
		uint16(kind) | uint16(flags)<<8
	*(*uint32)(unsafe.Add(s.startBase, off<<2)) = start
	*(*uint32)(unsafe.Add(s.endBase, off<<2)) = end
	*(*int32)(unsafe.Add(s.skipBase, off<<2)) = int32(i + 1)
	s.n = i + 1
	return int32(i)
}

// initArena allocates each tape column from the supplied off-heap arena.
// Allocating columns independently preserves the SoA layout and gives each
// column its natural typed access without unsafe field-offset arithmetic.
func (s *slab) initArena(arena *memory.Arena, capacity int) error {
	if capacity <= 0 || capacity > math.MaxInt32 {
		return memory.ErrInvalidSize
	}
	cols, err := allocNodeColumns(arena, capacity)
	if err != nil {
		return err
	}
	s.nodeColumns = cols
	s.n = 0
	s.arena = arena
	s.useInitialColumns()
	return nil
}

func allocNodeColumns(arena *memory.Arena, capacity int) (nodeColumns, error) {
	var cols nodeColumns
	var err error
	alloc := func(size uintptr) (unsafe.Pointer, error) {
		return arena.Alloc(uint64(size) * uint64(capacity))
	}
	ptr, err := alloc(unsafe.Sizeof(uint16(0)))
	if err != nil {
		return cols, err
	}
	cols.meta = unsafe.Slice((*uint16)(ptr), capacity)
	ptr, err = alloc(unsafe.Sizeof(uint32(0)))
	if err != nil {
		return nodeColumns{}, err
	}
	cols.starts = unsafe.Slice((*uint32)(ptr), capacity)
	ptr, err = alloc(unsafe.Sizeof(uint32(0)))
	if err != nil {
		return nodeColumns{}, err
	}
	cols.ends = unsafe.Slice((*uint32)(ptr), capacity)
	ptr, err = alloc(unsafe.Sizeof(int32(0)))
	if err != nil {
		return nodeColumns{}, err
	}
	cols.skips = unsafe.Slice((*int32)(ptr), capacity)
	return cols, nil
}

// parsedDoc is one parsed JSON document. Its tape columns are always
// arena-backed. One-shot documents own their arena until the last returned
// Value is unreachable; Decoder documents reuse their caller-owned arena.
type parsedDoc struct {
	escaped *escapedStrings
	boxes   *scalarCache
	work    *mapWorkspace
	slab    slab
	src     []byte
	root    int32

	// generation invalidates Value handles after a reparse. The source is
	// borrowed until the first mutation, then moved into ownedSource. Keeping
	// the source arena separate from the tape arena is important: Decoder.Parse
	// resets the tape arena on every document, while a mutated source must stay
	// alive until the next parse or Free.
	generation       uint64
	ownedSource      *memory.Arena
	ownedSourceCap   int
	sourceScratch    *memory.Arena
	sourceScratchCap int
	depth            int // parser bookkeeping retained for parser compatibility
}

func (d *parsedDoc) releaseOwnedSource() {
	if d == nil || d.ownedSource == nil {
		return
	}
	if d.sourceScratch != nil && d.sourceScratch != d.ownedSource {
		_ = d.sourceScratch.Free()
	}
	d.sourceScratch = d.ownedSource
	d.sourceScratchCap = d.ownedSourceCap
	d.ownedSource = nil
	d.ownedSourceCap = 0
}
