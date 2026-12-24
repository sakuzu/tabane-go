// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sakuzu/tabane-go/value"
)

// The tests of the memory a read takes: a page of a few bytes may say a million rows.

const testOrigin = "1AAAAAAAAAAAA"

// allocated returns the bytes f allocates in all, those it drops included.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// smallPage is a page of rows of one run of ids, of columns of one value every row holds and of cells
// each of one entry over every row; with keys, it writes the key of each row after a stem.
type smallPage struct {
	rows, columns int
	cells         []string
	stem          string
	keys          bool
}

func (p smallPage) bytes() []byte {
	out := &sink{}
	out.uint(uint64(p.rows))
	out.uint(1)

	out.bytes(binary.BigEndian.AppendUint64(nil, originNumber(testOrigin)))
	// The ids
	out.uint(1)
	out.uint(1)
	out.uint(1)
	out.uint(uint64(p.rows))
	// The places
	out.uint(1)
	out.uint(uint64(p.rows))
	out.str("")
	if p.keys {
		out.byte1(keysOfRows)
		out.str(p.stem)
		for i := range p.rows {
			out.uint(uint64(1 + i%2))
		}
	} else {
		out.byte1(keysFollow)
		out.str(p.stem)
		out.uint(0)
	}
	// Nothing of what created the rows, and no deleted row
	out.byte1(0)
	out.byte1(0)
	out.uint(uint64(p.columns))
	for k := range p.columns {
		out.str(fmt.Sprintf("c%04d", k))
		out.byte1(byte(slices.Index(columnTypes[:], ValueColumn)))
		out.byte1(0)
		out.uint(1)
		out.run(value.MustEncode(nil))
	}
	cells := slices.Sorted(slices.Values(p.cells))
	out.uint(uint64(len(cells)))
	for _, name := range cells {
		out.str(name)
	}
	out.uint(uint64(len(cells)))
	for k := range cells {
		out.uint(0)
		out.uint(uint64(p.rows - 1))
		out.uint(uint64(k))
		out.uint(1)
		out.uint(0)
		out.uint(1)
	}
	return out.finish()
}

// blockOf is the content of a block of the same page, count times.
func blockOf(page []byte, rows, count int) []byte {
	out := &sink{}
	out.bytes(blockMagic)
	out.uint(Version)
	out.uint(uint64(count))
	for range count {
		out.uint(uint64(rows))
		out.uint(uint64(len(page)))
	}
	for range count {
		out.bytes(page)
	}
	return out.finish()
}

func names(prefix string, count, step int) []string {
	out := make([]string, count)
	for k := range out {
		out[k] = fmt.Sprintf("%s%d", prefix, k*step)
	}
	return out
}

// TestMemoryOfPages holds that a page takes memory as its bytes, whatever the rows it says.
func TestMemoryOfPages(t *testing.T) {
	const rows = MaxPageRows
	for _, c := range []struct {
		name   string
		page   smallPage
		prefix string
		most   uint64
	}{
		{"no column", smallPage{rows: rows}, "", 1 << 20},
		{"cells", smallPage{rows: rows, cells: names("n", 8, 1)}, "", 1 << 20},
		{"many cells", smallPage{rows: rows, cells: names("n", 300, 1)}, "", 1 << 20},
		{"runs of cells", smallPage{rows: rows, cells: names("n", 300, 1)}, "n", 1 << 20},
		{"runs of one cell", smallPage{rows: rows, cells: names("n", 300, 2)}, "n", 1 << 20},
		{"columns of one value", smallPage{rows: rows, columns: 64}, "", 1 << 20},
		{"keys of a long stem", smallPage{rows: 30000, stem: strings.Repeat("s", 30000), keys: true}, "", 8 << 20},
	} {
		b := c.page.bytes()
		var g *Page
		var err error
		if got := allocated(func() { g, err = ReadPageRuns(b, c.prefix) }); got > c.most {
			t.Errorf("%s: a page of %d bytes takes %d", c.name, len(b), got)
		}
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if g.Length != c.page.rows {
			t.Fatalf("%s: %d rows", c.name, g.Length)
		}
	}
}

// TestMemoryOfPagesCutShort holds that nothing is made for rows that have no byte.
func TestMemoryOfPagesCutShort(t *testing.T) {
	keys := smallPage{rows: MaxPageRows, keys: true}.bytes()
	// The page ends with a byte per key and 5 bytes of what follows them: the first key is left
	keys = keys[:len(keys)-5-MaxPageRows+1]
	plain := smallPage{rows: MaxPageRows}.bytes()
	// The last 3 bytes are the numbers of its columns, of its cells and of their entries
	columnOf := func(column ...byte) []byte {
		return append(append(plain[:len(plain)-3:len(plain)-3], 1, 1, 'c'), column...)
	}
	for name, b := range map[string][]byte{
		"keys":           keys,
		"a value column": columnOf(byte(slices.Index(columnTypes[:], ValueColumn)), 1, 1, 1, 0),
		"a shape column": columnOf(byte(slices.Index(columnTypes[:], ShapeColumn)), 0, 1, 0, 0),
	} {
		var err error
		if got := allocated(func() { _, err = ReadPage(b) }); got > 1<<20 {
			t.Errorf("%s: a page of %d bytes takes %d", name, len(b), got)
		}
		if !errors.Is(err, ErrUnsupportedFormat) || !strings.Contains(err.Error(), "end early") {
			t.Errorf("%s: the error %v", name, err)
		}
	}
}

// TestMemoryOfManifestEntry holds that the entry of a block without shapes makes nothing per row, with
// a named column too.
func TestMemoryOfManifestEntry(t *testing.T) {
	const pages = 20
	page := smallPage{rows: MaxPageRows, columns: 1}
	// An entry reads the pages alone, not the keys of the rows of one after those of another
	content := blockOf(page.bytes(), page.rows, pages)
	for _, named := range []*NamedColumn{nil, {Name: "c0000"}} {
		var e *ManifestEntry
		var err error
		if got := allocated(func() { e, err = ManifestEntryOf(content, named) }); got > 1<<20 {
			t.Errorf("a block of %d bytes takes %d", len(content), got)
		}
		if err != nil {
			t.Fatal(err)
		}
		if e.RowCount != pages*MaxPageRows || named != nil && len(e.Extents) != 1 {
			t.Fatalf("the entry %+v", e)
		}
	}
}

// TestMemoryOfSharedValues holds that rows of one value share it, but for the arrays and the objects
// of Rows, which are of each row.
func TestMemoryOfSharedValues(t *testing.T) {
	const count = 5000
	text := strings.Repeat("x", 30000)
	list := make([]value.Value, 3000)
	for k := range list {
		list[k] = float64(k)
	}
	rowsOf := func(n int) *Page {
		rows := make([]Row, n)
		for i := range rows {
			rows[i] = Row{ID: FormatID(testOrigin, uint64(i+1)), Values: map[string]any{
				"o": map[string]value.Value{"list": list, "text": text}, "v": list}}
		}
		b, err := WriteBlock(BlockInput{Columns: map[string]ColumnType{"o": StructColumn, "v": ValueColumn}, Rows: rows, TargetRows: count})
		if err != nil {
			t.Fatal(err)
		}
		pages, err := ReadBlock(b.Content)
		if err != nil {
			t.Fatal(err)
		}
		return pages[0]
	}
	g := rowsOf(count)
	var flat []Row
	var err error
	if got := allocated(func() { flat, err = g.FlatRows() }); got > 32<<20 {
		t.Errorf("the flat rows take %d", got)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"o", "v"} {
		if !reflect.DeepEqual(flat[0].Values[name], flat[count-1].Values[name]) {
			t.Fatalf("other values of %s", name)
		}
	}
	rows, err := rowsOf(2).Rows()
	if err != nil {
		t.Fatal(err)
	}
	rows[0].Values["v"].([]value.Value)[0] = "changed"
	rows[0].Values["o"].(map[string]value.Value)["list"].([]value.Value)[0] = "changed"
	if rows[1].Values["v"].([]value.Value)[0] != float64(0) ||
		rows[1].Values["o"].(map[string]value.Value)["list"].([]value.Value)[0] != float64(0) {
		t.Fatal("two rows of Rows share a list")
	}
}

// TestMemoryOfFiles holds that a file makes nothing for a length its bytes cannot give, and that a
// part that compresses best still reads.
func TestMemoryOfFiles(t *testing.T) {
	out := &sink{}
	out.bytes(fileMagic)
	out.uint(1)
	out.byte1(partZstd)
	out.uint(512 << 20)
	out.uint(4)
	out.uint(0)
	out.bytes([]byte{0x28, 0xb5, 0x2f, 0xfd})
	var err error
	if got := allocated(func() { _, err = Unpack(out.finish()) }); got > 1<<20 {
		t.Errorf("a file of %d bytes takes %d", len(out.b), got)
	}
	if !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("the error %v", err)
	}
	zeros := make([]byte, 64<<20)
	file, err := Pack(zeros, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Unpack(file)
	if err != nil || !bytes.Equal(got, zeros) {
		t.Fatalf("%d zeros in %d bytes: %v", len(zeros), len(file), err)
	}
}

// TestCellsOfRows holds the revisions of a page as runs of rows, and that the rows read back are those
// written: runs that overlap, end within the rows and are of one row.
func TestCellsOfRows(t *testing.T) {
	revs := []Revision{{1, testOrigin, 1}, {2, testOrigin, 1}}
	// The cells each row holds, by the revision of each
	given := []map[string]int{
		{"a": 0, "n9": 0, "n10": 0, "n11": 0, "n20": 0},
		{"a": 0, "n9": 0, "n10": 0, "n11": 0},
		{"a": 1, "b": 0, "n9": 0, "n10": 1, "n11": 0},
		{},
		{"a": 1, "b": 0, "n12": 0, "n10": 1, "n11": 1},
	}
	rows := make([]Row, len(given))
	for i, cells := range given {
		rows[i] = Row{ID: FormatID(testOrigin, uint64(i+1)), Values: map[string]any{"v": "x"}}
		for name, rev := range cells {
			if rows[i].Revisions == nil {
				rows[i].Revisions = map[string]Revision{}
			}
			rows[i].Revisions[name] = revs[rev]
		}
	}
	block, err := WriteBlock(BlockInput{Columns: map[string]ColumnType{"v": ValueColumn}, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	spans, err := ReadBlockHead(block.Content)
	if err != nil {
		t.Fatal(err)
	}
	page := block.Content[spans[0].Start:spans[0].End]
	plain, err := ReadPage(page)
	if err != nil {
		t.Fatal(err)
	}
	held, err := ReadPageRuns(page, "n")
	if err != nil {
		t.Fatal(err)
	}
	wantCells := []CellRevision{{0, 2, "a", revs[0]}, {2, 1, "a", revs[1]}, {2, 1, "b", revs[0]},
		{4, 1, "a", revs[1]}, {4, 1, "b", revs[0]}}
	if !reflect.DeepEqual(held.Revisions, wantCells) {
		t.Errorf("the revisions %v", held.Revisions)
	}
	if n := len(plain.Revisions); n != 13 || plain.CellRuns != nil {
		t.Errorf("%d revisions of the cells by name", n)
	}
	run := func(first, count uint64, rev int) CellRun { return CellRun{"n", first, count, revs[rev]} }
	wantRuns := []PageCellRun{{0, 3, run(9, 1, 0)}, {0, 2, run(10, 1, 0)}, {0, 3, run(11, 1, 0)}, {0, 1, run(20, 1, 0)},
		{2, 1, run(10, 1, 1)}, {4, 1, run(10, 2, 1)}, {4, 1, run(12, 1, 0)}}
	if !reflect.DeepEqual(held.CellRuns, wantRuns) {
		t.Errorf("the runs of cells %v", held.CellRuns)
	}
	for _, g := range []*Page{plain, held} {
		got, err := g.Rows()
		if err != nil {
			t.Fatal(err)
		}
		for i := range got {
			if !reflect.DeepEqual(got[i].Revisions, rows[i].Revisions) {
				t.Errorf("the revisions of the row %d: %v", i, got[i].Revisions)
			}
		}
	}
	flat, err := held.FlatRows()
	if err != nil {
		t.Fatal(err)
	}
	wantFlat := [][]CellRun{{run(9, 3, 0), run(20, 1, 0)}, {run(9, 3, 0)}, {run(9, 1, 0), run(10, 1, 1), run(11, 1, 0)},
		nil, {run(10, 2, 1), run(12, 1, 0)}}
	for i := range flat {
		if !reflect.DeepEqual(flat[i].CellRuns, wantFlat[i]) {
			t.Errorf("the runs of the row %d: %v", i, flat[i].CellRuns)
		}
	}
}

// TestCellsOfRandomRows holds the same of many rows of cells taken at random, by both reads.
func TestCellsOfRandomRows(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 5))
		rows := make([]Row, 1+r.IntN(40))
		for i := range rows {
			rows[i] = Row{ID: FormatID(testOrigin, uint64(i+1)), Values: map[string]any{"v": "x"}}
			for k := range 14 {
				if r.IntN(3) > 0 {
					if rows[i].Revisions == nil {
						rows[i].Revisions = map[string]Revision{}
					}
					rows[i].Revisions[fmt.Sprintf("n%d", k)] = Revision{uint64(r.IntN(4) / 3), testOrigin, 1}
				}
			}
		}
		block, err := WriteBlock(BlockInput{Columns: map[string]ColumnType{"v": ValueColumn}, Rows: rows})
		if err != nil {
			t.Fatal(err)
		}
		spans, err := ReadBlockHead(block.Content)
		if err != nil {
			t.Fatal(err)
		}
		held, err := ReadPageRuns(block.Content[spans[0].Start:spans[0].End], "n")
		if err != nil {
			t.Fatal(err)
		}
		got, err := held.Rows()
		if err != nil {
			t.Fatal(err)
		}
		flat, err := held.FlatRows()
		if err != nil {
			t.Fatal(err)
		}
		for i := range rows {
			if !reflect.DeepEqual(got[i].Revisions, rows[i].Revisions) {
				t.Fatalf("seed %d: the revisions of the row %d", seed, i)
			}
			if want, _ := runsOf(rows[i].Revisions, "n"); !reflect.DeepEqual(flat[i].CellRuns, want) {
				t.Fatalf("seed %d: the runs of the row %d: %v, not %v", seed, i, flat[i].CellRuns, want)
			}
		}
	}
}
