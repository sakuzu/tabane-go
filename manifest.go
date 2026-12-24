// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"sort"

	"github.com/sakuzu/tabane-go/value"
)

// The magic of the content of a manifest, TBNM.
var manifestMagic = []byte("TBNM")

// Interval is the smallest and the largest value of a dimension.
type Interval struct{ Min, Max float64 }

// KeyRange is the parents of the rows of a block, in the order of the rows, each once, and the keys of
// its first and its last row.
type KeyRange struct {
	Parents     []string
	First, Last string
}

// IDRange is what an entry says of the ids of an origin in its block: the smallest and the largest
// of their numbers, and how many there are. A number outside it is not in the block; a number
// inside it may be, and the runs of the pages (Page.IDs) say whether it is.
type IDRange struct {
	Origin      string
	First, Last uint64
	Count       uint64
}

// ManifestEntry is the entry of a block in a manifest (SPEC.md, section 7).
type ManifestEntry struct {
	// Digest is the digest of the block, RowCount its number of rows and ContentBytes the length of
	// its content
	Digest       string
	RowCount     int
	ContentBytes int
	// Dimensions are those of its pages together (XY, which the manifest does not write, when
	// empty)
	Dimensions Dimensions
	// Extent holds an interval per dimension (nil for a dimension without a value) over the points of
	// its rows that hold no value of the named column; nil when none of those rows has a point
	Extent []*Interval
	// Extents holds the extent of the points of the rows that hold each value of the named column, in
	// the order of their first row (nil when no row holds one)
	Extents []ValueExtent
	// IDs holds a range per origin of its numbered ids, in the order of the origins
	IDs      []IDRange
	KeyRange KeyRange
}

// ValueExtent is the extent of the points of the rows that hold one value of the named column (with a
// key, the value of the key).
type ValueExtent struct {
	Value  value.Value
	Extent []*Interval
}

// NamedColumn is the column whose values each get an extent of their own in an entry: a value column,
// and optionally a key of the objects it holds (SPEC.md, section 7). A row holds a value of it when
// it holds a value in the column (null included), or, with a key, when its value is an object that
// holds the key, and the value is that of the key.
type NamedColumn struct {
	Name string
	// Key is the key of the objects (nil for the value itself)
	Key *string
}

// Manifest is a manifest of the partition order.
type Manifest struct {
	// CoordinateSystem is the name of the system of x and y of the points of every block
	CoordinateSystem string
	Blocks           []ManifestEntry
	// Extra holds the values the user of the format keeps with the manifest (nil for none)
	Extra map[string]value.Value
}

// boxOf is a box being made.
type boxOf struct {
	box []*Interval
	any bool
}

func (b *boxOf) result() []*Interval {
	if !b.any {
		return nil
	}
	return b.box
}

// ManifestEntryOf returns the entry of a block, read from its content. The values of the named column
// each get an extent of their own; without one (nil), every row is in Extent.
func ManifestEntryOf(content []byte, named *NamedColumn) (*ManifestEntry, error) {
	spans, err := ReadBlockHead(content)
	if err != nil {
		return nil, err
	}
	e := &ManifestEntry{Digest: DigestOf(content), ContentBytes: len(content), Dimensions: XY}
	pages := make([]*Page, len(spans))
	ranges := map[string]*IDRange{}
	for k, s := range spans {
		g, err := readPage(content[s.Start:s.End], "", false)
		if err != nil {
			return nil, err
		}
		if g.Length != s.Rows {
			return nil, formatError("a page of other rows than the head says")
		}
		pages[k] = g
		e.RowCount += g.Length
		for _, run := range g.IDs {
			if run.Text != "" {
				continue
			}
			last := run.First + run.Count - 1
			r := ranges[run.Origin]
			if r == nil {
				ranges[run.Origin] = &IDRange{run.Origin, run.First, last, run.Count}
				continue
			}
			r.First = min(r.First, run.First)
			r.Last = max(r.Last, last)
			r.Count += run.Count
		}
		for _, c := range g.Columns {
			if c.Type == ShapeColumn {
				e.Dimensions = e.Dimensions.union(c.Dimensions)
			}
		}
	}
	parents, err := parentsOfPages(pages)
	if err != nil {
		return nil, err
	}
	places := pages[len(pages)-1].Places
	last := &places[len(places)-1]
	e.KeyRange = KeyRange{parents, pages[0].Places[0].Key(0), last.Key(last.Rows - 1)}
	stride := e.Dimensions.Stride()
	plain := &boxOf{box: make([]*Interval, stride)}
	var values []value.Value
	var boxes []*boxOf
	index := map[string]int{}
	for _, g := range pages {
		groups, err := groupsOf(g, named, index, &values)
		if err != nil {
			return nil, err
		}
		for len(boxes) < len(values) {
			boxes = append(boxes, &boxOf{box: make([]*Interval, stride)})
		}
		for _, c := range g.Columns {
			if c.Type != ShapeColumn {
				continue
			}
			places := c.Dimensions.placesIn(e.Dimensions)
			cs := c.Dimensions.Stride()
			for r, f := range c.FormIndex {
				if f < 0 {
					continue
				}
				form := &c.Forms[f]
				from, to := c.FormRow[r], c.FormRow[r]+1
				for _, l := range form.Offsets {
					from, to = l[from], l[to]
				}
				if from == to {
					continue
				}
				b := plain
				if group := groups.of(r); group >= 0 {
					b = boxes[group]
				}
				b.any = true
				for v := from; v < to; v++ {
					for d := 0; d < cs; d++ {
						addToBox(b.box, form.Points[v*cs+d], places[d])
					}
				}
			}
		}
	}
	e.Extent = plain.result()
	for k, v := range values {
		e.Extents = append(e.Extents, ValueExtent{v, boxes[k].result()})
	}
	for _, r := range ranges {
		e.IDs = append(e.IDs, *r)
	}
	sort.Slice(e.IDs, func(i, j int) bool { return e.IDs[i].Origin < e.IDs[j].Origin })
	return e, nil
}

// rowGroups is the group of each row of a page by the value it holds of the named column.
type rowGroups struct {
	// ofValue holds the group of each value of the column (-1 for none), nil when the page has no
	// such column, and index the value of each row, as Column.ValueIndex
	ofValue, index []int
}

// of returns the group of a row (-1 for none).
func (g rowGroups) of(row int) int {
	if g.ofValue == nil {
		return -1
	}
	v := 0
	if g.index != nil {
		v = g.index[row]
	}
	if v < 0 {
		return -1
	}
	return g.ofValue[v]
}

// groupsOf returns the group of each row of a page by the value it holds of the named column,
// numbering the values not seen before in values.
func groupsOf(g *Page, named *NamedColumn, index map[string]int, values *[]value.Value) (rowGroups, error) {
	if named == nil {
		return rowGroups{}, nil
	}
	for _, c := range g.Columns {
		if c.Name != named.Name {
			continue
		}
		if c.Type != ValueColumn {
			return rowGroups{}, inputError("the named column %s is a %s column", named.Name, c.Type)
		}
		ofValue := make([]int, len(c.Values))
		for v, b := range c.Values {
			ofValue[v] = -1
			x, err := value.Decode(b)
			if err != nil {
				return rowGroups{}, formatError("a value: %v", err)
			}
			if named.Key != nil {
				o, ok := x.(map[string]value.Value)
				if !ok {
					continue
				}
				if x, ok = o[*named.Key]; !ok {
					continue
				}
			}
			key, err := value.Encode(x)
			if err != nil {
				return rowGroups{}, formatError("a value: %v", err)
			}
			group, ok := index[string(key)]
			if !ok {
				group = len(*values)
				*values = append(*values, x)
				index[string(key)] = group
			}
			ofValue[v] = group
		}
		return rowGroups{ofValue, c.ValueIndex}, nil
	}
	return rowGroups{}, nil
}

// addToBox widens dimension d of a box by a value, NaN left out.
func addToBox(box []*Interval, v float64, d int) {
	if math.IsNaN(v) {
		return
	}
	switch iv := box[d]; {
	case iv == nil:
		box[d] = &Interval{v, v}
	case v < iv.Min:
		iv.Min = v
	case v > iv.Max:
		iv.Max = v
	}
}

func boxValue(box []*Interval) value.Value {
	if box == nil {
		return nil
	}
	pairs := make([]value.Value, len(box))
	for d, iv := range box {
		if iv != nil {
			pairs[d] = []value.Value{iv.Min, iv.Max}
		}
	}
	return pairs
}

func (e *ManifestEntry) value() value.Value {
	ids := make([]value.Value, len(e.IDs))
	for k, r := range e.IDs {
		ids[k] = []value.Value{r.Origin, float64(r.First), float64(r.Last), float64(r.Count)}
	}
	parents := make([]value.Value, len(e.KeyRange.Parents))
	for k, p := range e.KeyRange.Parents {
		parents[k] = p
	}
	out := map[string]value.Value{
		"digest":       e.Digest,
		"rowCount":     float64(e.RowCount),
		"contentBytes": float64(e.ContentBytes),
		"extent":       boxValue(e.Extent),
		"ids":          ids,
		"keyRange":     map[string]value.Value{"parents": parents, "first": e.KeyRange.First, "last": e.KeyRange.Last},
	}
	if e.Dimensions != "" && e.Dimensions != XY {
		out["dimensions"] = string(e.Dimensions)
	}
	if e.Extents != nil {
		items := make([]value.Value, len(e.Extents))
		for k, x := range e.Extents {
			items[k] = map[string]value.Value{"value": x.Value, "extent": boxValue(x.Extent)}
		}
		out["extents"] = items
	}
	return out
}

// WriteManifest returns the content of a manifest.
func WriteManifest(m *Manifest) ([]byte, error) {
	blocks := make([]value.Value, len(m.Blocks))
	for k := range m.Blocks {
		blocks[k] = m.Blocks[k].value()
	}
	v := map[string]value.Value{
		"tabane":           float64(Version),
		"coordinateSystem": map[string]value.Value{"system": m.CoordinateSystem},
		"partition":        map[string]value.Value{"type": "order"},
		"blocks":           blocks,
	}
	if m.Extra != nil {
		v["extra"] = m.Extra
	}
	b, err := value.Encode(v)
	if err != nil {
		return nil, inputError("a manifest: %v", err)
	}
	return append(append([]byte(nil), manifestMagic...), b...), nil
}

func count(v value.Value) (int, bool) {
	f, ok := v.(float64)
	if !ok || !value.IsSafeInteger(f) || f < 0 {
		return 0, false
	}
	return int(f), true
}

// objectOf returns an object of the members required and of no member but those and optional:
// false when it is no object or lacks a member, an error for a member the specification does not name.
func objectOf(v value.Value, required []string, optional ...string) (map[string]value.Value, bool, error) {
	o, ok := v.(map[string]value.Value)
	if !ok {
		return nil, false, nil
	}
	for _, k := range required {
		if _, has := o[k]; !has {
			return nil, false, nil
		}
	}
	for k := range o {
		if !slices.Contains(required, k) && !slices.Contains(optional, k) {
			return nil, false, formatError("a manifest of a member the specification does not name: %s", k)
		}
	}
	return o, true, nil
}

// parentsOfValue reads the parents of the rows of a block: one or more ids, each once.
func parentsOfValue(v value.Value) ([]string, bool) {
	list, ok := v.([]value.Value)
	if !ok || len(list) == 0 {
		return nil, false
	}
	out := make([]string, len(list))
	seen := map[string]bool{}
	for k, pv := range list {
		p, ok := pv.(string)
		if !ok || seen[p] {
			return nil, false
		}
		seen[p] = true
		out[k] = p
	}
	return out, true
}

// boxOfValue reads a box of stride dimensions.
func boxOfValue(v value.Value, stride int) ([]*Interval, bool) {
	if v == nil {
		return nil, true
	}
	list, ok := v.([]value.Value)
	if !ok || len(list) != stride {
		return nil, false
	}
	box := make([]*Interval, stride)
	for d, pv := range list {
		if pv == nil {
			continue
		}
		pair, ok := pv.([]value.Value)
		if !ok || len(pair) != 2 {
			return nil, false
		}
		lo, ok1 := pair[0].(float64)
		hi, ok2 := pair[1].(float64)
		if !ok1 || !ok2 {
			return nil, false
		}
		box[d] = &Interval{lo, hi}
	}
	return box, true
}

// ReadManifest reads the content of a manifest. It refuses a manifest of another version and a
// member the specification does not name, but none inside extra and the value of an item of extents.
func ReadManifest(content []byte) (*Manifest, error) {
	if len(content) < 4 || !bytes.Equal(content[:4], manifestMagic) {
		return nil, formatError("not a manifest")
	}
	v, err := value.Decode(content[4:])
	if err != nil {
		return nil, formatError("a manifest that is not a value")
	}
	fail := func(what string) (*Manifest, error) {
		return nil, formatError("a manifest whose %s is not one", what)
	}
	if o, ok := v.(map[string]value.Value); !ok {
		return fail("value")
	} else if o["tabane"] != float64(Version) {
		return nil, formatError("a manifest of the version %v", o["tabane"])
	}
	o, ok, err := objectOf(v, []string{"tabane", "coordinateSystem", "partition", "blocks"}, "extra")
	if err != nil || !ok {
		return nil, cmp.Or(err, formatError("a manifest whose value is not one"))
	}
	c, ok, err := objectOf(o["coordinateSystem"], []string{"system"})
	if err != nil {
		return nil, err
	}
	system, ok1 := c["system"].(string)
	if !ok || !ok1 {
		return fail("coordinateSystem")
	}
	p, ok, err := objectOf(o["partition"], []string{"type"})
	if err != nil {
		return nil, err
	}
	if !ok {
		return fail("partition")
	}
	if p["type"] != "order" {
		return nil, formatError("a manifest of the partition %v", p["type"])
	}
	list, ok := o["blocks"].([]value.Value)
	if !ok {
		return fail("blocks")
	}
	m := &Manifest{CoordinateSystem: system}
	for _, bv := range list {
		b, ok, err := objectOf(bv, []string{"digest", "rowCount", "contentBytes", "extent", "ids", "keyRange"},
			"dimensions", "extents")
		if err != nil {
			return nil, err
		}
		if !ok {
			return fail("block")
		}
		e := ManifestEntry{Dimensions: XY}
		if e.Digest, ok = b["digest"].(string); !ok || !IsDigest(e.Digest) {
			return fail("digest of a block")
		}
		var ok1, ok2 bool
		e.RowCount, ok1 = count(b["rowCount"])
		e.ContentBytes, ok2 = count(b["contentBytes"])
		if !ok1 || !ok2 {
			return fail("size of a block")
		}
		if dv, has := b["dimensions"]; has {
			d, ok := dv.(string)
			if _, known := dimsCode(Dimensions(d)); !ok || !known || Dimensions(d) == XY {
				return fail("dimensions of a block")
			}
			e.Dimensions = Dimensions(d)
		}
		stride := e.Dimensions.Stride()
		if e.Extent, ok = boxOfValue(b["extent"], stride); !ok {
			return fail("extent of a block")
		}
		if xv, has := b["extents"]; has {
			items, ok := xv.([]value.Value)
			if !ok {
				return fail("extents of a block")
			}
			e.Extents = []ValueExtent{}
			for _, iv := range items {
				item, ok, err := objectOf(iv, []string{"value", "extent"})
				if err != nil {
					return nil, err
				}
				if !ok {
					return fail("extents of a block")
				}
				box, ok := boxOfValue(item["extent"], stride)
				if !ok {
					return fail("extents of a block")
				}
				e.Extents = append(e.Extents, ValueExtent{item["value"], box})
			}
		}
		ids, ok := b["ids"].([]value.Value)
		if !ok {
			return fail("ids of a block")
		}
		for k, rv := range ids {
			r, ok := rv.([]value.Value)
			if !ok || len(r) != 4 {
				return fail("ids of a block")
			}
			origin, ok := r[0].(string)
			first, ok1 := count(r[1])
			last, ok2 := count(r[2])
			n, ok3 := count(r[3])
			if !ok || !IsOrigin(origin) || !ok1 || !ok2 || !ok3 || first < 1 || last < first || n < 1 {
				return fail("ids of a block")
			}
			if k > 0 && e.IDs[k-1].Origin >= origin {
				return fail("ids of a block")
			}
			e.IDs = append(e.IDs, IDRange{origin, uint64(first), uint64(last), uint64(n)})
		}
		ov, ok, err := objectOf(b["keyRange"], []string{"parents", "first", "last"})
		if err != nil {
			return nil, err
		}
		parents, ok1 := parentsOfValue(ov["parents"])
		first, ok2 := ov["first"].(string)
		last, ok3 := ov["last"].(string)
		if !ok || !ok1 || !ok2 || !ok3 {
			return fail("keyRange of a block")
		}
		e.KeyRange = KeyRange{parents, first, last}
		m.Blocks = append(m.Blocks, e)
	}
	if x, has := o["extra"]; has {
		extra, ok := x.(map[string]value.Value)
		if !ok {
			return fail("extra")
		}
		m.Extra = extra
	}
	return m, nil
}
