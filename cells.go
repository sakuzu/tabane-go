// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"cmp"
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The names of the cells of a page, in the order of their bytes (SPEC.md, section 4). A cell of
// a run has no string of its own: its name is a prefix and a number, and the numbers of a prefix are
// held in the order of their names, so a run of a million cells takes a few bytes for each.

// decimalDigits returns the number of decimal digits of a number.
func decimalDigits(n uint64) int {
	d := bits.Len64(n) * 1233 >> 12
	if n >= powersOfTen[d] {
		d++
	}
	return max(d, 1)
}

var powersOfTen = func() []uint64 {
	out := make([]uint64, 20)
	out[0] = 1
	for i := 1; i < len(out); i++ {
		out[i] = out[i-1] * 10
	}
	return out
}()

// compareDecimals orders two numbers up to maxSafe by their decimal digits as text.
func compareDecimals(a, b uint64) int {
	da, db := decimalDigits(a), decimalDigits(b)
	x, y := a, b
	if da < db {
		x *= powersOfTen[db-da]
	} else {
		y *= powersOfTen[da-db]
	}
	if c := cmp.Compare(x, y); c != 0 {
		return c
	}
	return cmp.Compare(da, db)
}

// numberIn returns the number a cell name is of a prefix: decimal digits as a number is written.
func numberIn(name, prefix string) (uint64, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok || rest == "" || rest[0] == '0' && len(rest) > 1 {
		return 0, false
	}
	n, err := strconv.ParseUint(rest, 10, 64)
	return n, err == nil && n <= maxSafe
}

// numberedCells holds the numbers of a prefix, each once, in the order of their names.
type numberedCells struct {
	prefix  string
	numbers []uint64
	// index holds the place in the names of the page of each number
	index []uint32
}

func (c *numberedCells) sort() {
	slices.SortFunc(c.numbers, compareDecimals)
	c.numbers = slices.Compact(c.numbers)
}

// cellList is names of cells in the order of their bytes: those with a string of their own, and
// the numbered ones of each prefix.
type cellList struct {
	plain    []string
	numbered []*numberedCells
}

// walk calls f with each name in order: of plain when list is -1, with its place in plain, and of
// the prefix of list otherwise, with its place in the numbers. The name is good until the next call.
func (l *cellList) walk(f func(name []byte, list, at int)) {
	at := make([]int, len(l.numbered))
	heads := make([][]byte, len(l.numbered))
	head := func(k int) {
		c := l.numbered[k]
		heads[k] = nil
		if at[k] < len(c.numbers) {
			heads[k] = strconv.AppendUint(append(make([]byte, 0, len(c.prefix)+20), c.prefix...), c.numbers[at[k]], 10)
		}
	}
	for k := range l.numbered {
		head(k)
	}
	plain := 0
	var scratch []byte
	for {
		best := -2
		var name []byte
		if plain < len(l.plain) {
			scratch = append(scratch[:0], l.plain[plain]...)
			best, name = -1, scratch
		}
		for k, h := range heads {
			if h != nil && (best == -2 || bytes.Compare(h, name) < 0) {
				best, name = k, h
			}
		}
		switch best {
		case -2:
			return
		case -1:
			f(name, -1, plain)
			plain++
		default:
			f(name, best, at[best])
			at[best]++
			head(best)
		}
	}
}

// cellNames is the names of the cells of a page.
type cellNames struct {
	cellList
	count int
	// plainIndex holds the place in the names of each name with a string of its own
	plainIndex map[string]uint64
	// alone is set for the names of one row, and twice when a number was given twice: one row then
	// reads its numbers from the names
	alone, twice bool
}

// prefixAt returns the place of a prefix in a list of numbered cells (-1 for none).
func prefixAt(list []*numberedCells, prefix string) int {
	for i, c := range list {
		if c.prefix == prefix {
			return i
		}
	}
	return -1
}

// numberedName returns the prefix and the number of a name, in a list of numbered cells.
func numberedName(list []*numberedCells, name string) (int, uint64, bool) {
	for i, c := range list {
		if n, ok := numberIn(name, c.prefix); ok {
			return i, n, true
		}
	}
	return 0, 0, false
}

// cellNamesOf returns the names of the cells of rows. A name of Row.Revisions that is a number of a
// prefix of a run is held with the numbers, so a name is one of them whichever way a row gives it.
func cellNamesOf(rows []Row) (*cellNames, error) {
	c := &cellNames{plainIndex: map[string]uint64{}, alone: len(rows) == 1}
	for i := range rows {
		for _, run := range rows[i].CellRuns {
			if err := checkRevision(run.Revision); err != nil {
				return nil, err
			}
			if !utf8.ValidString(run.Prefix) || run.First > maxSafe || run.Count > maxSafe-run.First {
				return nil, inputError("not a run of cells: %v", run)
			}
			k := prefixAt(c.numbered, run.Prefix)
			if k < 0 {
				k = len(c.numbered)
				c.numbered = append(c.numbered, &numberedCells{prefix: run.Prefix})
			}
			for n := run.First; n < run.First+run.Count; n++ {
				c.numbered[k].numbers = append(c.numbered[k].numbers, n)
			}
		}
	}
	nameSet := map[string]bool{}
	for i := range rows {
		for name, rev := range rows[i].Revisions {
			if err := checkRevision(rev); err != nil {
				return nil, err
			}
			if k, n, ok := numberedName(c.numbered, name); ok {
				c.numbered[k].numbers = append(c.numbered[k].numbers, n)
				continue
			}
			if !utf8.ValidString(name) {
				return nil, inputError("the name of a cell that is not UTF-8")
			}
			nameSet[name] = true
		}
	}
	c.plain = make([]string, 0, len(nameSet))
	for name := range nameSet {
		c.plain = append(c.plain, name)
	}
	sort.Strings(c.plain)
	for _, list := range c.numbered {
		given := len(list.numbers)
		list.sort()
		c.twice = c.twice || len(list.numbers) != given
		list.index = make([]uint32, len(list.numbers))
	}
	var last []byte
	twice := false
	c.walk(func(name []byte, list, at int) {
		twice = twice || c.count > 0 && bytes.Equal(name, last)
		last = append(last[:0], name...)
		if list < 0 {
			c.plainIndex[c.plain[at]] = uint64(c.count)
		} else {
			c.numbered[list].index[at] = uint32(c.count)
		}
		c.count++
	})
	if twice {
		return nil, inputError("a cell of two prefixes of runs")
	}
	return c, nil
}

// cells returns how many names are of numbers.
func (c *cellNames) cells() int {
	n := 0
	for _, list := range c.numbered {
		n += len(list.numbers)
	}
	return n
}

// bytes returns about how many bytes the names take.
func (c *cellNames) bytes() int {
	n := 0
	for _, name := range c.plain {
		n += len(name) + 2
	}
	for _, list := range c.numbered {
		n += len(list.numbers) * (len(list.prefix) + 8)
	}
	return n
}

// write writes the names.
func (c *cellNames) write(out *sink) {
	out.uint(uint64(c.count))
	c.walk(func(name []byte, _, _ int) {
		out.uint(uint64(len(name)))
		out.bytes(name)
	})
}

// indexOf returns the place in the names of a number of a list.
func (l *numberedCells) indexOf(n uint64) uint64 {
	at, _ := slices.BinarySearchFunc(l.numbers, n, compareDecimals)
	return uint64(l.index[at])
}

// eachCell calls f with the place in the names and the revision of each cell of a row, in the order
// of their names.
func (c *cellNames) eachCell(row *Row, f func(index uint64, rev Revision)) error {
	if len(row.CellRuns) == 0 && len(row.Revisions) == 0 {
		return nil
	}
	if len(c.numbered) == 0 {
		cells := make([]string, 0, len(row.Revisions))
		for name := range row.Revisions {
			cells = append(cells, name)
		}
		sort.Strings(cells)
		for _, name := range cells {
			f(c.plainIndex[name], row.Revisions[name])
		}
		return nil
	}
	own := &c.cellList
	if !c.alone {
		var err error
		if own, err = cellsOfRow(row, c.numbered); err != nil {
			return err
		}
	} else if c.twice {
		return inputError("a cell given twice in the row %s", row.ID)
	}
	runs := append([]CellRun(nil), row.CellRuns...)
	slices.SortFunc(runs, func(a, b CellRun) int {
		if c := strings.Compare(a.Prefix, b.Prefix); c != 0 {
			return c
		}
		return cmp.Compare(a.First, b.First)
	})
	own.walk(func(name []byte, list, at int) {
		if list < 0 {
			plain := own.plain[at]
			f(c.plainIndex[plain], row.Revisions[plain])
			return
		}
		prefix, n := own.numbered[list].prefix, own.numbered[list].numbers[at]
		k := sort.Search(len(runs), func(i int) bool {
			r := &runs[i]
			return r.Prefix > prefix || r.Prefix == prefix && r.First+r.Count > n
		})
		if k < len(runs) && runs[k].Prefix == prefix && runs[k].First <= n {
			f(c.numbered[list].indexOf(n), runs[k].Revision)
			return
		}
		f(c.numbered[list].indexOf(n), row.Revisions[string(name)])
	})
	return nil
}

// cellsOfRow returns the names of the cells of a row, of the prefixes of the page.
func cellsOfRow(row *Row, numbered []*numberedCells) (*cellList, error) {
	own := &cellList{}
	for _, list := range numbered {
		own.numbered = append(own.numbered, &numberedCells{prefix: list.prefix})
	}
	for _, run := range row.CellRuns {
		k := prefixAt(own.numbered, run.Prefix)
		for n := run.First; n < run.First+run.Count; n++ {
			own.numbered[k].numbers = append(own.numbered[k].numbers, n)
		}
	}
	for name := range row.Revisions {
		if k, n, ok := numberedName(own.numbered, name); ok {
			own.numbered[k].numbers = append(own.numbered[k].numbers, n)
			continue
		}
		own.plain = append(own.plain, name)
	}
	sort.Strings(own.plain)
	for _, list := range own.numbered {
		before := len(list.numbers)
		list.sort()
		if len(list.numbers) != before {
			return nil, inputError("a cell given twice in the row %s", row.ID)
		}
	}
	return own, nil
}

// cellNumber returns the number of a name of a cell, of a prefix (-1 for another name).
func cellNumber(name []byte, prefix string) int64 {
	if len(name) < len(prefix) || string(name[:len(prefix)]) != prefix {
		return -1
	}
	rest := name[len(prefix):]
	if len(rest) == 0 || len(rest) > 16 || rest[0] == '0' && len(rest) > 1 {
		return -1
	}
	n := uint64(0)
	for _, d := range rest {
		if d < '0' || d > '9' {
			return -1
		}
		n = n*10 + uint64(d-'0')
	}
	if n > maxSafe {
		return -1
	}
	return int64(n)
}

// numberedEntry is an entry of the revisions of a page, of a cell of a number: its first row, the
// rows after it, the number and the place of the entry.
type numberedEntry struct {
	row, more int32
	number    uint64
	entry     int
}

// pageCellRuns returns the runs of the cells of a prefix: the entries of the same rows and the same
// revision whose numbers follow each other are one.
func pageCellRuns(prefix string, entries []numberedEntry, revisionOf func(entry int) Revision) []PageCellRun {
	slices.SortFunc(entries, func(a, b numberedEntry) int {
		return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.more, b.more), cmp.Compare(a.number, b.number))
	})
	var out []PageCellRun
	for _, e := range entries {
		row, count, rev := int(e.row), int(e.more)+1, revisionOf(e.entry)
		if n := len(out); n > 0 {
			last := &out[n-1]
			if last.FirstRow == row && last.RowCount == count && last.First+last.Count == e.number && last.Revision == rev {
				last.Count++
				continue
			}
		}
		out = append(out, PageCellRun{row, count, CellRun{Prefix: prefix, First: e.number, Count: 1, Revision: rev}})
	}
	slices.SortFunc(out, func(a, b PageCellRun) int {
		return cmp.Or(cmp.Compare(a.FirstRow, b.FirstRow), cmp.Compare(a.First, b.First))
	})
	return out
}

// longestRuns puts the runs of the cells of a row, all of one prefix, in the order of their numbers,
// and makes those that follow each other with the same revision one.
func longestRuns(runs []CellRun) []CellRun {
	if len(runs) < 2 {
		return runs
	}
	slices.SortFunc(runs, func(a, b CellRun) int { return cmp.Compare(a.First, b.First) })
	out := runs[:1]
	for _, run := range runs[1:] {
		if last := &out[len(out)-1]; last.First+last.Count == run.First && last.Revision == run.Revision {
			last.Count += run.Count
			continue
		}
		out = append(out, run)
	}
	return out
}
