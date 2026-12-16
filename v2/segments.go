package apexjson

import (
	"errors"
	"math"
	"unsafe"

	"github.com/xDarkicex/memory"
)

// Like LibraVDB's HNSW segmented array, index the directory by high bits
// and the chunk by low bits. The decoder has one owner, so it needs no CAS.
// Only off-heap pointers may be stored in the off-heap directory.
const (
	tapeChunkBits = 16
	tapeChunkSize = 1 << tapeChunkBits
	tapeChunkMask = tapeChunkSize - 1
	tapeChunks    = 1 << (31 - tapeChunkBits) // signed tape indexes
)

type tapeChunk struct {
	meta   [tapeChunkSize]uint16
	starts [tapeChunkSize]uint32
	ends   [tapeChunkSize]uint32
	skips  [tapeChunkSize]int32
}
type tapeDirectory [tapeChunks]*tapeChunk

// Pool metadata is allocated at construction. Group chunks into larger
// mappings to bound that metadata. No slabs are mapped until first growth.
func newTapePool(align uint64) (*memory.Pool, error) {
	const slabBytes = 64 * uint64(unsafe.Sizeof(tapeChunk{}))
	return memory.NewPool(memory.AllocatorConfig{
		SlabSize: slabBytes,
		PoolSize: (tapeChunks/64 + 1) * slabBytes,
	}, align)
}

// advance reuses existing chunks after reset. Cache all four write pointers
// at the boundary so sequential emission needs no directory lookup.
func (s *slab) advance() error {
	if s.arena == nil {
		return errors.New("apexjson: decoder has no active arena")
	}
	if s.n >= math.MaxInt32 {
		return errors.New("apexjson: tape index overflow")
	}
	if s.directory == nil {
		// One-shot documents only need a pool if a later mutation grows the tape.
		if s.pool == nil {
			pool, err := newTapePool(64)
			if err != nil {
				return err
			}
			s.pool = pool
		}
		dir, err := memory.PoolAlloc[tapeDirectory](s.pool)
		if err != nil {
			return err
		}
		s.directory = dir
	}
	slot := &s.directory[(s.n-len(s.meta))>>tapeChunkBits]
	chunk := *slot
	if chunk == nil {
		var err error
		chunk, err = memory.PoolAlloc[tapeChunk](s.pool)
		if err != nil {
			return err
		}
		*slot = chunk
	}
	s.base = s.n
	s.limit = s.n + min(tapeChunkSize, math.MaxInt32-s.n)
	s.metaBase = unsafe.Pointer(&chunk.meta[0])
	s.startBase = unsafe.Pointer(&chunk.starts[0])
	s.endBase = unsafe.Pointer(&chunk.ends[0])
	s.skipBase = unsafe.Pointer(&chunk.skips[0])
	return nil
}

func (s *slab) segment(idx int32) (*tapeChunk, uint32) {
	off := uint32(idx) - uint32(len(s.meta))
	return s.directory[off>>tapeChunkBits], off & tapeChunkMask
}

func (s *slab) free() {
	if s.pool != nil {
		s.pool.Free()
	}
	if s.arena != nil {
		_ = s.arena.Free()
	}
	*s = slab{}
}
