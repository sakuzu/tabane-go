// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"unicode/utf8"

	"github.com/sakuzu/tabane-go/value"
)

// MaxPageRows is the most rows of a page.
const MaxPageRows = 1 << 20

// IDRun is a run of ids: a run of numbered ids, an origin and the numbers from First, Count of
// them; or the text id of one row, Text (Origin empty, First 0, Count 1).
type IDRun struct {
	Origin string
	First  uint64
	Count  uint64
	Text   string
}

// CreatedRun is a run of rows made by one revision.
type CreatedRun struct {
	Revision Revision
	Count    uint64
}

// Form is the shapes of one form of a shape column: the rows of one name and one depth, the
// offsets of their levels (outermost first, Depth of them) and their points, interleaved.
type Form struct {
	Name    string
	Depth   int
	Rows    int
	Offsets [][]int
	Points  []float64
}

// KeyValues is the column of the values of one key of a struct column.
type KeyValues struct {
	Key string
	// Rows holds the row of each entry (nil: an entry per row)
	Rows []int
	// Tags holds the tag of each entry (SPEC.md, section 4.6)
	Tags        []byte
	Numbers     []float64
	ByteIndexes []int
	Dictionary  [][]byte
}

// Column is a column of a page read: its name, its type and the fields of its type.
type Column struct {
	Name string
	Type ColumnType
	// Dimensions, Forms, FormIndex (the form of each row, -1 for none) and FormRow (the row of each
	// row in its form): a shape column
	Dimensions Dimensions
	Forms      []Form
	FormIndex  []int
	FormRow    []int
	// Bits holds a bit per row of the rows that have the flag: a flag column
	Bits []byte
	// Values holds the canonical bytes of each value, ValueIndex the value of each row (-1 for
	// none; nil when every row holds the first value): a value column
	Values     [][]byte
	ValueIndex []int
	// Keys holds a column per key: a struct column
	Keys []KeyValues
}

// CellRevision is the revision of a cell in rows that follow each other: RowCount of them (at
// least 1) from the row FirstRow.
type CellRevision struct {
	FirstRow, RowCount int
	Cell               string
	Revision           Revision
}

// PageCellRun is a run of cells in rows that follow each other: RowCount of them (at least 1) from
// the row FirstRow, each with every cell of the run.
type PageCellRun struct {
	FirstRow, RowCount int
	CellRun
}

// Page is a page read, as columns.
type Page struct {
	Length int
	IDs    []IDRun
	// Places are the places of the rows, in their order: each covers the rows of one parent, and
	// together they cover every row of the page. No two are of one parent
	Places  []Place
	Created []CreatedRun
	// Deleted is a bit per row of the deleted rows (nil when no row is)
	Deleted []byte
	// Columns are the columns, in the order of their names
	Columns []Column
	// Revisions are in the order of their first rows, then of the names of their cells. The runs of
	// rows of two cells may overlap, those of one cell do not
	Revisions []CellRevision
	// CellRuns holds the cells of a page read with ReadPageRuns that are not in Revisions, in the
	// order of FirstRow, then of First
	CellRuns []PageCellRun
}

// ReadPage reads the bytes of a page. The memory it takes grows with the bytes, not with the rows:
// a page of a few bytes may say it has MaxPageRows rows, so look at Length before asking for
// something of each row (Rows, FlatRows, Keys).
func ReadPage(b []byte) (*Page, error) { return ReadPageRuns(b, "") }

// ReadPageRuns is ReadPage that holds the cells named prefix and a number in CellRuns, not
// in Revisions: a name and a revision for each take more than the page. Page.Rows gives
// the same rows. An empty prefix holds them all in Revisions.
func ReadPageRuns(b []byte, prefix string) (*Page, error) {
	return readPage(b, prefix, true)
}

// readPage reads a page; of its cells, it checks and does not hold them when held is false.
func readPage(b []byte, prefix string, held bool) (*Page, error) {
	r := &source{b: b}
	g := &Page{}
	n64, err := r.uint()
	if err != nil {
		return nil, err
	}
	if n64 < 1 || n64 > MaxPageRows {
		return nil, formatError("a page of %d rows", n64)
	}
	n := int(n64)
	g.Length = n

	oc, err := r.count(8)
	if err != nil {
		return nil, err
	}
	origins := make([]string, oc)
	for k := range origins {
		ob, _ := r.take(8)
		origins[k] = originText(binary.BigEndian.Uint64(ob))
	}
	if oc > 1 {
		seen := make(map[string]bool, oc)
		for _, o := range origins {
			if seen[o] {
				return nil, formatError("an origin twice")
			}
			seen[o] = true
		}
	}
	// The origins are in the order the ids, what created the rows and the revisions name them
	namedOrigins := uint64(0)
	nameOrigin := func(i uint64) (string, error) {
		if i >= uint64(len(origins)) {
			return "", formatError("an origin out of the table")
		}
		if i > namedOrigins {
			return "", formatError("origins out of the order they are named in")
		}
		if i == namedOrigins {
			namedOrigins++
		}
		return origins[i], nil
	}
	originAt := func() (string, error) {
		i, err := r.uint()
		if err != nil {
			return "", err
		}
		return nameOrigin(i)
	}
	nums := func(k int) ([]uint64, error) {
		out := make([]uint64, k)
		for i := range out {
			v, err := r.uint()
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}

	// The ids: a run of numbered ids of the origin o - 1, or the text id of one row (0)
	runs, err := r.count(2)
	if err != nil {
		return nil, err
	}
	var covered uint64
	// The origin of the run of numbered ids before and the number after its last (-1 for none)
	previousOrigin, previousNext := int64(-1), uint64(0)
	for k := 0; k < runs; k++ {
		o, err := r.uint()
		if err != nil {
			return nil, err
		}
		if o == 0 {
			text, err := r.str()
			if err != nil {
				return nil, err
			}
			if text == "" {
				return nil, formatError("an empty text id")
			}
			if _, _, ok := ParseID(text); ok {
				return nil, formatError("a text id that is the text of a numbered id")
			}
			g.IDs = append(g.IDs, IDRun{Count: 1, Text: text})
			covered++
			previousOrigin = -1
			continue
		}
		origin, err := nameOrigin(o - 1)
		if err != nil {
			return nil, err
		}
		v, err := nums(2)
		if err != nil {
			return nil, err
		}
		if v[0] < 1 || v[1] < 1 || v[0]+v[1]-1 > maxSafe {
			return nil, formatError("a run of ids out of their range")
		}
		if int64(o-1) == previousOrigin && v[0] == previousNext {
			return nil, formatError("a run of numbered ids that goes on the run before it")
		}
		g.IDs = append(g.IDs, IDRun{Origin: origin, First: v[0], Count: v[1]})
		// Refused before the next count is added, so the sum does not pass what a uint64 holds
		if covered += v[1]; covered > uint64(n) {
			return nil, formatError("the runs of ids do not cover the rows")
		}
		previousOrigin, previousNext = int64(o-1), v[0]+v[1]
	}
	if covered != uint64(n) {
		return nil, formatError("the runs of ids do not cover the rows")
	}

	if g.Places, err = readPlaces(r, n); err != nil {
		return nil, err
	}

	mode, err := r.byte1()
	if err != nil {
		return nil, err
	}
	switch mode {
	case 0:
	case 1:
		mruns, err := r.count(4)
		if err != nil {
			return nil, err
		}
		var sum uint64
		g.Created = []CreatedRun{}
		for k := 0; k < mruns; k++ {
			seq, err := r.uint()
			if err != nil {
				return nil, err
			}
			o, err := originAt()
			if err != nil {
				return nil, err
			}
			v, err := nums(2)
			if err != nil {
				return nil, err
			}
			if v[1] < 1 {
				return nil, formatError("an empty run of revisions")
			}
			revision := Revision{seq, o, v[0]}
			// A writer writes the longest runs, so a run never has the revision of the run before it
			if k > 0 && g.Created[k-1].Revision == revision {
				return nil, formatError("a run of what created the rows of the revision of the run before it")
			}
			g.Created = append(g.Created, CreatedRun{revision, v[1]})
			if sum += v[1]; sum > uint64(n) {
				return nil, formatError("the runs of what created the rows do not cover them")
			}
		}
		if sum != uint64(n) {
			return nil, formatError("the runs of what created the rows do not cover them")
		}
	default:
		return nil, formatError("a form of what created the rows of %d", mode)
	}

	// The deleted rows
	if mode, err = r.byte1(); err != nil {
		return nil, err
	}
	switch mode {
	case 0:
	case 1:
		if g.Deleted, err = readBits(r, n); err != nil {
			return nil, err
		}
		if noBitSet(g.Deleted) {
			return nil, formatError("deleted rows of no bit set")
		}
	default:
		return nil, formatError("a form of the deleted rows of %d", mode)
	}

	// The columns, in the order of their names
	cc, err := r.count(2)
	if err != nil {
		return nil, err
	}
	// The rows that hold a shape in a column read, which hold none in another (nil before the first
	// shape column)
	var shaped []bool
	// The dimensions of the page, which every shape column gives ("" before the first)
	var dimensions Dimensions
	previousName := ""
	for c := 0; c < cc; c++ {
		name, err := r.str()
		if err != nil {
			return nil, err
		}
		if c > 0 && previousName >= name {
			return nil, formatError("columns out of the order of their names")
		}
		previousName = name
		col, err := readColumn(r, n, name, &shaped)
		if err != nil {
			return nil, err
		}
		if col.Type == ShapeColumn {
			if dimensions != "" && col.Dimensions != dimensions {
				return nil, formatError("shape columns of a page of other dimensions")
			}
			dimensions = col.Dimensions
		}
		g.Columns = append(g.Columns, *col)
	}

	nc, err := r.count(1)
	if err != nil {
		return nil, err
	}
	// names holds the names of the cells, and numbers, of a read of runs, the number of each: a name
	// of another form is -1 less its place in names
	var names []string
	var numbers []int64
	if held && prefix == "" {
		names = make([]string, 0, nc)
	}
	if held && prefix != "" {
		numbers = make([]int64, nc)
	}
	var previousCell []byte
	for k := 0; k < nc; k++ {
		name, err := r.run()
		if err != nil {
			return nil, err
		}
		if k > 0 && bytes.Compare(previousCell, name) >= 0 {
			return nil, formatError("the names of the cells out of their order")
		}
		previousCell = name
		if !utf8.Valid(name) {
			return nil, formatError("a string that is not UTF-8")
		}
		switch {
		case !held:
		case numbers == nil:
			names = append(names, string(name))
		default:
			if numbers[k] = cellNumber(name, prefix); numbers[k] < 0 {
				numbers[k] = -1 - int64(len(names))
				names = append(names, string(name))
			}
		}
	}
	// The entries: each a run of rows of one revision of one name, in the order of their first
	// rows, then of their names
	ec, err := r.count(6)
	if err != nil {
		return nil, err
	}
	type entry struct {
		row, more int
		cell      uint64
		rev       Revision
	}
	entries := make([]entry, 0, ec)
	// Per name, the last row of its entry before and its revision
	type last struct {
		row int
		rev Revision
	}
	lastOf := map[uint64]last{}
	row := 0
	for k := 0; k < ec; k++ {
		v, err := nums(3)
		if err != nil {
			return nil, err
		}
		if v[0] > uint64(n) || v[1] > uint64(n) || row+int(v[0])+int(v[1]) >= n {
			return nil, formatError("a revision past the rows")
		}
		row += int(v[0])
		if v[2] >= uint64(nc) {
			return nil, formatError("a revision of a cell out of the names")
		}
		seq, err := r.uint()
		if err != nil {
			return nil, err
		}
		o, err := originAt()
		if err != nil {
			return nil, err
		}
		step, err := r.uint()
		if err != nil {
			return nil, err
		}
		e := entry{row, int(v[1]), v[2], Revision{seq, o, step}}
		if k > 0 && v[0] == 0 && e.cell <= entries[k-1].cell {
			return nil, formatError("revisions out of their order")
		}
		if l, ok := lastOf[e.cell]; ok {
			if e.row <= l.row {
				return nil, formatError("two revisions of a cell of a row")
			}
			if e.row == l.row+1 && e.rev == l.rev {
				return nil, formatError("a run of revisions that goes on the run of its name before it")
			}
		}
		lastOf[e.cell] = last{e.row + e.more, e.rev}
		entries = append(entries, e)
	}
	if len(lastOf) != nc {
		return nil, formatError("the name of a cell no entry is of")
	}
	if namedOrigins != uint64(len(origins)) {
		return nil, formatError("an origin nothing names")
	}
	if !r.done() {
		return nil, formatError("bytes are left after the page")
	}
	if !held {
		return g, nil
	}
	var numbered []numberedEntry
	for k, e := range entries {
		at := int64(e.cell)
		if numbers != nil {
			if numbers[at] >= 0 {
				numbered = append(numbered, numberedEntry{int32(e.row), int32(e.more), uint64(numbers[at]), k})
				continue
			}
			at = -1 - numbers[at]
		}
		g.Revisions = append(g.Revisions, CellRevision{e.row, e.more + 1, names[at], e.rev})
	}
	g.CellRuns = pageCellRuns(prefix, numbered, func(k int) Revision { return entries[k].rev })
	return g, nil
}

// readPlaces reads the places of the n rows of a page, and refuses what a writer never writes
// (SPEC.md, section 4).
func readPlaces(r *source, n int) ([]Place, error) {
	count, err := r.count(5)
	if err != nil {
		return nil, err
	}
	out := make([]Place, 0, min(count, n))
	parents := map[string]bool{}
	covered := 0
	for k := 0; k < count; k++ {
		rows, err := r.uint()
		if err != nil {
			return nil, err
		}
		if rows < 1 || rows > uint64(n-covered) {
			return nil, formatError("the places do not cover the rows")
		}
		covered += int(rows)
		p := Place{Rows: int(rows)}
		if p.Parent, err = r.str(); err != nil {
			return nil, err
		}
		if parents[p.Parent] {
			return nil, formatError("two places of one parent")
		}
		parents[p.Parent] = true
		form, err := r.byte1()
		if err != nil {
			return nil, err
		}
		if form != keysFollow && form != keysOfRows {
			return nil, formatError("a form of the keys of %d", form)
		}
		if p.Stem, err = r.str(); err != nil {
			return nil, err
		}
		if k > 0 && p.Stem != out[0].Stem {
			return nil, formatError("places of two stems")
		}
		if form == keysFollow {
			p.First, err = r.uint()
		} else {
			p.keys, err = readKeys(r, p.Rows, p.Stem)
		}
		if err != nil {
			return nil, err
		}
		// The number of the last row is at most maxSafe-1
		if p.First > maxSafe-rows {
			return nil, formatError("keys of numbers out of their range")
		}
		out = append(out, p)
	}
	if covered != n {
		return nil, formatError("the places do not cover the rows")
	}
	return out, nil
}

// readKeys reads the key of each of the n rows of a place that writes them, and refuses what a
// writer never writes (SPEC.md, section 4).
func readKeys(r *source, n int, stem string) ([]rowKey, error) {
	// Every key has a byte at least, so nothing is made for more keys than there are bytes
	if n > len(r.b)-r.pos {
		return nil, formatError("the bytes end early")
	}
	keys := make([]rowKey, n)
	var first uint64
	follow := true
	for i := range keys {
		k, err := r.uint()
		if err != nil {
			return nil, err
		}
		if k == 0 {
			follow = false
			if keys[i].own, err = r.str(); err != nil {
				return nil, err
			}
			if keys[i].own == "" {
				return nil, formatError("a row of the empty key")
			}
			if _, ok := rowOfKey(keys[i].own, stem); ok {
				return nil, formatError("a key of its own that the stem and a number give")
			}
			continue
		}
		if i == 0 {
			first = k
		}
		if k != first+uint64(i) {
			follow = false
		}
		keys[i].number = k - 1
	}
	if follow {
		return nil, formatError("the key of each row of rows that follow each other")
	}
	return keys, nil
}

func readBits(r *source, n int) ([]byte, error) {
	bm, err := r.take(uint64((n + 7) / 8))
	if err != nil {
		return nil, err
	}
	if n%8 != 0 && bm[len(bm)-1]>>(n%8) != 0 {
		return nil, formatError("a bit past the rows")
	}
	return append([]byte(nil), bm...), nil
}

func noBitSet(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

func readColumn(r *source, n int, name string, shaped *[]bool) (*Column, error) {
	code, err := r.byte1()
	if err != nil {
		return nil, err
	}
	if int(code) >= len(columnTypes) {
		return nil, formatError("a column of the type %d", code)
	}
	col := &Column{Name: name, Type: columnTypes[code]}
	switch col.Type {
	case ShapeColumn:
		err = readShapes(r, n, col, shaped)
	case FlagColumn:
		if col.Bits, err = readBits(r, n); err == nil && noBitSet(col.Bits) {
			err = formatError("a flag column of no bit set")
		}
	case ValueColumn:
		err = readWhole(r, n, col)
	case StructColumn:
		var kc int
		if kc, err = r.count(2); err != nil {
			return nil, err
		}
		if kc < 1 {
			return nil, formatError("a struct column of no key")
		}
		for k := 0; k < kc; k++ {
			key, err := r.str()
			if err != nil {
				return nil, err
			}
			if k > 0 && col.Keys[k-1].Key >= key {
				return nil, formatError("the keys of a struct column out of their order")
			}
			v, err := readKey(r, n)
			if err != nil {
				return nil, err
			}
			v.Key = key
			col.Keys = append(col.Keys, *v)
		}
	}
	if err != nil {
		return nil, err
	}
	return col, nil
}

func levelOffsets(r *source, count int) ([]int, error) {
	run, err := r.run()
	if err != nil {
		return nil, err
	}
	// Every count takes at least a byte, so nothing is made for more of them than there are
	if count > len(run) {
		return nil, formatError("more counts of a level than its bytes hold")
	}
	s := &source{b: run}
	out := make([]int, count+1)
	at := 0
	for k := 0; k < count; k++ {
		v, err := s.uint()
		if err != nil {
			return nil, err
		}
		if v > math.MaxInt32 || at+int(v) > math.MaxInt32 {
			return nil, formatError("a shape too large")
		}
		at += int(v)
		out[k+1] = at
	}
	if !s.done() {
		return nil, formatError("bytes are left after the counts of a level")
	}
	return out, nil
}

func readShapes(r *source, n int, col *Column, shaped *[]bool) error {
	code, err := r.byte1()
	if err != nil {
		return err
	}
	if int(code) >= len(dimsList) {
		return formatError("dimensions of %d", code)
	}
	col.Dimensions = dimsList[code]
	stride := col.Dimensions.Stride()
	fc, err := r.count(2)
	if err != nil {
		return err
	}
	if fc < 1 || fc > 255 {
		return formatError("a shape column of %d forms", fc)
	}
	seen := map[string]bool{}
	for f := 0; f < fc; f++ {
		name, err := r.str()
		if err != nil {
			return err
		}
		depth, err := r.byte1()
		if err != nil {
			return err
		}
		if depth > 3 {
			return formatError("a form of the depth %d", depth)
		}
		key := string(rune('0'+depth)) + ":" + name
		if seen[key] {
			return formatError("a form of shapes twice")
		}
		seen[key] = true
		col.Forms = append(col.Forms, Form{Name: name, Depth: int(depth)})
	}
	of, err := r.take(uint64(n))
	if err != nil {
		return err
	}
	if *shaped == nil {
		*shaped = make([]bool, n)
	}
	col.FormIndex = make([]int, n)
	col.FormRow = make([]int, n)
	named := 0
	for i, f := range of {
		col.FormIndex[i] = -1
		if f == 0 {
			continue
		}
		if int(f) > fc {
			return formatError("a row of a form of shapes past the forms of the column")
		}
		if int(f) > named+1 {
			return formatError("forms of shapes out of the order of their rows")
		}
		named = max(named, int(f))
		if (*shaped)[i] {
			return formatError("a row of a shape in two columns")
		}
		(*shaped)[i] = true
		col.FormIndex[i] = int(f) - 1
		col.FormRow[i] = col.Forms[f-1].Rows
		col.Forms[f-1].Rows++
	}
	if named != fc {
		return formatError("a form of shapes no row has")
	}
	for f := range col.Forms {
		if err := readForm(r, &col.Forms[f], stride); err != nil {
			return err
		}
	}
	return nil
}

// dimensionRuns are the scale, the bits and the runs of one dimension of a form.
type dimensionRuns struct {
	scale    int64
	bits     []byte
	decimals *source
	floats   *xorSource
}

func readForm(r *source, f *Form, stride int) error {
	count := f.Rows
	for l := 0; l < f.Depth; l++ {
		lv, err := levelOffsets(r, count)
		if err != nil {
			return err
		}
		f.Offsets = append(f.Offsets, lv)
		count = lv[count]
	}
	vertices := count
	rowEnd := func(row int) int {
		v := row + 1
		for _, l := range f.Offsets {
			v = l[v]
		}
		return v
	}
	rows := f.Rows
	takeBits := func() ([]byte, error) {
		b, err := r.take(uint64((rows + 7) / 8))
		if err != nil {
			return nil, err
		}
		if rows%8 != 0 && b[len(b)-1]>>(rows%8) != 0 {
			return nil, formatError("a bit past the rows")
		}
		return b, nil
	}
	// Every value of a dimension takes at least a byte of its decimals or steps, or a bit of its
	// floats, so nothing is made for more points than there are
	bound := func(byteBytes, floatBytes int) error {
		if vertices > byteBytes+floatBytes*8 {
			return formatError("more points than their bytes hold")
		}
		return nil
	}
	checkScale := func(s int64) error {
		if s < -1 || s > maxDecimals {
			return formatError("a scale of %d", s)
		}
		return nil
	}
	dims := make([]dimensionRuns, stride)
	first, err := r.int()
	if err != nil {
		return err
	}
	if first == scaleFromFirstValues {
		return readFormFromFirstValues(r, f, stride, vertices, rowEnd, takeBits, checkScale, bound)
	}
	if first == scaleOfEachDimension {
		for d := range dims {
			s, err := r.int()
			if err != nil {
				return err
			}
			if err := checkScale(s); err != nil {
				return err
			}
			dims[d].scale = s
			decimalBytes := 0
			if s >= 0 {
				if dims[d].bits, err = takeBits(); err != nil {
					return err
				}
				run, err := r.run()
				if err != nil {
					return err
				}
				decimalBytes = len(run)
				dims[d].decimals = &source{b: run}
			}
			run, err := r.run()
			if err != nil {
				return err
			}
			if err := bound(decimalBytes, len(run)); err != nil {
				return err
			}
			dims[d].floats = newXorSource(run)
		}
		same := true
		for d := 1; d < stride; d++ {
			if dims[d].scale != dims[0].scale || !bytes.Equal(dims[d].bits, dims[0].bits) {
				same = false
			}
		}
		if same {
			return formatError("a scale of each dimension where they are the same")
		}
	} else {
		if err := checkScale(first); err != nil {
			return err
		}
		var bits []byte
		var decimals [][]byte
		if first >= 0 {
			if bits, err = takeBits(); err != nil {
				return err
			}
			for d := 0; d < stride; d++ {
				run, err := r.run()
				if err != nil {
					return err
				}
				decimals = append(decimals, run)
			}
		}
		for d := range dims {
			dims[d].scale = first
			dims[d].bits = bits
			decimalBytes := 0
			if first >= 0 {
				decimalBytes = len(decimals[d])
				dims[d].decimals = &source{b: decimals[d]}
			}
			run, err := r.run()
			if err != nil {
				return err
			}
			if err := bound(decimalBytes, len(run)); err != nil {
				return err
			}
			dims[d].floats = newXorSource(run)
		}
	}
	f.Points = make([]float64, vertices*stride)
	for d, dr := range dims {
		divisor := 1.0
		if dr.scale >= 0 {
			divisor = pow10[dr.scale]
		}
		var previous int64
		at := 0
		for row := 0; row < rows; row++ {
			end := rowEnd(row)
			if dr.bits != nil && dr.bits[row/8]&(1<<(row%8)) != 0 {
				for ; at < end; at++ {
					v, err := dr.decimals.int()
					if err != nil {
						return err
					}
					previous += v
					if previous > maxDecimalInteger || previous < -maxDecimalInteger {
						return formatError("the integer of a decimal value out of its range")
					}
					f.Points[at*stride+d] = float64(previous) / divisor
				}
			} else {
				for ; at < end; at++ {
					v, err := dr.floats.get()
					if err != nil {
						return err
					}
					f.Points[at*stride+d] = v
				}
			}
		}
		if (dr.decimals != nil && !dr.decimals.done()) || !dr.floats.finished() {
			return formatError("bytes are left after the points")
		}
	}
	return nil
}

// readFormFromFirstValues reads the points of a form some of whose rows are written from the first
// value of each of their lists (the layout -3).
func readFormFromFirstValues(r *source, f *Form, stride, vertices int, rowEnd func(int) int,
	takeBits func() ([]byte, error), checkScale func(int64) error, bound func(byteBytes, floatBytes int) error) error {
	rows := f.Rows
	// Where each list of points ends, in points, and where the lists of each row end, in lists
	var listEnds []int
	rowListEnds := make([]int, rows)
	if f.Depth == 0 {
		listEnds = make([]int, vertices)
		for k := range listEnds {
			listEnds[k] = k + 1
		}
		for row := range rowListEnds {
			rowListEnds[row] = row + 1
		}
	} else {
		listEnds = f.Offsets[f.Depth-1][1:]
		for row := range rowListEnds {
			v := row + 1
			for k := 0; k < f.Depth-1; k++ {
				v = f.Offsets[k][v]
			}
			rowListEnds[row] = v
		}
	}
	anyFirst := false
	for d := 0; d < stride; d++ {
		scale, err := r.int()
		if err != nil {
			return err
		}
		if err := checkScale(scale); err != nil {
			return err
		}
		var bits []byte
		var decimals *source
		decimalBytes, firstBytes, stepBytes := 0, 0, 0
		if scale >= 0 {
			if bits, err = takeBits(); err != nil {
				return err
			}
			run, err := r.run()
			if err != nil {
				return err
			}
			decimalBytes = len(run)
			decimals = &source{b: run}
		}
		mark, err := r.byte1()
		if err != nil {
			return err
		}
		if mark > 1 {
			return formatError("a mark of the rows from their first values of %d", mark)
		}
		firstBits := make([]byte, (rows+7)/8)
		digits, steps, residuals := &source{}, &source{}, &source{}
		firsts := newXorSource(nil)
		if mark == 1 {
			if firstBits, err = takeBits(); err != nil {
				return err
			}
			if noBitSet(firstBits) {
				return formatError("rows from their first values of no bit set")
			}
			runs := make([][]byte, 4)
			for k := range runs {
				if runs[k], err = r.run(); err != nil {
					return err
				}
			}
			digits, firsts = &source{b: runs[0]}, newXorSource(runs[1])
			steps, residuals = &source{b: runs[2]}, &source{b: runs[3]}
			firstBytes, stepBytes = len(runs[1]), len(runs[2])
		}
		run, err := r.run()
		if err != nil {
			return err
		}
		if err := bound(decimalBytes+stepBytes, firstBytes+len(run)); err != nil {
			return err
		}
		if f.Points == nil {
			f.Points = make([]float64, vertices*stride)
		}
		floats := newXorSource(run)
		divisor := 1.0
		if scale >= 0 {
			divisor = pow10[scale]
		}
		var previous int64
		at, list := 0, 0
		for row := 0; row < rows; row++ {
			end := rowEnd(row)
			decimal := bits != nil && bits[row/8]&(1<<(row%8)) != 0
			isFirst := firstBits[row/8]&(1<<(row%8)) != 0
			switch {
			case decimal && isFirst:
				return formatError("a row decimal at the scale and written from its first values")
			case decimal:
				for ; at < end; at++ {
					v, err := decimals.int()
					if err != nil {
						return err
					}
					previous += v
					if previous > maxDecimalInteger || previous < -maxDecimalInteger {
						return formatError("the integer of a decimal value out of its range")
					}
					f.Points[at*stride+d] = float64(previous) / divisor
				}
			case isFirst:
				anyFirst = true
				dg, err := digits.uint()
				if err != nil {
					return err
				}
				if dg > maxDecimals {
					return formatError("digits of %d", dg)
				}
				more := false
				for ; list < rowListEnds[row]; list++ {
					listEnd := listEnds[list]
					if at == listEnd {
						continue
					}
					first, err := firsts.get()
					if err != nil {
						return err
					}
					f.Points[at*stride+d] = first
					at++
					var k int64
					for ; at < listEnd; at++ {
						more = true
						step, err := steps.int()
						if err != nil {
							return err
						}
						residual, err := residuals.int()
						if err != nil {
							return err
						}
						if residual > maxResidual || residual < -maxResidual {
							return formatError("a residual out of its range")
						}
						k += step
						if k > maxStep || k < -maxStep {
							return formatError("a step from a first value out of its range")
						}
						v := withResidual(fromFirst(first, k, int(dg)), residual)
						if math.IsNaN(v) || math.IsInf(v, 0) {
							return formatError("a value from a first value that is not finite")
						}
						f.Points[at*stride+d] = v
					}
				}
				if !more {
					return formatError("a row written from its first values of no other value")
				}
			default:
				for ; at < end; at++ {
					v, err := floats.get()
					if err != nil {
						return err
					}
					f.Points[at*stride+d] = v
				}
			}
			list = rowListEnds[row]
		}
		if (decimals != nil && !decimals.done()) || !digits.done() || !firsts.finished() ||
			!steps.done() || !residuals.done() || !floats.finished() {
			return formatError("bytes are left after the points")
		}
	}
	if !anyFirst {
		return formatError("points from their first values of no row written so")
	}
	return nil
}

func readWhole(r *source, n int, col *Column) error {
	form, err := r.byte1()
	if err != nil {
		return err
	}
	if form > 1 {
		return formatError("a form of a value column of %d", form)
	}
	count, err := r.count(1)
	if err != nil {
		return err
	}
	if (form == 0 && count != 1) || (form == 1 && count < 1) {
		return formatError("a column of the form %d of %d values", form, count)
	}
	for k := 0; k < count; k++ {
		b, err := r.run()
		if err != nil {
			return err
		}
		col.Values = append(col.Values, append([]byte(nil), b...))
	}
	if form == 0 {
		return nil
	}
	// Every row has a byte at least, so nothing is made for more rows than there are bytes
	if n > len(r.b)-r.pos {
		return formatError("the bytes end early")
	}
	col.ValueIndex = make([]int, n)
	named, holding := 0, 0
	for i := range col.ValueIndex {
		v, err := r.uint()
		if err != nil {
			return err
		}
		if v > uint64(named)+1 {
			return formatError("values out of the order of their rows")
		}
		named = max(named, int(v))
		if v > 0 {
			holding++
		}
		col.ValueIndex[i] = int(v) - 1
	}
	if named != count {
		return formatError("a value no row holds")
	}
	if count == 1 && holding == n {
		return formatError("the form 1 of one value every row holds")
	}
	return nil
}

func readKey(r *source, n int) (*KeyValues, error) {
	form, err := r.byte1()
	if err != nil {
		return nil, err
	}
	v := &KeyValues{}
	count := n
	switch form {
	case 0:
	case 1:
		if count, err = r.count(1); err != nil {
			return nil, err
		}
		if count > n {
			return nil, formatError("a sparse column of more entries than rows")
		}
		v.Rows = make([]int, count)
		previous := -1
		for k := range v.Rows {
			d, err := r.uint()
			if err != nil {
				return nil, err
			}
			if d >= uint64(n) {
				return nil, formatError("an entry past the rows")
			}
			previous += int(d) + 1
			if previous >= n {
				return nil, formatError("an entry past the rows")
			}
			v.Rows[k] = previous
		}
	default:
		return nil, formatError("a form of a column of %d", form)
	}
	tags, err := r.take(uint64(count))
	if err != nil {
		return nil, err
	}
	v.Tags = append([]byte(nil), tags...)
	intRun, err := r.run()
	if err != nil {
		return nil, err
	}
	floatRun, err := r.run()
	if err != nil {
		return nil, err
	}
	refRun, err := r.run()
	if err != nil {
		return nil, err
	}
	dc, err := r.count(1)
	if err != nil {
		return nil, err
	}
	for k := 0; k < dc; k++ {
		e, err := r.run()
		if err != nil {
			return nil, err
		}
		v.Dictionary = append(v.Dictionary, append([]byte(nil), e...))
	}
	ints := &source{b: intRun}
	floats := newXorSource(floatRun)
	refs := &source{b: refRun}
	v.Numbers = make([]float64, count)
	v.ByteIndexes = make([]int, count)
	// The entries of the dictionary are in the order of the entries that name them
	named, absent := 0, 0
	for k, t := range v.Tags {
		switch t {
		case tagAbsent:
			if v.Rows != nil {
				return nil, formatError("an absent entry in a sparse column")
			}
			absent++
		case tagNull, tagFalse, tagTrue:
		case tagInteger:
			x, err := ints.int()
			if err != nil {
				return nil, err
			}
			v.Numbers[k] = float64(x)
		case tagFloat:
			x, err := floats.get()
			if err != nil {
				return nil, err
			}
			if value.IsSafeInteger(x) && !(x == 0 && math.Signbit(x)) {
				return nil, formatError("an integer under the tag of a float")
			}
			v.Numbers[k] = x
		case tagString, tagNested, tagOther:
			x, err := refs.uint()
			if err != nil {
				return nil, err
			}
			if x >= uint64(dc) {
				return nil, formatError("a value out of the dictionary")
			}
			if x > uint64(named) {
				return nil, formatError("a dictionary out of the order of its entries")
			}
			if x == uint64(named) {
				named++
			}
			v.ByteIndexes[k] = int(x)
			// An array or an object is of the kinds 6 and 7 of the canonical bytes, a value of another
			// kind of 8 to 15
			if t != tagString {
				e := v.Dictionary[x]
				if len(e) == 0 || (t == tagNested) != (e[0] == 6 || e[0] == 7) || e[0] < 6 || e[0] > 15 {
					return nil, formatError("a value of another kind than its tag %d", t)
				}
			}
		default:
			return nil, formatError("a value of the tag %d", t)
		}
	}
	if !ints.done() || !floats.finished() || !refs.done() {
		return nil, formatError("bytes are left after a column")
	}
	if named != dc {
		return nil, formatError("an entry of a dictionary nothing names")
	}
	present := count - absent
	if present == 0 {
		return nil, formatError("a key no row holds")
	}
	if (present*2 >= n) != (v.Rows == nil) {
		return nil, formatError("a column of the form its number of entries does not give")
	}
	return v, nil
}

// dictionaryReader reads the values of the entries of a column, decoding each entry of its
// dictionary once as a string and once as another value: an entry is bytes, and those of a string may
// be the canonical bytes of an array.
type dictionaryReader struct {
	*KeyValues
	// shared gives the entries of one value the same value, else each has a copy (but for a string)
	shared bool
	// decoded and read hold, for entry i of the dictionary, what it is as another value at 2i, and as
	// a string at 2i + 1
	decoded []value.Value
	read    []bool
}

// value of entry k of a column (ok false for an absent entry).
func (v *dictionaryReader) value(k int) (value.Value, bool, error) {
	switch v.Tags[k] {
	case tagAbsent:
		return nil, false, nil
	case tagNull:
		return nil, true, nil
	case tagFalse:
		return false, true, nil
	case tagTrue:
		return true, true, nil
	case tagInteger, tagFloat:
		return v.Numbers[k], true, nil
	}
	at := v.ByteIndexes[k]
	if v.read == nil {
		v.decoded, v.read = make([]value.Value, 2*len(v.Dictionary)), make([]bool, 2*len(v.Dictionary))
	}
	b := v.Dictionary[at]
	at *= 2
	if v.Tags[k] == tagString {
		at++
	}
	if !v.read[at] {
		if v.Tags[k] == tagString {
			if !utf8.Valid(b) {
				return nil, false, formatError("a string that is not UTF-8")
			}
			v.decoded[at] = string(b)
		} else {
			x, err := value.Decode(b)
			if err != nil {
				return nil, false, formatError("a nested value: %v", err)
			}
			v.decoded[at] = x
		}
		v.read[at] = true
	}
	if v.shared {
		return v.decoded[at], true, nil
	}
	return value.Clone(v.decoded[at]), true, nil
}

// Keys returns the key of each row of a page. Each is a string of its own, so they take the number of
// rows times the length of the stem, however few bytes the page has: Place.Key gives one of them.
func (b *Page) Keys() []string {
	out := make([]string, 0, b.Length)
	for k := range b.Places {
		for i := range b.Places[k].Rows {
			out = append(out, b.Places[k].Key(i))
		}
	}
	return out
}

// Rows returns the rows of a page, as the writer took them: each row has its parent and its key, and
// holds a value only in the columns it holds one of. It makes something of each row and of each of
// its cells, and a value that many rows hold is copied for each (but for a string). The keys take
// what those of Keys take.
func (b *Page) Rows() ([]Row, error) { return b.rows(false) }

// FlatRows returns what Rows returns, but for what would take far more than the page: the
// points of a shape are FlatPoints, which share them with the page, the rows that hold one value
// share it, so do not change a value of a row, and the cells of CellRuns are in Row.CellRuns. A
// writer takes such a row as it takes the row of Rows. The keys still take what those of Keys take.
func (b *Page) FlatRows() ([]Row, error) { return b.rows(true) }

func (b *Page) rows(flat bool) ([]Row, error) {
	out := make([]Row, b.Length)
	i := 0
	for _, run := range b.IDs {
		if run.Text != "" {
			out[i].ID = run.Text
			i++
			continue
		}
		for k := uint64(0); k < run.Count; k++ {
			out[i].ID = FormatID(run.Origin, run.First+k)
			i++
		}
	}
	if b.Created != nil {
		i = 0
		for _, run := range b.Created {
			for k := uint64(0); k < run.Count; k++ {
				m := run.Revision
				out[i].Created = &m
				i++
			}
		}
	}
	i = 0
	for k := range b.Places {
		p := &b.Places[k]
		for j := range p.Rows {
			out[i].Parent, out[i].Key = p.Parent, p.Key(j)
			i++
		}
	}
	for r := range out {
		out[r].Deleted = b.Deleted != nil && b.Deleted[r/8]&(1<<(r%8)) != 0
		out[r].Values = map[string]any{}
	}
	for c := range b.Columns {
		col := &b.Columns[c]
		switch col.Type {
		case ShapeColumn:
			stride := col.Dimensions.Stride()
			for r := range out {
				f := col.FormIndex[r]
				switch {
				case f < 0:
				case flat:
					form := &col.Forms[f]
					out[r].Values[col.Name] = Shape{Name: form.Name, Depth: form.Depth,
						Points: FlatPoints{Form: form, Row: col.FormRow[r], Stride: stride}}
				default:
					out[r].Values[col.Name] = col.Forms[f].shape(col.FormRow[r], stride)
				}
			}
		case FlagColumn:
			for r := range out {
				if col.Bits[r/8]&(1<<(r%8)) != 0 {
					out[r].Values[col.Name] = true
				}
			}
		case ValueColumn:
			decoded := make([]value.Value, len(col.Values))
			for k, v := range col.Values {
				x, err := value.Decode(v)
				if err != nil {
					return nil, formatError("a value of a value column: %v", err)
				}
				decoded[k] = x
			}
			for r := range out {
				v := 0
				if col.ValueIndex != nil {
					v = col.ValueIndex[r]
				}
				switch {
				case v < 0:
				case flat:
					out[r].Values[col.Name] = decoded[v]
				default:
					out[r].Values[col.Name] = value.Clone(decoded[v])
				}
			}
		case StructColumn:
			objects := make([]map[string]value.Value, b.Length)
			put := func(r int, key string, x value.Value) {
				if objects[r] == nil {
					objects[r] = map[string]value.Value{}
				}
				objects[r][key] = x
			}
			for k := range col.Keys {
				kv := dictionaryReader{KeyValues: &col.Keys[k], shared: flat}
				if kv.Rows == nil {
					for r := 0; r < b.Length; r++ {
						x, ok, err := kv.value(r)
						if err != nil {
							return nil, err
						}
						if ok {
							put(r, kv.Key, x)
						}
					}
					continue
				}
				for k, r := range kv.Rows {
					x, _, err := kv.value(k)
					if err != nil {
						return nil, err
					}
					put(r, kv.Key, x)
				}
			}
			for r, o := range objects {
				if o != nil {
					out[r].Values[col.Name] = o
				}
			}
		}
	}
	for _, rv := range b.Revisions {
		for r := rv.FirstRow; r < rv.FirstRow+rv.RowCount; r++ {
			if out[r].Revisions == nil {
				out[r].Revisions = map[string]Revision{}
			}
			out[r].Revisions[rv.Cell] = rv.Revision
		}
	}
	if flat {
		for _, run := range b.CellRuns {
			for r := run.FirstRow; r < run.FirstRow+run.RowCount; r++ {
				out[r].CellRuns = append(out[r].CellRuns, run.CellRun)
			}
		}
		for r := range out {
			out[r].CellRuns = longestRuns(out[r].CellRuns)
		}
		return out, nil
	}
	for _, run := range b.CellRuns {
		for n := run.First; n < run.First+run.Count; n++ {
			cell := run.Prefix + strconv.FormatUint(n, 10)
			for r := run.FirstRow; r < run.FirstRow+run.RowCount; r++ {
				if out[r].Revisions == nil {
					out[r].Revisions = map[string]Revision{}
				}
				out[r].Revisions[cell] = run.Revision
			}
		}
	}
	return out, nil
}

// shape is the shape of row at of the form, its points copied.
func (f *Form) shape(at, stride int) Shape {
	var walk func(level, i int) any
	walk = func(level, i int) any {
		if level == len(f.Offsets) {
			p := make([]float64, stride)
			copy(p, f.Points[i*stride:i*stride+stride])
			return p
		}
		l := f.Offsets[level]
		items := make([]any, 0, l[i+1]-l[i])
		for k := l[i]; k < l[i+1]; k++ {
			items = append(items, walk(level+1, k))
		}
		return items
	}
	return Shape{Name: f.Name, Depth: f.Depth, Points: walk(0, at)}
}
