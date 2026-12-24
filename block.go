// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"cmp"
)

// The magic of the content of a block, TBNB.
var blockMagic = []byte("TBNB")

// Version is the version of the format the writer writes.
const Version = 1

// The sizes the writer cuts at when not told (SPEC.md, section 5).
const (
	DefaultTargetRows     = 1000
	DefaultTargetVertices = 40_000
	DefaultTargetBytes    = 4 << 20
)

// BlockInput is what blocks are written from: a run of rows, the rows of a parent following each
// other.
type BlockInput struct {
	// Parent is the parent of the rows that give none of their own (the empty string for none)
	Parent string
	// Stem is the key the rows follow: a row without a key of its own has the key this stem and
	// its number give (SPEC.md, section 3.1). When the rows are of two parents or more, each has a key
	// of its own
	Stem string
	// Dimensions are the dimensions of the rows that give none of their own (XY when empty). A
	// page is of the dimensions of its rows together
	Dimensions Dimensions
	// Columns are the kinds of the columns the rows hold values of, by their names
	Columns map[string]ColumnType
	Rows    []Row
	// TargetRows, TargetVertices and TargetBytes cut the rows (the defaults when 0). None is
	// negative, and TargetRows is at most MaxPageRows
	TargetRows     int
	TargetVertices int
	TargetBytes    int
}

// Block is a block written: its content, where the parts of its file end, its rows.
type Block struct {
	Content  []byte
	PartEnds []int
	Rows     int
}

// eachPoint calls f with each point of the shape of a row (its number of values).
func eachPoint(r Row, shapes []string, f func(values int)) {
	for _, name := range shapes {
		sh, ok := shapeOfValue(r.Values[name])
		if !ok {
			continue
		}
		if w, ok := sh.Points.(PointWalker); ok {
			w.WalkPoints(func(int, int) {}, func(p []float64) { f(len(p)) })
			continue
		}
		var walk func(v any, level int)
		walk = func(v any, level int) {
			if level == sh.Depth {
				switch p := v.(type) {
				case []float64:
					f(len(p))
				case []any:
					f(len(p))
				}
				return
			}
			switch x := v.(type) {
			case []any:
				for _, e := range x {
					walk(e, level+1)
				}
			case [][]float64:
				for _, e := range x {
					walk(e, level+1)
				}
			}
		}
		walk(sh.Points, 0)
	}
}

func shapeColumns(columns map[string]ColumnType) []string {
	var out []string
	for name, columnType := range columns {
		if columnType == ShapeColumn {
			out = append(out, name)
		}
	}
	return out
}

func pointsOf(r Row, shapes []string) int {
	n := 0
	eachPoint(r, shapes, func(int) { n++ })
	return n
}

// cutPages returns the number of rows of each page of a run.
func cutPages(rows []Row, shapes []string, pageRows, pageVertices int) []int {
	var out []int
	count, vertices := 0, 0
	for _, r := range rows {
		v := pointsOf(r, shapes)
		if count > 0 && (count >= pageRows || vertices+v > pageVertices) {
			out = append(out, count)
			count, vertices = 0, 0
		}
		count++
		vertices += v
	}
	if count > 0 {
		out = append(out, count)
	}
	return out
}

// headRoom is what a page written alone leaves before it for the head of its block, which is
// shorter: the block then takes no copy of a long page.
const headRoom = 32

func blockOfPages(pages [][]byte, sizes []int) *Block {
	head := &sink{}
	head.bytes(blockMagic)
	head.uint(Version)
	head.uint(uint64(len(pages)))
	total := 0
	for k, g := range pages {
		head.uint(uint64(sizes[k]))
		head.uint(uint64(len(g)))
		total += len(g)
	}
	content := make([]byte, 0, head.length()+total)
	content = append(content, head.finish()...)
	cuts := []int{len(content)}
	rows := 0
	for k, g := range pages {
		content = append(content, g...)
		cuts = append(cuts, len(content))
		rows += sizes[k]
	}
	return &Block{Content: content, PartEnds: cuts, Rows: rows}
}

// targets returns the dimensions of the rows that give none and the sizes the writer cuts at.
func (in *BlockInput) targets() (dims Dimensions, rows, vertices, size int, err error) {
	dims = cmp.Or(in.Dimensions, XY)
	if _, ok := dimsCode(dims); !ok {
		return dims, 0, 0, 0, inputError("dimensions of %q", dims)
	}
	if in.TargetRows < 0 || in.TargetRows > MaxPageRows || in.TargetVertices < 0 || in.TargetBytes < 0 {
		return dims, 0, 0, 0, inputError("the targets of %d rows, %d vertices and %d bytes",
			in.TargetRows, in.TargetVertices, in.TargetBytes)
	}
	return dims, cmp.Or(in.TargetRows, DefaultTargetRows), cmp.Or(in.TargetVertices, DefaultTargetVertices),
		cmp.Or(in.TargetBytes, DefaultTargetBytes), nil
}

// blockOfPage returns the block of one page, written with headRoom bytes before it.
func blockOfPage(room []byte, rows int) *Block {
	g := room[headRoom:]
	head := &sink{}
	head.bytes(blockMagic)
	head.uint(Version)
	head.uint(1)
	head.uint(uint64(rows))
	head.uint(uint64(len(g)))
	at := headRoom - head.length()
	copy(room[at:], head.finish())
	content := room[at:]
	return &Block{Content: content, PartEnds: []int{head.length(), len(content)}, Rows: rows}
}

// WriteBlock writes one block of the rows, cut into pages.
func WriteBlock(in BlockInput) (*Block, error) {
	if len(in.Rows) == 0 {
		return nil, inputError("a block of no rows")
	}
	// Refuses rows of a parent that do not follow each other, which no page alone shows
	if _, err := parentRunsOf(in.Rows, in.Parent); err != nil {
		return nil, err
	}
	dims, gr, gv, _, err := in.targets()
	if err != nil {
		return nil, err
	}
	sizes := cutPages(in.Rows, shapeColumns(in.Columns), gr, gv)
	var pages [][]byte
	first := 0
	for _, size := range sizes {
		input := pageInput{parent: in.Parent, stem: in.Stem, first: uint64(first), columns: in.Columns,
			dims: dims, rows: in.Rows[first : first+size]}
		if len(sizes) == 1 {
			input.room = headRoom
		}
		g, err := writePage(input)
		if err != nil {
			return nil, err
		}
		if len(sizes) == 1 {
			return blockOfPage(g, size), nil
		}
		pages = append(pages, g)
		first += size
	}
	return blockOfPages(pages, sizes), nil
}

// WriteBlocks writes the blocks of a long run of rows: block j holds the rows that follow the
// stem followed by RowSuffix(j), numbered from 0 (SPEC.md, section 5).
func WriteBlocks(in BlockInput) ([]*Block, error) {
	dims, gr, gv, bb, err := in.targets()
	if err != nil {
		return nil, err
	}
	// Refused of no rows as well
	if err := checkColumns(in.Columns); err != nil {
		return nil, err
	}
	if len(in.Rows) == 0 {
		return nil, nil
	}
	if _, err := parentRunsOf(in.Rows, in.Parent); err != nil {
		return nil, err
	}
	sizes := cutPages(in.Rows, shapeColumns(in.Columns), gr, gv)
	var out []*Block
	var pages [][]byte
	var pageSizes []int
	bytesIn, first, firstOfBlock := 0, 0, 0
	for _, size := range sizes {
		write := func() ([]byte, error) {
			return writePage(pageInput{
				parent: in.Parent, stem: in.Stem + RowSuffix(uint64(len(out))), first: uint64(first - firstOfBlock),
				columns: in.Columns, dims: dims, rows: in.Rows[first : first+size]})
		}
		g, err := write()
		if err != nil {
			return nil, err
		}
		if len(pages) > 0 && bytesIn+len(g) > bb {
			out = append(out, blockOfPages(pages, pageSizes))
			pages, pageSizes, bytesIn = nil, nil, 0
			firstOfBlock = first
			if g, err = write(); err != nil {
				return nil, err
			}
		}
		pages = append(pages, g)
		pageSizes = append(pageSizes, size)
		bytesIn += len(g)
		first += size
	}
	if len(pages) > 0 {
		out = append(out, blockOfPages(pages, pageSizes))
	}
	return out, nil
}

// PageSpan is where a page is in the content of a block.
type PageSpan struct {
	Rows       int
	Start, End int
}

// ReadBlockHead reads the head of the content of a block.
func ReadBlockHead(content []byte) ([]PageSpan, error) {
	r := &source{b: content}
	magic, err := r.take(4)
	if err != nil || !bytes.Equal(magic, blockMagic) {
		return nil, formatError("not a block")
	}
	v, err := r.uint()
	if err != nil {
		return nil, err
	}
	if v != Version {
		return nil, formatError("a block of the version %d", v)
	}
	count, err := r.count(2)
	if err != nil {
		return nil, err
	}
	if count < 1 {
		return nil, formatError("a block of no page")
	}
	type head struct{ rows, length uint64 }
	heads := make([]head, count)
	for k := range heads {
		if heads[k].rows, err = r.uint(); err != nil {
			return nil, err
		}
		if heads[k].length, err = r.uint(); err != nil {
			return nil, err
		}
	}
	at := r.pos
	out := make([]PageSpan, count)
	for k, h := range heads {
		if h.length > uint64(len(content)-at) {
			return nil, formatError("the pages of a block do not fill it")
		}
		out[k] = PageSpan{Rows: int(h.rows), Start: at, End: at + int(h.length)}
		at += int(h.length)
	}
	if at != len(content) {
		return nil, formatError("the pages of a block do not fill it")
	}
	return out, nil
}

// ReadBlock reads the pages of the content of a block, each as ReadPage does: the memory it takes
// grows with the bytes, not with the rows.
func ReadBlock(content []byte) ([]*Page, error) { return readBlockRuns(content, "") }

func readBlockRuns(content []byte, prefix string) ([]*Page, error) {
	spans, err := ReadBlockHead(content)
	if err != nil {
		return nil, err
	}
	out := make([]*Page, len(spans))
	for k, s := range spans {
		g, err := ReadPageRuns(content[s.Start:s.End], prefix)
		if err != nil {
			return nil, err
		}
		if g.Length != s.Rows {
			return nil, formatError("a page of other rows than the head says")
		}
		out[k] = g
	}
	if _, err := parentsOfPages(out); err != nil {
		return nil, err
	}
	return out, nil
}

// parentsOfPages returns the parents of the rows of the pages of a block, in the order of the rows,
// each once. It refuses what no writer writes: rows of a parent that do not follow each other over
// the pages, and pages of two stems.
func parentsOfPages(pages []*Page) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, g := range pages {
		for _, p := range g.Places {
			if p.Stem != pages[0].Places[0].Stem {
				return nil, formatError("pages of two stems")
			}
			if k := len(out); k > 0 && out[k-1] == p.Parent {
				continue
			}
			if seen[p.Parent] {
				return nil, formatError("rows of a parent that do not follow each other")
			}
			seen[p.Parent] = true
			out = append(out, p.Parent)
		}
	}
	return out, nil
}
