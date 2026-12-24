// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

// Dimensions are the dimensions of the points of a row, or of a page: x and y, with a z, an m, or
// both (SPEC.md, section 4.2).
type Dimensions string

// The dimensions, in the order of their numbers in the format.
const (
	XY   Dimensions = "xy"
	XYZ  Dimensions = "xyz"
	XYM  Dimensions = "xym"
	XYZM Dimensions = "xyzm"
)

var dimsList = []Dimensions{XY, XYZ, XYM, XYZM}

// Stride is the number of values of a point.
func (d Dimensions) Stride() int {
	switch d {
	case XYZ, XYM:
		return 3
	case XYZM:
		return 4
	}
	return 2
}

// zAt and mAt are where z and m are in a point of the dimensions (-1 for none).
func (d Dimensions) zAt() int {
	if d == XYZ || d == XYZM {
		return 2
	}
	return -1
}

func (d Dimensions) mAt() int {
	switch d {
	case XYM:
		return 2
	case XYZM:
		return 3
	}
	return -1
}

// union returns the dimensions that hold every dimension of both.
func (d Dimensions) union(o Dimensions) Dimensions {
	z := d.zAt() >= 0 || o.zAt() >= 0
	m := d.mAt() >= 0 || o.mAt() >= 0
	switch {
	case z && m:
		return XYZM
	case z:
		return XYZ
	case m:
		return XYM
	}
	return XY
}

// placesIn returns where each value of a point of d goes in a point of o, which holds every
// dimension of d: x at 0, y at 1, then its z and its m at theirs.
func (d Dimensions) placesIn(o Dimensions) []int {
	places := []int{0, 1}
	if d.zAt() >= 0 {
		places = append(places, o.zAt())
	}
	if d.mAt() >= 0 {
		places = append(places, o.mAt())
	}
	return places
}

func dimsCode(d Dimensions) (byte, bool) {
	for i, x := range dimsList {
		if x == d {
			return byte(i), true
		}
	}
	return 0, false
}

// ColumnType is the type of a column (SPEC.md, section 4.1).
type ColumnType string

// The types of the columns, in the order of their numbers in the format.
const (
	// ShapeColumn holds points nested 0 to 3 deep, with a name
	ShapeColumn ColumnType = "shape"
	// FlagColumn holds a flag a row has or not
	FlagColumn ColumnType = "flag"
	// ValueColumn holds one value per row, as a whole: a value column
	ValueColumn ColumnType = "value"
	// StructColumn holds an object per row, written as a column per key: a struct column
	StructColumn ColumnType = "struct"
)

var columnTypes = []ColumnType{ShapeColumn, FlagColumn, ValueColumn, StructColumn}

func typeCode(k ColumnType) (byte, bool) {
	for i, x := range columnTypes {
		if x == k {
			return byte(i), true
		}
	}
	return 0, false
}

// Shape is the value of a row in a shape column: points nested Depth deep (0 to 3), with a name
// the user of the format gives (the empty string for a shape without one). A point is a
// []float64 or a []any of float64; a list is a []any of points or of lists. The format keeps the
// points as they are given: it neither closes nor opens a list. Points may also be a PointWalker,
// which gives them without nested lists.
type Shape struct {
	Name   string
	Depth  int
	Points any
}

// PointWalker gives the points of a shape to the writer without holding them as nested lists.
// WalkPoints calls list with the level and the number of items of each list, before its items,
// and point with each point. The writer reads a point before the next call.
type PointWalker interface {
	WalkPoints(list func(level, items int), point func(p []float64))
}

// FlatPoints is the points of a row of a form of a page, where they are: what Page.FlatRows
// gives in Shape.Points, in place of nested lists.
type FlatPoints struct {
	// Form is the form that holds them, Row the place of the row in the form, and Stride the number
	// of values of a point
	Form   *Form
	Row    int
	Stride int
}

// WalkPoints implements PointWalker.
func (f FlatPoints) WalkPoints(list func(level, items int), point func(p []float64)) {
	var walk func(level, i int)
	walk = func(level, i int) {
		if level == len(f.Form.Offsets) {
			point(f.Form.Points[i*f.Stride : (i+1)*f.Stride])
			return
		}
		l := f.Form.Offsets[level]
		list(level, l[i+1]-l[i])
		for k := l[i]; k < l[i+1]; k++ {
			walk(level+1, k)
		}
	}
	walk(0, f.Row)
}

// Revision is what changed a row or a cell: three numbers the user of the format gives meaning
// to (a serial, an origin, a number).
type Revision struct {
	Serial uint64
	Origin string
	Number uint64
}

// CellRun is a run of cells of a row with one revision: the cells named Prefix followed by each
// number from First to First+Count-1 in decimal. It writes what the same cells in Row.Revisions
// write, without a name in memory for each.
type CellRun struct {
	Prefix       string
	First, Count uint64
	Revision     Revision
}

// Row is a row given to the writer, or read back.
type Row struct {
	// ID is a numbered id as text (the origin, "-", the number in base 32), or a text id: a string
	// of one or more characters the user of the format gives (SPEC.md, section 3.1). A string that
	// is the text of a numbered id is that numbered id
	ID string
	// Dimensions are the dimensions of the points of its shape: every point has one value per
	// dimension, x, y, then z when the row has it, then m when the row has it. Given to the writer,
	// a row of none has those of its input (XY when it gives none): the writer never takes them
	// from the points. A row read back has none: a page does not write them, and gives the points in
	// the dimensions of its rows together
	Dimensions Dimensions
	// Parent is the id of the parent of the row. A row read back has it (the empty string for none).
	// Given to the writer, a row of the empty string is under the parent of its input. The rows of a
	// parent follow each other
	Parent string
	// Key is the key of the row (SPEC.md, section 3.1). A row read back always has it. Given to the
	// writer, a row of the empty string has the key its place gives: the stem of its page
	// and the suffix of its number. Rows of two parents or more each have a key of their own
	Key     string
	Deleted bool
	// Created is what created the row (every row of a page has one, or none has)
	Created *Revision
	// Revisions are the revisions of the cells changed after the row was made
	Revisions map[string]Revision
	// CellRuns are more of them, as runs (a cell is in one of them or the other). Only
	// Page.FlatRows reads them back
	CellRuns []CellRun
	// Values are the values of the row by the names of their columns: a Shape (or *Shape) in a
	// shape column, true in a flag column for a row that has the flag, a value.Value in a value
	// column, a map[string]value.Value in a struct column. A row holds no value in a column it does
	// not name, and the same holds for nil in a shape, a flag or a struct column, for false in a
	// flag column and for the empty object in a struct column; nil in a value column is the value
	// null. A row read back holds a value only in the columns it holds one of.
	Values map[string]any
}

// Place is where rows of a page that follow each other are: Rows of them (at least 1) under one
// parent, after a stem. First is the number of the first of them when their keys follow each other
// after the stem; it is 0 when the page writes the key of each, which Place.Key and Page.Keys read.
type Place struct {
	Rows   int
	Parent string
	Stem   string
	First  uint64
	// keys holds the key of each of the rows when the page writes them (nil when they follow each
	// other after the stem)
	keys []rowKey
}

// rowKey is a key a page writes: the stem and the suffix of a number, or a string of its own. A page
// may have a long stem and many rows, so the keys that begin with it are made when they are asked.
type rowKey struct {
	number uint64
	// own is the string of its own, never empty ("" for a key of the stem and the number)
	own string
}

// Key returns the key of row i of the place.
func (p *Place) Key(i int) string {
	if p.keys != nil {
		if k := p.keys[i]; k.own != "" {
			return k.own
		}
		return p.Stem + RowSuffix(p.keys[i].number)
	}
	return p.Stem + RowSuffix(p.First+uint64(i))
}
