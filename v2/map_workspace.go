package apexjson

// DecodeMap returns a fresh object using storage owned by d. Fields absent
// from src are removed, including in nested objects. Treat the entire result
// as read-only. It expires on the next DecodeMap, Parse, Reset or Free.
// Keep src unchanged while reading the result. Use Unmarshal for maps that
// must survive decoder reuse. A JSON null returns a nil map.
func (d *Decoder) DecodeMap(src []byte) (map[string]any, error) {
	if err := d.Parse(src); err != nil {
		return nil, err
	}
	kind := d.doc.slab.kind(d.root)
	if kind == nodeNull {
		return nil, nil
	}
	if kind != nodeObject {
		return nil, &ErrTypeMismatch{SrcKind: kind.String(), DstType: "map[string]interface {}"}
	}
	if d.maps == nil {
		d.maps = new(mapWorkspace)
		d.doc.initScalarCache()
		d.maps.boxes = d.doc.boxes
	}
	d.doc.work = d.maps
	d.doc.boxes = d.maps.boxes
	defer func() {
		d.doc.work = nil
		d.doc.boxes = nil
	}()
	return decodeAnyMapReuse(&d.doc, d.root, src, d.maps.object(&d.doc, d.root))
}

// Native map buckets and boxed slice headers must remain GC-visible.
// Rewind in traversal order so shape changes never alias two live rows.
type mapWorkspace struct {
	boxes   *scalarCache
	objects []map[string]any
	arrays  []any
}

func (w *mapWorkspace) reset() {
	if w == nil {
		return
	}
	for _, m := range w.objects {
		clear(m)
	}
	for _, a := range w.arrays {
		if s, ok := a.([]any); ok {
			clear(s)
		}
	}
	w.objects = w.objects[:0]
	w.arrays = w.arrays[:0]
}

func (w *mapWorkspace) object(doc *parsedDoc, idx int32) map[string]any {
	n := len(w.objects)
	if n < cap(w.objects) {
		w.objects = w.objects[:n+1]
		if m := w.objects[n]; m != nil {
			return m
		}
	} else {
		w.objects = append(w.objects, nil)
	}
	m := newDynamicMap(doc, idx)
	w.objects[n] = m
	return m
}

func (w *mapWorkspace) array(doc *parsedDoc, idx int32, src []byte) (any, error) {
	i := len(w.arrays)
	if i < cap(w.arrays) {
		w.arrays = w.arrays[:i+1]
	} else {
		w.arrays = append(w.arrays, nil)
	}
	old, _ := w.arrays[i].([]any)
	out, err := decodeAnySliceReuse(doc, idx, src, old)
	if old == nil || len(old) != len(out) || err != nil {
		w.arrays[i] = out
	}
	return w.arrays[i], err
}
