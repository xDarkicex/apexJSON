package apexjson

import (
	"errors"
	"strconv"
)

// Value is a lazy reference into parsed JSON. It holds the source bytes and a
// pointer to the columnar tape; no node is copied into the Value. A Value can
// be mutated through pointer-receiver Set*/Mutate* methods. The first such
// mutation CoW-clones the borrowed source into the off-heap memory arena.
type Value struct {
	src   []byte
	slab  *slab
	owner *parsedDoc // keeps one-shot mmap storage alive while the Value is live
	idx   int32
	epoch uint64
	found bool
}

func valueAt(doc *parsedDoc, idx int32) Value {
	if doc == nil {
		return Value{}
	}
	return Value{
		src:   doc.src,
		slab:  &doc.slab,
		owner: doc,
		idx:   idx,
		epoch: doc.generation,
		found: true,
	}
}

// Type returns the JSON type of the value.
func (v Value) Type() Type {
	if v.owner != nil && v.epoch != v.owner.generation {
		return TypeNull
	}
	if !v.found || v.slab == nil || v.idx == noNode || int(v.idx) >= v.slab.n {
		return TypeNull
	}
	switch v.slab.kind(v.idx) {
	case nodeObject:
		return TypeObject
	case nodeArray:
		return TypeArray
	case nodeString:
		return TypeString
	case nodeNumber:
		return TypeNumber
	case nodeTrue, nodeFalse:
		return TypeBool
	case nodeNull:
		return TypeNull
	}
	return TypeNull
}

// Type is the set of JSON value kinds.
type Type int

const (
	TypeNull Type = iota
	TypeBool
	TypeNumber
	TypeString
	TypeArray
	TypeObject
)

func (t Type) String() string {
	switch t {
	case TypeNull:
		return "null"
	case TypeBool:
		return "bool"
	case TypeNumber:
		return "number"
	case TypeString:
		return "string"
	case TypeArray:
		return "array"
	case TypeObject:
		return "object"
	}
	return "?"
}

// Exists reports whether the path resolved to a value.
func (v Value) Exists() bool {
	return v.found && (v.owner == nil || v.epoch == v.owner.generation)
}

// Str returns the string value. Returns "" if not a string.
func (v Value) Str() string {
	if v.owner != nil && v.epoch != v.owner.generation {
		return ""
	}
	if !v.found || v.slab == nil || v.idx == noNode || int(v.idx) >= v.slab.n || v.slab.kind(v.idx) != nodeString {
		return ""
	}
	src := v.source()
	flags := v.slab.flag(v.idx)
	start, end := v.slab.start(v.idx), v.slab.end(v.idx)
	raw := src[start:end]
	if !stringNeedsUnescapeFlags(flags, raw) {
		return bytesToString(raw)
	}
	if v.owner != nil {
		return v.owner.escaped.lookup(v.idx, raw)
	}
	return bytesToString(decodeEscaped(raw))
}

// AppendString appends the decoded string to dst. For a missing or
// non-string value it returns dst unchanged. Supply enough capacity for
// the decoded bytes to avoid allocations, including on the first call.
func (v Value) AppendString(dst []byte) []byte {
	if v.Type() != TypeString {
		return dst
	}
	raw := v.source()[v.slab.start(v.idx):v.slab.end(v.idx)]
	if !stringNeedsUnescapeFlags(v.slab.flag(v.idx), raw) {
		return append(dst, raw...)
	}
	return appendUnescaped(dst, raw)
}

// Bytes returns the raw bytes of the value (for strings, no quotes; for
// numbers, the literal; for objects/arrays, the full value; for null and
// bools, their literal).
func (v Value) Bytes() []byte {
	if v.owner != nil && v.epoch != v.owner.generation {
		return nil
	}
	if !v.found || v.slab == nil || v.idx == noNode || int(v.idx) >= v.slab.n {
		return nil
	}
	src := v.source()
	return src[v.slab.start(v.idx):v.slab.end(v.idx)]
}

// RawJSON returns the complete borrowed JSON span for this value. String
// values include their quotes; containers include their delimiters. The
// returned slice aliases the decoder's source and becomes invalid after
// Parse, Reset, Free, or any mutation that reparses the document.
func (v Value) RawJSON() []byte {
	if v.owner != nil && v.epoch != v.owner.generation {
		return nil
	}
	start, end, ok := v.rawSpan()
	if !ok {
		return nil
	}
	return v.source()[start:end]
}

// Int parses the number as int64. Returns 0 on failure.
func (v Value) Int() int64 {
	n, _ := parseIntBytes(v.Bytes(), 64)
	return n
}

// Float parses the number as float64. Returns 0 on failure.
func (v Value) Float() float64 {
	f, _ := parseFloatBytes(v.Bytes(), 64)
	return f
}

// Bool returns the boolean value.
func (v Value) Bool() bool {
	return v.Exists() && v.slab != nil && v.slab.kind(v.idx) == nodeTrue
}

// IsNull reports whether the value is JSON null.
func (v Value) IsNull() bool {
	return v.Exists() && v.slab != nil && v.slab.kind(v.idx) == nodeNull
}

// Array returns the value's elements if it is an array. Otherwise nil.
func (v Value) Array() []Value {
	if v.owner != nil && v.epoch != v.owner.generation {
		return nil
	}
	if !v.found || v.slab == nil || v.idx == noNode || int(v.idx) >= v.slab.n || v.slab.kind(v.idx) != nodeArray {
		return nil
	}
	out := make([]Value, 0, 8)
	for c := firstChild(v.slab, v.idx); c != noNode; {
		out = append(out, valueAt(v.owner, c))
		c = nextChild(v.slab, v.idx, c)
	}
	return out
}

// Map returns the value's fields if it is an object. The map key is the JSON
// key string; the value is a lazy Value for the field.
func (v Value) Map() map[string]Value {
	if v.owner != nil && v.epoch != v.owner.generation {
		return nil
	}
	if !v.found || v.slab == nil || v.idx == noNode || int(v.idx) >= v.slab.n || v.slab.kind(v.idx) != nodeObject {
		return nil
	}
	src := v.source()
	// Preserve independent raw keys while allocating their bytes together.
	s := v.slab
	limit := s.skip(v.idx)
	count, total := 0, 0
	for c := v.idx + 1; c < limit; c = s.skip(c + 1) {
		count++
		total += int(s.end(c) - s.start(c))
	}
	out := make(map[string]Value, count)
	keys := make([]byte, 0, total)
	for c := v.idx + 1; c < limit; c = s.skip(c + 1) {
		start := len(keys)
		keys = append(keys, src[s.start(c):s.end(c)]...)
		out[bytesToString(keys[start:])] = valueAt(v.owner, c+1)
	}
	return out
}

// Get extracts a value at the given path.
func Get(data []byte, path ...string) Value {
	return GetPath(data, path)
}

// GetPath is like Get but takes a pre-built path.
func GetPath(data []byte, path []string) Value {
	doc, err := parse(data)
	if err != nil {
		return Value{}
	}
	return doc.lookup(doc.root, path)
}

// GetMany returns multiple values at the given paths in one parse.
func GetMany(data []byte, paths [][]string) []Value {
	doc, err := parse(data)
	if err != nil {
		return make([]Value, len(paths))
	}
	out := make([]Value, len(paths))
	for i, path := range paths {
		out[i] = doc.lookup(doc.root, path)
	}
	return out
}

func (v Value) get(p string) Value {
	if !v.Exists() || v.owner == nil {
		return Value{}
	}
	return v.owner.lookup(v.idx, []string{p})
}

// Traverse by tape index and construct just the final handle.
func (doc *parsedDoc) lookup(idx int32, path []string) Value {
	for _, p := range path {
		switch doc.slab.kind(idx) {
		case nodeObject:
			idx = objectValueForKey(doc, idx, p)
		case nodeArray:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 {
				return Value{}
			}
			idx = arrayValueAt(doc, idx, i)
		default:
			return Value{}
		}
		if idx == noNode {
			return Value{}
		}
	}
	return valueAt(doc, idx)
}

// ErrPathNotFound is returned when an extraction path doesn't resolve.
var ErrPathNotFound = errors.New("apexjson: path not found")

func GetString(data []byte, path ...string) (string, bool) {
	v := Get(data, path...)
	if !v.Exists() || v.Type() != TypeString {
		return "", false
	}
	return v.Str(), true
}

func GetInt(data []byte, path ...string) (int64, bool) {
	v := Get(data, path...)
	if !v.Exists() || v.Type() != TypeNumber {
		return 0, false
	}
	return v.Int(), true
}

func GetBool(data []byte, path ...string) (bool, bool) {
	v := Get(data, path...)
	if !v.Exists() || v.Type() != TypeBool {
		return false, false
	}
	return v.Bool(), true
}
