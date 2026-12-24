// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/sakuzu/tabane-go/value"
)

// The tags of the entries of a column of values.
const (
	tagAbsent  = 0
	tagNull    = 1
	tagFalse   = 2
	tagTrue    = 3
	tagFloat   = 4
	tagString  = 5
	tagNested  = 6
	tagInteger = 7
	// tagOther is a value of another kind than JSON has (a big integer, a decimal, bytes, a date,
	// a time, a date-time, a duration, a reference), held as its canonical bytes in the
	// dictionary
	tagOther = 8
)

// The forms of the keys of a place.
const (
	// keysFollow is the stem and the number of the first row of the place: the numbers follow each
	// other
	keysFollow = 0
	// keysOfRows is the stem and the key of each row
	keysOfRows = 1
)

// padNaN is the value of a dimension a position does not have: the one NaN of the format.
var padNaN = math.Float64frombits(nanBits)

// origins numbers the origins a page names in the order they are first named.
type origins struct {
	list  []string
	index map[string]uint64
}

func (o *origins) of(origin string) uint64 {
	if i, ok := o.index[origin]; ok {
		return i
	}
	i := uint64(len(o.list))
	o.list = append(o.list, origin)
	o.index[origin] = i
	return i
}

func checkRevision(r Revision) error {
	if !IsOrigin(r.Origin) || r.Serial > maxSafe || r.Number > maxSafe {
		return inputError("not a revision: %v", r)
	}
	return nil
}

// pageInput is what a page is written from: a row that gives no dimensions has dims.
type pageInput struct {
	// parent is the parent of the rows that give none, stem the key they follow and first the number
	// of the first row
	parent, stem string
	first        uint64

	columns map[string]ColumnType
	dims    Dimensions
	rows    []Row
	// room is how many bytes it leaves before the page
	room int
}

func checkColumns(columns map[string]ColumnType) error {
	for name, columnType := range columns {
		if !utf8.ValidString(name) {
			return inputError("the name of a column that is not UTF-8")
		}
		if _, ok := typeCode(columnType); !ok {
			return inputError("a column %s of the type %q", name, columnType)
		}
	}
	return nil
}

func shapeOfValue(v any) (*Shape, bool) {
	switch s := v.(type) {
	case Shape:
		return &s, true
	case *Shape:
		return s, s != nil
	}
	return nil, false
}

// holds reports whether a value given in a column is a value the row holds (false in a flag
// column and the empty object in a struct column are not).
func holds(columnType ColumnType, v any, id, name string) (bool, error) {
	switch columnType {
	case FlagColumn:
		b, ok := v.(bool)
		if !ok {
			return false, inputError("the flag %s of the row %s is not one", name, id)
		}
		return b, nil
	case StructColumn:
		o, ok := v.(map[string]value.Value)
		if !ok {
			return false, inputError("the value of %s of the row %s is no object", name, id)
		}
		return len(o) > 0, nil
	case ShapeColumn:
		s, ok := shapeOfValue(v)
		if !ok || s.Depth < 0 || s.Depth > 3 {
			return false, inputError("the value of %s of the row %s is not a shape", name, id)
		}
		if !utf8.ValidString(s.Name) {
			return false, inputError("the name of a shape that is not UTF-8")
		}
		return true, nil
	}
	return true, nil
}

// writePage returns the bytes of a page (SPEC.md, section 4).
func writePage(in pageInput) ([]byte, error) {
	rows := in.rows
	n := len(rows)
	if n == 0 {
		return nil, inputError("a page holds at least one row")
	}
	if n > MaxPageRows {
		return nil, inputError("a page of %d rows", n)
	}
	if !utf8.ValidString(in.stem) {
		return nil, inputError("a stem that is not UTF-8")
	}
	if err := checkColumns(in.columns); err != nil {
		return nil, err
	}
	if in.first > maxSafe {
		return nil, inputError("not the number of a row: %d", in.first)
	}
	org := &origins{index: map[string]uint64{}}

	// The ids, as runs: [origin + 1, first, count] for a run of numbered ids, [0, row, 1] for the
	// text id of one row
	var idRuns []uint64
	for i := 0; i < n; {
		origin, number, ok := ParseID(rows[i].ID)
		if !ok {
			if rows[i].ID == "" || !utf8.ValidString(rows[i].ID) {
				return nil, inputError("not an id: %q", rows[i].ID)
			}
			idRuns = append(idRuns, 0, uint64(i), 1)
			i++
			continue
		}
		l := 1
		for i+l < n {
			o, num, ok := ParseID(rows[i+l].ID)
			if !ok || o != origin || num != number+uint64(l) {
				break
			}
			l++
		}
		idRuns = append(idRuns, org.of(origin)+1, number, uint64(l))
		i += l
	}

	// What created the rows, as runs
	var madeRuns []uint64
	withMade := 0
	for _, r := range rows {
		if r.Created != nil {
			withMade++
		}
	}
	if withMade != 0 && withMade != n {
		return nil, inputError("every row of a page says what created it, or none does")
	}
	if withMade == n {
		for i := 0; i < n; {
			m := *rows[i].Created
			if err := checkRevision(m); err != nil {
				return nil, err
			}
			l := 1
			for i+l < n && *rows[i+l].Created == m {
				l++
			}
			madeRuns = append(madeRuns, m.Serial, org.of(m.Origin), m.Number, uint64(l))
			i += l
		}
	}

	// The revisions of the cells
	names, err := cellNamesOf(rows)
	if err != nil {
		return nil, err
	}
	// Per name, the longest runs of rows that follow each other and hold the same revision of it,
	// in the order of their first rows, then of their names: a run is made at its first row, and
	// the cells of a row come in the order of their names
	type revisionRun struct {
		row, more int
		index     uint64
		rev       Revision
		origin    uint64
	}
	var revRuns []revisionRun
	open := make([]int32, names.count)
	for k := range open {
		open[k] = -1
	}
	for r := range rows {
		err := names.eachCell(&rows[r], func(index uint64, rev Revision) {
			if k := open[index]; k >= 0 {
				run := &revRuns[k]
				if run.row+run.more+1 == r && run.rev == rev {
					run.more++
					return
				}
			}
			open[index] = int32(len(revRuns))
			revRuns = append(revRuns, revisionRun{row: r, index: index, rev: rev, origin: org.of(rev.Origin)})
		})
		if err != nil {
			return nil, err
		}
	}
	revEntries := &sink{b: make([]byte, 0, 12*len(revRuns))}
	previous := 0
	for _, run := range revRuns {
		revEntries.uint(uint64(run.row - previous))
		previous = run.row
		revEntries.uint(uint64(run.more))
		revEntries.uint(run.index)
		revEntries.uint(run.rev.Serial)
		revEntries.uint(run.origin)
		revEntries.uint(run.rev.Number)
	}
	revCount := len(revRuns)

	// The values of the rows, by their columns, and the dimensions of each row that holds a shape
	held := map[string][]int{}
	rowDims := make([]Dimensions, n)
	pageDims := XY
	for r, row := range rows {
		shapes := 0
		for name, v := range row.Values {
			if v == nil {
				// A nil is a value of a value column (null); a row holds no other value of nil
				if columnType, ok := in.columns[name]; ok && columnType != ValueColumn {
					continue
				}
			}
			columnType, ok := in.columns[name]
			if !ok {
				return nil, inputError("the row %s holds a column not given: %s", row.ID, name)
			}
			has, err := holds(columnType, v, row.ID, name)
			if err != nil {
				return nil, err
			}
			if !has {
				continue
			}
			if columnType == ShapeColumn {
				if shapes++; shapes > 1 {
					return nil, inputError("the row %s holds a value in two shape columns", row.ID)
				}
				d := row.Dimensions
				if d == "" {
					d = in.dims
				}
				if _, ok := dimsCode(d); !ok {
					return nil, inputError("the row %s of the dimensions %q", row.ID, d)
				}
				rowDims[r] = d
				pageDims = pageDims.union(d)
			}
			held[name] = append(held[name], r)
		}
	}

	out := &sink{b: make([]byte, in.room)}
	out.uint(uint64(n))
	out.uint(uint64(len(org.list)))
	for _, o := range org.list {
		out.bytes(originBytes(o))
	}
	out.uint(uint64(len(idRuns) / 3))
	for k := 0; k < len(idRuns); k += 3 {
		out.uint(idRuns[k])
		if idRuns[k] == 0 {
			out.str(rows[idRuns[k+1]].ID)
			continue
		}
		out.uint(idRuns[k+1])
		out.uint(idRuns[k+2])
	}

	if err := writePlaces(out, &in); err != nil {
		return nil, err
	}

	if len(madeRuns) == 0 {
		out.byte1(0)
	} else {
		out.byte1(1)
		out.uint(uint64(len(madeRuns) / 4))
		for _, v := range madeRuns {
			out.uint(v)
		}
	}

	// The deleted rows
	deleted := make([]byte, (n+7)/8)
	anyDeleted := false
	for i := range rows {
		if rows[i].Deleted {
			deleted[i/8] |= 1 << (i % 8)
			anyDeleted = true
		}
	}
	if anyDeleted {
		out.byte1(1)
		out.bytes(deleted)
	} else {
		out.byte1(0)
	}

	// The columns a row holds a value of, in the order of their names
	columns := make([]string, 0, len(held))
	for name := range held {
		columns = append(columns, name)
	}
	sort.Strings(columns)
	out.uint(uint64(len(columns)))
	for _, name := range columns {
		columnType := in.columns[name]
		code, _ := typeCode(columnType)
		out.str(name)
		out.byte1(code)
		var err error
		switch columnType {
		case ShapeColumn:
			err = writeShapes(out, rows, name, held[name], rowDims, pageDims)
		case FlagColumn:
			bits := make([]byte, (n+7)/8)
			for _, r := range held[name] {
				bits[r/8] |= 1 << (r % 8)
			}
			out.bytes(bits)
		case ValueColumn:
			err = writeWhole(out, rows, name, held[name])
		case StructColumn:
			err = writeKeyed(out, rows, name, held[name])
		}
		if err != nil {
			return nil, err
		}
	}

	out.b = slices.Grow(out.b, names.bytes()+len(revEntries.b)+16)
	names.write(out)
	out.uint(uint64(revCount))
	out.bytes(revEntries.finish())
	return out.finish(), nil
}

// parentRun is rows of one parent that follow each other: those from first to end-1.
type parentRun struct {
	parent     string
	first, end int
}

// parentRunsOf cuts the rows where their parent changes: parent is that of the rows that give none.
// It refuses rows of a parent that do not follow each other, and a row without a key of its own in
// rows of two parents or more.
func parentRunsOf(rows []Row, parent string) ([]parentRun, error) {
	var out []parentRun
	seen := map[string]bool{}
	for r := range rows {
		own := cmp.Or(rows[r].Parent, parent)
		if k := len(out); k > 0 && out[k-1].parent == own {
			out[k-1].end++
			continue
		}
		if !utf8.ValidString(own) {
			return nil, inputError("the parent of the row %s is not UTF-8", rows[r].ID)
		}
		if seen[own] {
			return nil, inputError("the rows of the parent %s do not follow each other", own)
		}
		seen[own] = true
		out = append(out, parentRun{own, r, r + 1})
	}
	if len(out) > 1 {
		for r := range rows {
			if rows[r].Key == "" {
				return nil, inputError("the row %s of rows of two parents or more has no key of its own", rows[r].ID)
			}
		}
	}
	return out, nil
}

// writePlaces writes the places of the rows, one per parent (SPEC.md, section 4): each in the form 0
// when the keys of its rows are the stem and numbers that follow each other, else with the key of
// each row.
func writePlaces(out *sink, in *pageInput) error {
	rows := in.rows
	// The number of each row plus 1, 0 for a key of its own
	numbers := make([]uint64, len(rows))
	for r := range rows {
		key := rows[r].Key
		if key == "" {
			numbers[r] = in.first + uint64(r) + 1
		} else if !utf8.ValidString(key) {
			return inputError("the key of the row %s is not UTF-8", rows[r].ID)
		} else if i, ok := rowOfKey(key, in.stem); ok {
			numbers[r] = i + 1
		}
	}
	runs, err := parentRunsOf(rows, in.parent)
	if err != nil {
		return err
	}
	out.uint(uint64(len(runs)))
	for _, run := range runs {
		out.uint(uint64(run.end - run.first))
		out.str(run.parent)
		of := numbers[run.first:run.end]
		follow := of[0] > 0
		for i, k := range of {
			follow = follow && k == of[0]+uint64(i)
		}
		if follow {
			out.byte1(keysFollow)
			out.str(in.stem)
			out.uint(of[0] - 1)
			continue
		}
		out.byte1(keysOfRows)
		out.str(in.stem)
		for i, k := range of {
			out.uint(k)
			if k == 0 {
				out.str(rows[run.first+i].Key)
			}
		}
	}
	return nil
}

// form is the shapes of one name and one depth being written.
type form struct {
	name    string
	depth   int
	levels  []*sink
	values  []float64
	rowEnds []int
	// listEnds holds where each list of points (of the deepest level; the point of a shape of depth
	// 0) ends, in points, and rowLists where the lists of each row end, in lists
	listEnds []int
	rowLists []int
}

// addPoint adds a point: each of its values at its place, NaN at the others. It is false for a
// point of another number of values than places, or of a value that is not a number.
func (f *form) addPoint(v any, places []int, stride int) bool {
	at := len(f.values)
	switch x := v.(type) {
	case []float64:
		if len(x) != len(places) {
			return false
		}
		for k := 0; k < stride; k++ {
			f.values = append(f.values, padNaN)
		}
		for k, p := range places {
			f.values[at+p] = x[k]
		}
	case []any:
		if len(x) != len(places) {
			return false
		}
		for k := 0; k < stride; k++ {
			f.values = append(f.values, padNaN)
		}
		for k, p := range places {
			n, ok := x[k].(float64)
			if !ok {
				f.values = f.values[:at]
				return false
			}
			f.values[at+p] = n
		}
	default:
		return false
	}
	if f.depth == 0 {
		f.listEnds = append(f.listEnds, len(f.values)/stride)
	}
	return true
}

// addWalked adds the points of a walker.
func (f *form) addWalked(w PointWalker, places []int, stride int) bool {
	good := true
	points := 0
	w.WalkPoints(func(int, int) {}, func([]float64) { points++ })
	f.values = slices.Grow(f.values, points*stride)
	w.WalkPoints(func(level, items int) {
		if level >= f.depth {
			good = false
			return
		}
		f.levels[level].uint(uint64(items))
		if level == f.depth-1 {
			// The points of the list follow
			f.listEnds = append(f.listEnds, len(f.values)/stride+items)
		}
	}, func(p []float64) {
		if !good || !f.addPoint(p, places, stride) {
			good = false
		}
	})
	return good
}

func (f *form) add(v any, level int, places []int, stride int) bool {
	if w, ok := v.(PointWalker); ok {
		return f.addWalked(w, places, stride)
	}
	if level == f.depth {
		return f.addPoint(v, places, stride)
	}
	var items []any
	switch x := v.(type) {
	case []any:
		items = x
	case [][]float64:
		for _, p := range x {
			items = append(items, p)
		}
	default:
		return false
	}
	f.levels[level].uint(uint64(len(items)))
	for _, item := range items {
		if !f.add(item, level+1, places, stride) {
			return false
		}
	}
	if level == f.depth-1 {
		f.listEnds = append(f.listEnds, len(f.values)/stride)
	}
	return true
}

// writeShapes writes a shape column of a page of the dimensions dims, the rows that hold a shape
// of the dimensions rowDims (SPEC.md, section 4.2).
func writeShapes(out *sink, rows []Row, column string, holding []int, rowDims []Dimensions, dims Dimensions) error {
	code, ok := dimsCode(dims)
	if !ok {
		return inputError("dimensions of %q", dims)
	}
	stride := dims.Stride()
	var forms []*form
	formOf := map[string]int{}
	rowForm := make([]byte, len(rows))
	for _, r := range holding {
		s, _ := shapeOfValue(rows[r].Values[column])
		key := string(rune('0'+s.Depth)) + ":" + s.Name
		f, ok := formOf[key]
		if !ok {
			if len(forms) >= 255 {
				return inputError("more than 255 forms of shapes in a page")
			}
			f = len(forms)
			fm := &form{name: s.Name, depth: s.Depth}
			for l := 0; l < s.Depth; l++ {
				fm.levels = append(fm.levels, &sink{})
			}
			forms = append(forms, fm)
			formOf[key] = f
		}
		rowForm[r] = byte(f + 1)
		fm := forms[f]
		if !fm.add(s.Points, 0, rowDims[r].placesIn(dims), stride) {
			return inputError("the shape %s of the row %s: points that are not lists of the numbers of %s",
				column, rows[r].ID, rowDims[r])
		}
		fm.rowEnds = append(fm.rowEnds, len(fm.values)/stride)
		fm.rowLists = append(fm.rowLists, len(fm.listEnds))
	}
	out.byte1(code)
	out.uint(uint64(len(forms)))
	for _, f := range forms {
		out.str(f.name)
		out.byte1(byte(f.depth))
	}
	out.bytes(rowForm)
	for _, f := range forms {
		for _, l := range f.levels {
			out.run(l.finish())
		}
		out.b = slices.Grow(out.b, 8*len(f.values))
		writePoints(out, f, stride)
	}
	return nil
}

// writePoints writes the points of a form: the scale and the bits of each dimension, shared
// when every dimension has the same, and the rows written from the first value of each of their
// lists (SPEC.md, section 4.3).
func writePoints(out *sink, f *form, stride int) {
	values, rowEnds := f.values, f.rowEnds
	rows := len(rowEnds)
	nbytes := (rows + 7) / 8
	scales := make([]int, stride)
	bits := make([][]byte, stride)
	for d := 0; d < stride; d++ {
		fewest := make([]int, rows)
		scale := -1
		start := 0
		for r := 0; r < rows; r++ {
			most := 0
			for p := start; p < rowEnds[r] && most >= 0; p++ {
				f := fewestDecimals(values[p*stride+d])
				if f < 0 {
					most = -1
				} else if f > most {
					most = f
				}
			}
			fewest[r] = most
			if most > scale {
				scale = most
			}
			start = rowEnds[r]
		}
		set := make([]byte, nbytes)
		if scale >= 0 {
			start = 0
			for r := 0; r < rows; r++ {
				decimal := fewest[r] >= 0
				for p := start; p < rowEnds[r] && decimal; p++ {
					if _, ok := decimalAt(values[p*stride+d], scale); !ok {
						decimal = false
					}
				}
				if decimal {
					set[r/8] |= 1 << (r % 8)
				}
				start = rowEnds[r]
			}
		}
		scales[d] = scale
		bits[d] = set
	}
	// The digits of each row of each dimension written from the first value of each of its lists
	// (-1 for a row not written so): the rows whose bit is not set and that can be
	firstDigits := make([][]int, stride)
	anyFirst := false
	for d := 0; d < stride; d++ {
		firstDigits[d] = make([]int, rows)
		start := 0
		for r := 0; r < rows; r++ {
			firstDigits[d][r] = -1
			if bits[d][r/8]&(1<<(r%8)) == 0 {
				from := 0
				if r > 0 {
					from = f.rowLists[r-1]
				}
				firstDigits[d][r] = firstValueDigits(values, start, f.listEnds[from:f.rowLists[r]], stride, d)
				if firstDigits[d][r] >= 0 {
					anyFirst = true
				}
			}
			start = rowEnds[r]
		}
	}
	shared := true
	for d := 1; d < stride; d++ {
		if scales[d] != scales[0] || !bytes.Equal(bits[d], bits[0]) {
			shared = false
		}
	}
	decimalsOf := func(d int) []byte {
		s := &sink{}
		var previous int64
		start := 0
		for r := 0; r < rows; r++ {
			if bits[d][r/8]&(1<<(r%8)) != 0 {
				for p := start; p < rowEnds[r]; p++ {
					k, _ := decimalAt(values[p*stride+d], scales[d])
					s.int(k - previous)
					previous = k
				}
			}
			start = rowEnds[r]
		}
		return s.finish()
	}
	floatsOf := func(d int) []byte {
		x := newXorSink()
		start := 0
		for r := 0; r < rows; r++ {
			if bits[d][r/8]&(1<<(r%8)) == 0 && firstDigits[d][r] < 0 {
				for p := start; p < rowEnds[r]; p++ {
					x.put(values[p*stride+d])
				}
			}
			start = rowEnds[r]
		}
		return x.finish()
	}
	if anyFirst {
		out.int(scaleFromFirstValues)
		for d := 0; d < stride; d++ {
			out.int(int64(scales[d]))
			if scales[d] >= 0 {
				out.bytes(bits[d])
				out.run(decimalsOf(d))
			}
			writeFromFirstValues(out, f, stride, d, firstDigits[d])
			out.run(floatsOf(d))
		}
		return
	}
	if shared {
		out.int(int64(scales[0]))
		if scales[0] >= 0 {
			out.bytes(bits[0])
			for d := 0; d < stride; d++ {
				out.run(decimalsOf(d))
			}
		}
		for d := 0; d < stride; d++ {
			out.run(floatsOf(d))
		}
		return
	}
	out.int(scaleOfEachDimension)
	for d := 0; d < stride; d++ {
		out.int(int64(scales[d]))
		if scales[d] >= 0 {
			out.bytes(bits[d])
			out.run(decimalsOf(d))
		}
		out.run(floatsOf(d))
	}
}

// scaleOfEachDimension is the scale of the points of a form whose dimensions each have their own.
const scaleOfEachDimension = -2

// writeFromFirstValues writes the rows of dimension d written from the first value of each of their
// lists: the byte 0 when there is none, else 1, their bits, their digits, the first value of each of
// their lists that has a point, the differences of the steps of the other values and their
// residuals.
func writeFromFirstValues(out *sink, f *form, stride, d int, digitsOf []int) {
	rows := len(f.rowEnds)
	any := false
	for _, dg := range digitsOf {
		if dg >= 0 {
			any = true
		}
	}
	if !any {
		out.byte1(0)
		return
	}
	bits := make([]byte, (rows+7)/8)
	digits, steps, residuals := &sink{}, &sink{}, &sink{}
	firsts := newXorSink()
	start := 0
	for r := 0; r < rows; r++ {
		if dg := digitsOf[r]; dg >= 0 {
			bits[r/8] |= 1 << (r % 8)
			digits.uint(uint64(dg))
			from := start
			l := 0
			if r > 0 {
				l = f.rowLists[r-1]
			}
			for ; l < f.rowLists[r]; l++ {
				end := f.listEnds[l]
				if end == from {
					continue
				}
				first := f.values[from*stride+d]
				firsts.put(first)
				var previous int64
				for p := from + 1; p < end; p++ {
					k, residual, _ := stepOf(f.values[p*stride+d], first, dg)
					steps.int(k - previous)
					previous = k
					residuals.int(residual)
				}
				from = end
			}
		}
		start = f.rowEnds[r]
	}
	out.byte1(1)
	out.bytes(bits)
	out.run(digits.finish())
	out.run(firsts.finish())
	out.run(steps.finish())
	out.run(residuals.finish())
}

func writeWhole(out *sink, rows []Row, column string, holding []int) error {
	n := len(rows)
	var entries [][]byte
	index := map[string]uint64{}
	rowValues := make([]uint64, n)
	for _, r := range holding {
		b, err := value.Encode(rows[r].Values[column])
		if err != nil {
			return inputError("the value of %s of the row %s: %v", column, rows[r].ID, err)
		}
		v, ok := index[string(b)]
		if !ok {
			v = uint64(len(entries))
			entries = append(entries, b)
			index[string(b)] = v
		}
		rowValues[r] = v + 1
	}
	same := len(entries) == 1 && len(holding) == n
	if same {
		out.byte1(0)
	} else {
		out.byte1(1)
	}
	out.uint(uint64(len(entries)))
	for _, b := range entries {
		out.run(b)
	}
	if !same {
		for _, v := range rowValues {
			out.uint(v)
		}
	}
	return nil
}

func writeKeyed(out *sink, rows []Row, column string, holding []int) error {
	type key struct {
		rows   []int
		values []value.Value
	}
	keys := map[string]*key{}
	for _, r := range holding {
		for k, v := range rows[r].Values[column].(map[string]value.Value) {
			if !utf8.ValidString(k) {
				return inputError("a key that is not UTF-8")
			}
			c := keys[k]
			if c == nil {
				c = &key{}
				keys[k] = c
			}
			c.rows = append(c.rows, r)
			c.values = append(c.values, v)
		}
	}
	// The rows of each key in their order (the keys of a row are read in no order)
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	out.uint(uint64(len(sorted)))
	n := len(rows)
	for _, k := range sorted {
		c := keys[k]
		present := len(c.rows)
		dense := present*2 >= n
		out.str(k)
		count := present
		if dense {
			out.byte1(0)
			count = n
		} else {
			out.byte1(1)
			out.uint(uint64(present))
			previous := -1
			for _, r := range c.rows {
				out.uint(uint64(r - previous - 1))
				previous = r
			}
		}
		tags := make([]byte, count)
		integers := &sink{}
		floats := newXorSink()
		refs := &sink{}
		var dictionary [][]byte
		dictIndex := map[string]uint64{}
		for j, r := range c.rows {
			entry := j
			if dense {
				entry = r
			}
			switch v := c.values[j].(type) {
			case nil:
				tags[entry] = tagNull
			case bool:
				if v {
					tags[entry] = tagTrue
				} else {
					tags[entry] = tagFalse
				}
			case float64:
				if value.IsSafeInteger(v) && !(v == 0 && math.Signbit(v)) {
					tags[entry] = tagInteger
					integers.int(int64(v))
				} else {
					tags[entry] = tagFloat
					if math.IsNaN(v) {
						// The one NaN, whatever bits it came with
						v = padNaN
					}
					floats.put(v)
				}
			default:
				var b []byte
				switch s := v.(type) {
				case string:
					if !utf8.ValidString(s) {
						return inputError("a value of the key %s that is not UTF-8", k)
					}
					tags[entry] = tagString
					b = []byte(s)
				case []value.Value, map[string]value.Value:
					tags[entry] = tagNested
				default:
					tags[entry] = tagOther
				}
				if tags[entry] != tagString {
					var err error
					if b, err = value.Encode(v); err != nil {
						return inputError("a value of the key %s: %v", k, err)
					}
				}
				ref, ok := dictIndex[string(b)]
				if !ok {
					ref = uint64(len(dictionary))
					dictionary = append(dictionary, b)
					dictIndex[string(b)] = ref
				}
				refs.uint(ref)
			}
		}
		out.bytes(tags)
		out.run(integers.finish())
		out.run(floats.finish())
		out.run(refs.finish())
		out.uint(uint64(len(dictionary)))
		for _, b := range dictionary {
			out.run(b)
		}
	}
	return nil
}
