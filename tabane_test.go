// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sakuzu/tabane-go/value"
)

func TestIDsAndSuffixes(t *testing.T) {
	for _, o := range []string{"0000000000000", "1AAAAAAAAAAAA", "FZZZZZZZZZZZZ"} {
		if got := originText(originNumber(o)); got != o {
			t.Fatalf("%s read back as %s", o, got)
		}
	}
	if got := FormatID("1AAAAAAAAAAAA", 42); got != "1AAAAAAAAAAAA-1A" {
		t.Fatal(got)
	}
	for _, bad := range []string{"1AAAAAAAAAAAA-01A", "1AAAAAAAAAAAA-0", "1AAAAAAAAAAAA-80000000000", "GAAAAAAAAAAAA-1"} {
		if _, _, ok := ParseID(bad); ok {
			t.Fatalf("%s read as an id", bad)
		}
	}
	cases := map[uint64]string{0: "11", 60: "1z", 61: "221", 3720: "2zz", 3721: "3211", 226981: "42111"}
	for i, s := range cases {
		if RowSuffix(i) != s {
			t.Fatalf("the suffix of %d is %s, want %s", i, RowSuffix(i), s)
		}
	}
}

func TestIntegersAndFloats(t *testing.T) {
	s := &sink{}
	values := []int64{0, 1, 63, 64, -64, 1 << 40, -(1<<53 - 1), 1<<53 - 1}
	for _, v := range values {
		s.int(v)
		if v >= 0 {
			s.uint(uint64(v))
		}
	}
	r := &source{b: s.finish()}
	for _, v := range values {
		if got, err := r.int(); err != nil || got != v {
			t.Fatalf("%d read back as %d (%v)", v, got, err)
		}
		if v >= 0 {
			if got, err := r.uint(); err != nil || got != uint64(v) {
				t.Fatalf("%d read back as %d (%v)", v, got, err)
			}
		}
	}
	if _, err := (&source{b: []byte{0x80, 0}}).uint(); err == nil {
		t.Fatal("an integer not in its fewest bytes was read")
	}

	// 0.1 + 0.2 as float64 values (a constant expression is exact: 0.3)
	tenth, fifth := 0.1, 0.2
	notDecimal := tenth + fifth
	rng := rand.New(rand.NewPCG(1, 2))
	floats := []float64{0, math.Copysign(0, -1), 1, 1, math.SmallestNonzeroFloat64,
		-math.MaxFloat64, math.Inf(1), padNaN, 139.767125, notDecimal}
	for k := 0; k < 2000; k++ {
		floats = append(floats, (rng.Float64()-0.5)*math.Pow(10, float64(rng.IntN(20))))
	}
	x := newXorSink()
	for _, v := range floats {
		x.put(v)
	}
	xs := newXorSource(x.finish())
	for _, v := range floats {
		got, err := xs.get()
		if err != nil || math.Float64bits(got) != math.Float64bits(v) {
			t.Fatalf("%v read back as %v (%v)", v, got, err)
		}
	}
	if !xs.finished() {
		t.Fatal("bytes are left")
	}
	if k, ok := decimalAt(139.767125, 6); !ok || k != 139767125 {
		t.Fatal(k, ok)
	}
	if fewestDecimals(notDecimal) != -1 || fewestDecimals(math.Copysign(0, -1)) != -1 {
		t.Fatal("a float read as decimal")
	}
}

func square(x, y float64) Shape {
	ring := []any{[]float64{x, y}, []float64{x + 1, y}, []float64{x + 1, y + 1}, []float64{x, y}}
	return Shape{Name: "Polygon", Depth: 2, Points: []any{ring}}
}

var testColumns = map[string]ColumnType{"geometry": ShapeColumn, "hidden": FlagColumn,
	"style": ValueColumn, "properties": StructColumn}

func TestBlocksReadBack(t *testing.T) {
	var rows []Row
	for i := 0; i < 50; i++ {
		rows = append(rows, Row{
			ID: FormatID("1AAAAAAAAAAAA", uint64(i+1)),
			Values: map[string]any{
				"geometry":   square(float64(i)*0.5, 0.25),
				"hidden":     i%3 == 0,
				"style":      map[string]value.Value{},
				"properties": map[string]value.Value{"n": float64(i), "s": "x"},
			},
		})
	}
	blocks, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Columns: testColumns, Rows: rows, TargetRows: 8, TargetBytes: 300})
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) < 2 {
		t.Fatalf("%d blocks", len(blocks))
	}
	i := 0
	for j, b := range blocks {
		caches := []Cache{{Part: 1, Name: "z", Content: []byte{1}}, {Part: 1, Name: "a", Content: bytes.Repeat([]byte{2}, 100)}}
		file, err := PackBlock(b, caches, true)
		if err != nil {
			t.Fatal(err)
		}
		content, err := Unpack(file)
		if err != nil || !bytes.Equal(content, b.Content) {
			t.Fatal(err)
		}
		pages, got, err := ReadBlockFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Name != "a" || got[1].Name != "z" || !bytes.Equal(got[0].Content, caches[1].Content) {
			t.Fatalf("block %d: caches %+v", j, got)
		}
		if pages[0].Places[0].Stem != "V"+RowSuffix(uint64(j)) || pages[0].Places[0].First != 0 {
			t.Fatalf("block %d: %+v", j, pages[0].Places)
		}
		for _, g := range pages {
			out, err := g.Rows()
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range out {
				_, hidden := r.Values["hidden"]
				shape, _ := r.Values["geometry"].(Shape)
				props, _ := r.Values["properties"].(map[string]value.Value)
				if r.ID != rows[i].ID || props["n"] != float64(i) || hidden != (i%3 == 0) || shape.Name != "Polygon" {
					t.Fatalf("row %d read back as %+v", i, r)
				}
				i++
			}
		}
	}
	if i != len(rows) {
		t.Fatalf("%d rows read back", i)
	}

	// Rows it cannot write
	bad := func(values map[string]any, columns map[string]ColumnType) {
		t.Helper()
		row := Row{ID: FormatID("1AAAAAAAAAAAA", 1), Values: values}
		if _, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Columns: columns, Rows: []Row{row}}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("wrote %v: %v", values, err)
		}
	}
	bad(map[string]any{"other": 1.0}, testColumns)
	bad(map[string]any{"hidden": 1.0}, testColumns)
	bad(map[string]any{"properties": []any{}}, testColumns)
	bad(map[string]any{"geometry": Shape{Depth: 4, Points: []float64{1, 2}}}, testColumns)
	bad(map[string]any{"geometry": Shape{Depth: 1, Points: []float64{1, 2}}}, testColumns)
	bad(map[string]any{"geometry": Shape{Points: []float64{1, 2}}, "z": Shape{Points: []float64{1, 2}}},
		map[string]ColumnType{"geometry": ShapeColumn, "z": ShapeColumn})
	bad(map[string]any{}, map[string]ColumnType{"a": "list"})
	if _, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Columns: testColumns, Dimensions: XY,
		Rows: []Row{{ID: FormatID("1AAAAAAAAAAAA", 1), Values: map[string]any{"geometry": Shape{Points: []float64{1, 2, 3}}}}}}); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}

	// Bytes a writer never writes
	b := blocks[0].Content
	for _, bad := range [][]byte{b[:len(b)-1], append(append([]byte{}, b...), 0), append([]byte("XXXX"), b[4:]...)} {
		if _, err := ReadBlock(bad); !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatalf("read bytes a writer never writes: %v", err)
		}
	}
	if _, err := Unpack([]byte("TBNF\x01\x00\x05\x05\x00abc")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatal(err)
	}
	if _, err := PackBlock(blocks[0], []Cache{{Part: 0, Name: "a"}}, false); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
	if _, err := PackBlock(blocks[0], []Cache{{Part: 1, Name: ""}}, false); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
}

func TestValuesOfEveryKind(t *testing.T) {
	d, _ := value.ParseDate("2026-10-16")
	at, _ := value.ParseDateTime("2026-10-16T09:30:00")
	area, _ := value.ParseDecimal("1.10")
	props := map[string]value.Value{
		"day": d, "at": at, "area": area, "raw": value.Bytes{1, 2},
		"osm":    value.BigInteger{Magnitude: 1 << 60},
		"target": map[string]value.Value{"recordId": value.Reference{ID: "1AAAAAAAAAAAA-1A"}},
		"nan":    math.NaN(), "up": math.Inf(1), "down": math.Inf(-1), "neg": math.Copysign(0, -1),
	}
	rows := []Row{{ID: FormatID("1AAAAAAAAAAAA", 1), Values: map[string]any{"properties": props, "style": nil}}}
	blocks, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Columns: testColumns, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ReadBlock(blocks[0].Content)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pages[0].Rows()
	if err != nil {
		t.Fatal(err)
	}
	back := out[0].Values["properties"].(map[string]value.Value)
	if !value.Same(map[string]value.Value(back), map[string]value.Value(props)) {
		t.Fatalf("read back as %#v", back)
	}
	if math.Float64bits(back["nan"].(float64)) != 0x7ff8000000000000 {
		t.Fatal("the bits of NaN")
	}
	// A nil of a value column is the value null
	if v, ok := out[0].Values["style"]; !ok || v != nil {
		t.Fatalf("the style read back as %v", v)
	}
}

func TestSuffixesReadBack(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	rows := []uint64{0, 60, 61, 3720, 3721, maxSafe - 1}
	for k := 0; k < 2000; k++ {
		rows = append(rows, rng.Uint64N(maxSafe))
	}
	for _, i := range rows {
		if got, ok := rowOfSuffix(RowSuffix(i)); !ok || got != i {
			t.Fatalf("the suffix of %d read back as %d (%v)", i, got, ok)
		}
	}
	// A row a key cannot number, and what is no suffix: no digits, a 0, digits of another number,
	// a first digit of 0, more than a uint holds
	for _, s := range []string{RowSuffix(maxSafe), "", "1", "10", "111", "2", "211", "9zzzzzzzzz", "Azzzzzzzzzz", "1あ"} {
		if got, ok := rowOfSuffix(s); ok {
			t.Fatalf("%q read as the suffix of %d", s, got)
		}
	}
}

// keyRows are rows of the keys given, of the ids from 1 of one origin.
func keyRows(keys ...string) []Row {
	rows := make([]Row, len(keys))
	for i, key := range keys {
		rows[i] = Row{ID: FormatID("1AAAAAAAAAAAA", uint64(i+1)), Key: key}
	}
	return rows
}

func TestKeysOfRows(t *testing.T) {
	read := func(t *testing.T, head string, rows []Row) *Page {
		t.Helper()
		b, err := WriteBlock(BlockInput{Parent: "L", Stem: head, Rows: rows})
		if err != nil {
			t.Fatal(err)
		}
		g, err := ReadBlock(b.Content)
		if err != nil {
			t.Fatal(err)
		}
		if len(g) != 1 {
			t.Fatalf("%d pages", len(g))
		}
		return g[0]
	}
	same := func(t *testing.T, g *Page, want ...string) {
		t.Helper()
		got := g.Keys()
		out, err := g.Rows()
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) || len(out) != len(want) {
			t.Fatalf("the keys %q, want %q", got, want)
		}
		for i := range want {
			if got[i] != want[i] || out[i].Key != want[i] {
				t.Fatalf("the keys %q and %q, want %q", got, out[i].Key, want)
			}
		}
	}

	// Rows without a key of their own, and keys that follow each other: the form 0
	g := read(t, "V", keyRows("", "", ""))
	if g.Places[0].keys != nil || g.Places[0].First != 0 {
		t.Fatalf("%+v", g.Places)
	}
	same(t, g, "V11", "V12", "V13")
	g = read(t, "V", keyRows("V"+RowSuffix(70), "V"+RowSuffix(71)))
	if g.Places[0].keys != nil || g.Places[0].First != 70 {
		t.Fatalf("%+v", g.Places)
	}
	same(t, g, "V"+RowSuffix(70), "V"+RowSuffix(71))

	// Numbers with a gap, and keys of their own: the form 1, which keeps the head
	g = read(t, "V", keyRows("V11", "V13"))
	if g.Places[0].keys == nil || g.Places[0].Stem != "V" || g.Places[0].Parent != "L" || g.Places[0].First != 0 {
		t.Fatalf("%+v", g.Places)
	}
	same(t, g, "V11", "V13")
	same(t, read(t, "V", keyRows("A", "", "あ")), "A", "V12", "あ")
	same(t, read(t, "", keyRows("x", "12")), "x", "12")

	// The rows read back, written again, are the same bytes
	rows := keyRows("A", "", "V1z", "V221x")
	first, err := WriteBlock(BlockInput{Parent: "L", Stem: "V", Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	g = read(t, "V", rows)
	back, err := g.Rows()
	if err != nil {
		t.Fatal(err)
	}
	again, err := WriteBlock(BlockInput{Parent: "L", Stem: "V", Rows: back})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Content, again.Content) {
		t.Fatal("the rows read back write other bytes")
	}

	// The keys of a long run: a row without a key is numbered in its block
	long := keyRows("A", "", "", "")
	blocks, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Rows: long, TargetRows: 2, TargetBytes: 1})
	if err != nil || len(blocks) != 2 {
		t.Fatal(len(blocks), err)
	}
	groups, err := ReadBlock(blocks[1].Content)
	if err != nil {
		t.Fatal(err)
	}
	same(t, groups[0], "V1211", "V1212")

	// The entry says the keys of the first and the last row
	e, err := ManifestEntryOf(blocks[0].Content, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.KeyRange, KeyRange{[]string{"L"}, "A", "V1112"}) {
		t.Fatalf("%+v", e.KeyRange)
	}

	if _, err := WriteBlock(BlockInput{Parent: "L", Stem: "V", Rows: keyRows("\xff")}); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
}

// TestParentsOfRows holds that rows of many parents read back under theirs whatever the cuts, and
// what the writer and the reader refuse of them.
func TestParentsOfRows(t *testing.T) {
	rnd := rand.New(rand.NewPCG(24, 1))
	for round := range 60 {
		var rows []Row
		for p := range 1 + rnd.IntN(40) {
			parent := fmt.Sprintf("g%d", p)
			if p == 0 && round%2 == 1 {
				parent = ""
			}
			number := rnd.Uint64N(200)
			for range 1 + rnd.IntN(12) {
				number += 1 + rnd.Uint64N(2)
				key := "V" + RowSuffix(number)
				if rnd.IntN(20) == 0 {
					key += "x"
				}
				rows = append(rows, Row{ID: FormatID("1AAAAAAAAAAAA", uint64(len(rows)+1)), Parent: parent, Key: key,
					Values: map[string]any{}})
			}
		}
		in := BlockInput{Stem: "V", Rows: rows, TargetRows: 1 + rnd.IntN(30), TargetBytes: 200 + 20*round}
		blocks, err := WriteBlocks(in)
		if err != nil {
			t.Fatal(err)
		}
		var back []Row
		for _, b := range blocks {
			pages, err := ReadBlock(b.Content)
			if err != nil {
				t.Fatal(err)
			}
			var own []Row
			for _, g := range pages {
				out, err := g.Rows()
				if err != nil {
					t.Fatal(err)
				}
				own = append(own, out...)
			}
			var parents []string
			for _, r := range own {
				if !slices.Contains(parents, r.Parent) {
					parents = append(parents, r.Parent)
				}
			}
			e, err := ManifestEntryOf(b.Content, nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := (KeyRange{parents, own[0].Key, own[len(own)-1].Key}); !reflect.DeepEqual(e.KeyRange, want) {
				t.Fatalf("round %d: %+v, want %+v", round, e.KeyRange, want)
			}
			back = append(back, own...)
		}
		if !reflect.DeepEqual(back, rows) {
			t.Fatalf("round %d: other rows read back", round)
		}
		in.Rows = back
		again, err := WriteBlocks(in)
		if err != nil || !reflect.DeepEqual(again, blocks) {
			t.Fatalf("round %d: the rows read back write other bytes (%v)", round, err)
		}
	}

	parents := func(of ...string) []Row {
		rows := keyRows("k1", "k2", "k3")[:len(of)]
		for i, p := range of {
			rows[i].Parent = p
		}
		return rows
	}
	// A row of the empty string is under the parent of the input
	b, err := WriteBlock(BlockInput{Parent: "L", Stem: "V", Rows: parents("", "L", "M")})
	if err != nil {
		t.Fatal(err)
	}
	if g, err := ReadBlock(b.Content); err != nil || len(g[0].Places) != 2 || g[0].Places[0].Parent != "L" || g[0].Places[0].Rows != 2 {
		t.Fatalf("%+v, %v", g, err)
	}
	keyless := parents("a", "b")
	keyless[0].Key = ""
	for name, rows := range map[string][]Row{
		"rows of a parent apart":                 parents("a", "b", "a"),
		"a row of two parents without a key":     keyless,
		"a parent that is not UTF-8":             parents("\xff"),
		"a second parent that is not UTF-8":      parents("a", "\xff"),
		"rows of the parent of the input, apart": parents("L", "b", ""),
	} {
		// The rows are in one page, in two pages and in two blocks
		for _, in := range []BlockInput{{}, {TargetRows: 1}, {TargetRows: 1, TargetBytes: 1}} {
			in.Parent, in.Stem, in.Rows = "L", "V", rows
			if _, err := WriteBlocks(in); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("%s: WriteBlocks: %v", name, err)
			}
			if _, err := WriteBlock(in); !errors.Is(err, ErrInvalidInput) {
				t.Errorf("%s: WriteBlock: %v", name, err)
			}
		}
	}

	// A file of the parts of a block that has the rows of a parent apart
	page := func(parent string) []byte {
		g, err := writePage(pageInput{parent: parent, stem: "V", rows: keyRows("k")})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	bad := blockOfPages([][]byte{page("a"), page("b"), page("a")}, []int{1, 1, 1})
	file, err := PackBlock(bad, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadBlockFile(file); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("read a file of rows of a parent apart: %v", err)
	}
	if _, err := ManifestEntryOf(bad.Content, nil); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("the entry of rows of a parent apart: %v", err)
	}
}

// TestNamedColumn holds that the named column of a manifest is a value column, and that a named
// column no row holds a value of puts every row in the one box.
func TestNamedColumn(t *testing.T) {
	rows := []Row{{ID: FormatID("1AAAAAAAAAAAA", 1), Values: map[string]any{"at": Shape{Points: []any{1.0, 2.0}}}}}
	b, err := WriteBlock(BlockInput{Columns: map[string]ColumnType{"at": ShapeColumn}, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ManifestEntryOf(b.Content, &NamedColumn{Name: "at"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("a named shape column: %v", err)
	}
	e, err := ManifestEntryOf(b.Content, &NamedColumn{Name: "from"})
	if err != nil || e.Extents != nil || len(e.Extent) != 2 || *e.Extent[0] != (Interval{1, 1}) {
		t.Fatalf("%+v %v", e, err)
	}
}

func TestIDRanges(t *testing.T) {
	const a, b = "1AAAAAAAAAAAA", "F000000000001"
	var rows []Row
	for _, id := range []struct {
		origin string
		number uint64
	}{{b, 9}, {a, 7}, {a, 3}, {b, 2}, {a, 4}} {
		rows = append(rows, Row{ID: FormatID(id.origin, id.number)})
	}
	blocks, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Rows: rows, TargetRows: 2})
	if err != nil || len(blocks) != 1 {
		t.Fatal(len(blocks), err)
	}
	e, err := ManifestEntryOf(blocks[0].Content, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []IDRange{{a, 3, 7, 3}, {b, 2, 9, 2}}
	if len(e.IDs) != 2 || e.IDs[0] != want[0] || e.IDs[1] != want[1] {
		t.Fatalf("%+v", e.IDs)
	}
	content, err := WriteManifest(&Manifest{CoordinateSystem: "plane", Blocks: []ManifestEntry{*e}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ReadManifest(content)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Blocks[0].IDs; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("%+v", got)
	}

	// Ranges a writer never writes
	for _, ids := range [][]IDRange{
		{{b, 2, 9, 2}, {a, 3, 7, 3}},
		{{a, 3, 7, 3}, {a, 8, 9, 1}},
		{{a, 0, 7, 3}},
		{{a, 7, 3, 3}},
		{{a, 3, 7, 0}},
		{{"not one", 3, 7, 3}},
	} {
		bad := *e
		bad.IDs = ids
		content, err := WriteManifest(&Manifest{CoordinateSystem: "plane", Blocks: []ManifestEntry{bad}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadManifest(content); !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatalf("read the ranges %+v: %v", ids, err)
		}
	}
	// An item of ids has four members: the manifest is read with four and refused with three
	for _, c := range []struct {
		item []value.Value
		read bool
	}{
		{[]value.Value{a, 3.0, 3.0, 1.0}, true},
		{[]value.Value{a, 3.0, 3.0}, false},
	} {
		v := e.value().(map[string]value.Value)
		v["ids"] = []value.Value{c.item}
		body, err := value.Encode(map[string]value.Value{
			"tabane":           1.0,
			"coordinateSystem": map[string]value.Value{"system": "plane"},
			"partition":        map[string]value.Value{"type": "order"},
			"blocks":           []value.Value{v},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = ReadManifest(append([]byte("TBNM"), body...))
		if c.read && err != nil || !c.read && !errors.Is(err, ErrUnsupportedFormat) {
			t.Fatalf("read ids of %d members: %v", len(c.item), err)
		}
	}
}

func TestCodec(t *testing.T) {
	var rows []Row
	for i := 0; i < 200; i++ {
		rows = append(rows, Row{ID: FormatID("1AAAAAAAAAAAA", uint64(i+1)),
			Values: map[string]any{"geometry": square(float64(i), 1), "style": "a long value of the row, the same in every row"}})
	}
	blocks, err := WriteBlocks(BlockInput{Parent: "L", Stem: "V", Columns: testColumns, Rows: rows, TargetRows: 50})
	if err != nil {
		t.Fatal(err)
	}
	b := blocks[0]
	caches := []Cache{{Part: 1, Name: "a", Content: bytes.Repeat([]byte{7}, 500)}}

	for _, options := range []CodecOptions{
		{},
		{Encoders: 1},
		{WindowBytes: 1 << 16},
		{Decoders: 1},
		{Encoders: 2, WindowBytes: 1 << 10, Decoders: 2},
	} {
		c, err := NewCodec(options)
		if err != nil {
			t.Fatalf("%+v: %v", options, err)
		}
		file, err := c.PackBlock(b, caches, true)
		if err != nil {
			t.Fatal(err)
		}
		parts, err := c.FileParts(file)
		if err != nil {
			t.Fatal(err)
		}
		if parts[1].Method != PartZstd || parts[1].Caches[0].Method != PartZstd {
			t.Fatalf("%+v: the part is not compressed", options)
		}
		if got, err := parts[1].Caches[0].Content(); err != nil || !bytes.Equal(got, caches[0].Content) {
			t.Fatal(err)
		}
		if got, err := c.Unpack(file); err != nil || !bytes.Equal(got, b.Content) {
			t.Fatal(err)
		}
		// A file of a codec reads with every other, and with the functions of the package
		if got, err := Unpack(file); err != nil || !bytes.Equal(got, b.Content) {
			t.Fatal(err)
		}
		pages, got, err := c.ReadBlockFile(file)
		if err != nil || len(pages) != len(b.PartEnds)-1 || !sameCaches(got, caches) {
			t.Fatal(err)
		}
		whole, err := c.Pack(b.Content, nil, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		if pages, _, err := c.ReadBlockFile(whole); err != nil || len(pages) != len(b.PartEnds)-1 {
			t.Fatal(err)
		}
	}

	// A part reads through the codec that listed it, at once from many goroutines
	c, err := NewCodec(CodecOptions{Encoders: 1, WindowBytes: 1 << 12, Decoders: 1})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 8)
	for k := 0; k < cap(done); k++ {
		go func() {
			file, err := c.PackBlock(b, nil, true)
			if err == nil {
				var got []byte
				if got, err = c.Unpack(file); err == nil && !bytes.Equal(got, b.Content) {
					err = errors.New("another content")
				}
			}
			done <- err
		}()
	}
	for k := 0; k < cap(done); k++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	for _, options := range []CodecOptions{{Encoders: -1}, {WindowBytes: 3000}, {WindowBytes: 512}, {Decoders: -1}} {
		if _, err := NewCodec(options); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%+v: %v", options, err)
		}
	}
}

// walkedPoints gives nested points by a walker.
type walkedPoints struct {
	points any
	depth  int
}

func (w walkedPoints) WalkPoints(list func(level, items int), point func(p []float64)) {
	var walk func(v any, level int)
	walk = func(v any, level int) {
		if level == w.depth {
			point(v.([]float64))
			return
		}
		items := v.([]any)
		list(level, len(items))
		for _, x := range items {
			walk(x, level+1)
		}
	}
	walk(w.points, 0)
}

func ring(n int, r *rand.Rand, stride int) []any {
	out := make([]any, n)
	for i := range out {
		p := make([]float64, stride)
		for k := range p {
			p[k] = r.Float64() * 100
		}
		out[i] = p
	}
	return out
}

// runsOf returns the runs of a map of cells of a prefix, and the other cells.
func runsOf(cells map[string]Revision, prefix string) ([]CellRun, map[string]Revision) {
	var numbers []uint64
	rest := map[string]Revision{}
	for name, rev := range cells {
		if n, ok := numberIn(name, prefix); ok {
			numbers = append(numbers, n)
			continue
		}
		rest[name] = rev
	}
	slices.Sort(numbers)
	var out []CellRun
	for _, n := range numbers {
		rev := cells[prefix+strconv.FormatUint(n, 10)]
		if k := len(out); k > 0 && out[k-1].Revision == rev && out[k-1].First+out[k-1].Count == n {
			out[k-1].Count++
			continue
		}
		out = append(out, CellRun{Prefix: prefix, First: n, Count: 1, Revision: rev})
	}
	return out, rest
}

// TestWalkersAndRuns holds that a row given by a walker and by runs of cells writes the bytes of the
// row given by nested points and by names, that the rows read back are the same, and that a row
// read flat writes the same bytes again.
func TestWalkersAndRuns(t *testing.T) {
	columns := map[string]ColumnType{"shape": ShapeColumn, "name": ValueColumn}
	origins := []string{"1AAAAAAAAAAAA", "1BBBBBBBBBBBB"}
	for seed := int64(0); seed < 60; seed++ {
		r := rand.New(rand.NewPCG(uint64(seed), 9))
		stride := 2 + r.IntN(3)
		count := 1 + r.IntN(6)
		nested := make([]Row, count)
		walked := make([]Row, count)
		for i := range nested {
			depth := r.IntN(4)
			var points any
			switch depth {
			case 0:
				points = ring(1, r, stride)[0]
			case 1:
				points = ring(r.IntN(40), r, stride)
			case 2:
				points = []any{ring(r.IntN(40), r, stride), ring(r.IntN(4), r, stride)}
			case 3:
				points = []any{[]any{ring(r.IntN(40), r, stride)}, []any{ring(3, r, stride), []any{}}}
			}
			cells := map[string]Revision{}
			for k := 0; k < r.IntN(120); k++ {
				cells["$element."+strconv.Itoa(r.IntN(400))] = Revision{Serial: uint64(r.IntN(3)), Origin: origins[r.IntN(2)], Number: uint64(r.IntN(2))}
			}
			if r.IntN(2) == 0 {
				cells["name"] = Revision{Serial: 9, Origin: origins[0]}
				cells["$element.007"] = Revision{Serial: 8, Origin: origins[1]}
				cells["$elements"] = Revision{Serial: 7, Origin: origins[1]}
			}
			nested[i] = Row{ID: FormatID(origins[0], uint64(10+i)), Values: map[string]any{"shape": Shape{Depth: depth, Points: points}, "name": "x"}}
			walked[i] = nested[i]
			walked[i].Values = map[string]any{"shape": Shape{Depth: depth, Points: walkedPoints{points, depth}}, "name": "x"}
			if len(cells) > 0 {
				nested[i].Revisions = cells
				walked[i].CellRuns, walked[i].Revisions = runsOf(cells, "$element.")
			}
		}
		dims := []Dimensions{XY, XYZ, XYZM}[stride-2]
		want, err := WriteBlock(BlockInput{Columns: columns, Rows: nested, Dimensions: dims})
		if err != nil {
			t.Fatal(err)
		}
		got, err := WriteBlock(BlockInput{Columns: columns, Rows: walked, Dimensions: dims})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want.Content, got.Content) {
			t.Fatalf("seed %d: a row of a walker and of runs writes other bytes", seed)
		}
		plain, err := ReadBlock(want.Content)
		if err != nil {
			t.Fatal(err)
		}
		spans, err := ReadBlockHead(want.Content)
		if err != nil {
			t.Fatal(err)
		}
		for k, s := range spans {
			held, err := ReadPageRuns(want.Content[s.Start:s.End], "$element.")
			if err != nil {
				t.Fatal(err)
			}
			a, err := plain[k].Rows()
			if err != nil {
				t.Fatal(err)
			}
			b, err := held.Rows()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("seed %d: the rows of a page read with runs differ", seed)
			}
			flat, err := held.FlatRows()
			if err != nil {
				t.Fatal(err)
			}
			for i := range flat {
				if _, ok := flat[i].Values["shape"].(Shape).Points.(FlatPoints); !ok {
					t.Fatalf("seed %d: a flat row of other points", seed)
				}
				if flat[i].Revisions["$element.1"] != (Revision{}) {
					t.Fatalf("seed %d: a cell of a run in the revisions", seed)
				}
			}
			again, err := WriteBlock(BlockInput{Columns: columns, Rows: flat, Dimensions: dims, Stem: held.Places[0].Stem})
			if err != nil {
				t.Fatal(err)
			}
			first, err := WriteBlock(BlockInput{Columns: columns, Rows: a, Dimensions: dims, Stem: held.Places[0].Stem})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(again.Content, first.Content) {
				t.Fatalf("seed %d: flat rows write other bytes", seed)
			}
		}
	}
}

// TestCellRunsRefused holds what the writer refuses of runs of cells.
func TestCellRunsRefused(t *testing.T) {
	columns := map[string]ColumnType{"name": ValueColumn}
	rev := Revision{Serial: 1, Origin: "1AAAAAAAAAAAA"}
	row := func(runs []CellRun, cells map[string]Revision) []Row {
		return []Row{{ID: FormatID("1AAAAAAAAAAAA", 1), CellRuns: runs, Revisions: cells, Values: map[string]any{"name": "x"}}}
	}
	for name, rows := range map[string][]Row{
		"a cell in a run and by name": row([]CellRun{{Prefix: "c", First: 1, Count: 3, Revision: rev}}, map[string]Revision{"c2": rev}),
		"runs that overlap":           row([]CellRun{{Prefix: "c", First: 1, Count: 3, Revision: rev}, {Prefix: "c", First: 3, Count: 1, Revision: rev}}, nil),
		"prefixes that overlap":       row([]CellRun{{Prefix: "c", First: 12, Count: 1, Revision: rev}, {Prefix: "c1", First: 2, Count: 1, Revision: rev}}, nil),
		"a number out of range":       row([]CellRun{{Prefix: "c", First: maxSafe, Count: 2, Revision: rev}}, nil),
		"a bad revision":              row([]CellRun{{Prefix: "c", First: 1, Count: 1, Revision: Revision{Origin: "x"}}}, nil),
	} {
		if _, err := WriteBlock(BlockInput{Columns: columns, Rows: rows}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// TestDecimalOrder holds that numbers sort as their names do.
func TestDecimalOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 9))
	for i := 0; i < 100000; i++ {
		a := r.Uint64() >> (11 + uint(r.IntN(53)))
		b := r.Uint64() >> (11 + uint(r.IntN(53)))
		if r.IntN(3) == 0 {
			b = a * 10
		}
		if b > maxSafe {
			continue
		}
		want := strings.Compare(strconv.FormatUint(a, 10), strconv.FormatUint(b, 10))
		if got := compareDecimals(a, b); got != want {
			t.Fatalf("%d and %d: %d", a, b, got)
		}
	}
}

// The tags of a struct column are those of SPEC.md section 4.6, as tabane-ts reads them too (its
// test of the same rows gives the same tags).
func TestStructTags(t *testing.T) {
	values := []value.Value{nil, false, true, 1.5, "s", value.Array{1.0}, 7.0,
		value.BigInteger{Magnitude: 1 << 60}, math.Copysign(0, -1)}
	var rows []Row
	for i, v := range values {
		rows = append(rows, Row{ID: FormatID("1AAAAAAAAAAAA", uint64(i+1)),
			Values: map[string]any{"properties": map[string]value.Value{"v": v}}})
	}
	rows = append(rows, Row{ID: FormatID("1AAAAAAAAAAAA", 99), Values: map[string]any{}})
	b, err := WriteBlock(BlockInput{Parent: "p", Stem: "V", Columns: testColumns, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	pages, err := ReadBlock(b.Content)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range pages[0].Columns {
		if c.Name != "properties" {
			continue
		}
		// 1 null, 2 false, 3 true, 4 float, 5 string, 6 nested, 7 integer, 8 other, 0 absent
		if want := []byte{1, 2, 3, 4, 5, 6, 7, 8, 4, 0}; !bytes.Equal(c.Keys[0].Tags, want) {
			t.Fatalf("the tags are %v, not %v", c.Keys[0].Tags, want)
		}
		return
	}
	t.Fatal("no properties column")
}

// TestRunsPastTheRows holds that counts of runs whose sum passes what a uint64 holds, to come to the
// rows of the page, are refused.
func TestRunsPastTheRows(t *testing.T) {
	const runs = 2048 // of maxSafe rows each: 2^64 - 2048 rows
	page := func(ids, created func(*sink)) []byte {
		out := &sink{}
		out.uint(1)
		out.uint(1)
		out.bytes(make([]byte, 8))
		ids(out)
		out.uint(1)
		out.uint(1)
		out.str("")
		out.byte1(keysFollow)
		out.str("V")
		out.uint(0)
		created(out)
		for range 4 { // No deleted row, no column, no revision
			out.byte1(0)
		}
		return out.finish()
	}
	oneID := func(out *sink) {
		for _, v := range []uint64{1, 1, 1, 1} {
			out.uint(v)
		}
	}
	idsOf := func(last uint64) func(*sink) {
		return func(out *sink) {
			out.uint(runs + 1)
			for range runs {
				for _, v := range []uint64{1, 1, maxSafe} {
					out.uint(v)
				}
			}
			for _, v := range []uint64{1, 1, last} {
				out.uint(v)
			}
		}
	}
	createdBefore := func(out *sink) { out.byte1(0) }
	for name, g := range map[string][]byte{
		"ids": page(idsOf(runs+1), createdBefore),
		"what created the rows": page(oneID, func(out *sink) {
			out.byte1(1)
			out.uint(runs + 1)
			for k := range uint64(runs) {
				for _, v := range []uint64{k % 2, 0, 0, maxSafe} {
					out.uint(v)
				}
			}
			for _, v := range []uint64{2, 0, 0, runs + 1} {
				out.uint(v)
			}
		}),
	} {
		if _, err := ReadBlock(blockOfPages([][]byte{g}, []int{1}).Content); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("runs of %s past the rows: %v", name, err)
		}
	}
	// The page is one a reader reads but for its runs
	if _, err := ReadBlock(blockOfPages([][]byte{page(oneID, createdBefore)}, []int{1}).Content); err != nil {
		t.Fatal(err)
	}
}

// TestMorePointsThanBytes holds that nothing is made for the points, or for the lists of a level, that
// the bytes of a form cannot hold.
func TestMorePointsThanBytes(t *testing.T) {
	// A page of one row, a shape of the depth whose one list says it holds 2^20 of what is in it
	page := func(depth byte, points func(*sink)) []byte {
		out := &sink{}
		out.uint(1)
		out.uint(1)
		out.bytes(make([]byte, 8))
		for _, v := range []uint64{1, 1, 1, 1, 1, 1} {
			out.uint(v)
		}
		out.str("")
		out.byte1(keysFollow)
		out.str("V")
		for _, v := range []uint64{0, 0, 0, 1} {
			out.uint(v)
		}
		out.str("a")
		out.bytes([]byte{0, 0, 1})
		out.str("")
		out.bytes([]byte{depth, 1})
		level := &sink{}
		level.uint(1 << 20)
		out.run(level.finish())
		points(out)
		out.uint(0)
		out.uint(0)
		return out.finish()
	}
	const points, level = "more points than their bytes hold", "more counts of a level than its bytes hold"
	for _, c := range []struct {
		name  string
		depth byte
		write func(*sink)
		want  string
	}{
		{"one scale", 1, func(out *sink) { out.int(-1); out.run(nil); out.run(nil) }, points},
		{"a scale of each dimension", 1, func(out *sink) { out.int(-2); out.int(-1); out.run(nil) }, points},
		{"from the first values", 1, func(out *sink) { out.int(-3); out.int(-1); out.byte1(0); out.run(nil) }, points},
		{"a level", 2, func(out *sink) { out.run(nil) }, level},
	} {
		_, err := ReadBlock(blockOfPages([][]byte{page(c.depth, c.write)}, []int{1}).Content)
		if !errors.Is(err, ErrUnsupportedFormat) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// A NaN of any bits is written as the one NaN of the format.
func TestOneNaN(t *testing.T) {
	block := func(nan float64) []byte {
		t.Helper()
		b, err := WriteBlock(BlockInput{Stem: "V", Columns: map[string]ColumnType{"at": ShapeColumn, "o": StructColumn},
			Rows: []Row{{ID: "a", Values: map[string]any{
				"at": Shape{Depth: 1, Points: []any{[]float64{nan, 1}, []float64{1.0 / 3, nan}}},
				"o":  map[string]value.Value{"k": nan},
			}}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadBlock(b.Content); err != nil {
			t.Fatal(err)
		}
		return b.Content
	}
	want := block(value.NaN)
	for _, bits := range []uint64{math.Float64bits(math.NaN()), 0xfff8000000000000, 0x7ff0000000000001} {
		if got := block(math.Float64frombits(bits)); !bytes.Equal(got, want) {
			t.Errorf("the NaN %x gives other bytes", bits)
		}
	}
}

// A writer refuses names that are not UTF-8, sizes out of their range and a page of too many rows.
func TestRefusedInputs(t *testing.T) {
	rows := []Row{{ID: "a"}}
	rev := Revision{1, "1AAAAAAAAAAAA", 1}
	many := make([]Row, MaxPageRows+1)
	for i := range many {
		many[i].ID = "a"
	}
	for name, in := range map[string]BlockInput{
		"a stem":                        {Stem: "V\xff", Rows: rows},
		"the name of a cell":            {Stem: "V", Rows: []Row{{ID: "a", Revisions: map[string]Revision{"a\xff": rev}}}},
		"a value of a struct column":    {Stem: "V", Columns: map[string]ColumnType{"o": StructColumn}, Rows: []Row{{ID: "a", Values: map[string]any{"o": map[string]value.Value{"k": "a\xff"}}}}},
		"a negative number of rows":     {Stem: "V", Rows: rows, TargetRows: -1},
		"too many rows of a page":       {Stem: "V", Rows: rows, TargetRows: MaxPageRows + 1},
		"a negative number of points":   {Stem: "V", Rows: rows, TargetVertices: -1},
		"a negative number of bytes":    {Stem: "V", Rows: rows, TargetBytes: -1},
		"a type of a column of no rows": {Stem: "V", Columns: map[string]ColumnType{"a": "bogus"}},
		"a negative number of no rows":  {Stem: "V", TargetBytes: -1},
	} {
		if _, err := WriteBlocks(in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("WriteBlocks took %s: %v", name, err)
		}
		if _, err := WriteBlock(in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("WriteBlock took %s: %v", name, err)
		}
	}
	if _, err := writePage(pageInput{stem: "V", dims: XY, rows: many}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a page of %d rows: %v", len(many), err)
	}
}

// The entry of a block is refused where the block is.
func TestEntryOfAnotherHead(t *testing.T) {
	b, err := WriteBlock(BlockInput{Stem: "V", Rows: []Row{{ID: "a"}, {ID: "b"}, {ID: "c"}}})
	if err != nil {
		t.Fatal(err)
	}
	// TBNB, the version, one page, its rows
	if b.Content[6] != 3 {
		t.Fatalf("the head says %d rows", b.Content[6])
	}
	b.Content[6] = 4
	if _, err := ManifestEntryOf(b.Content, nil); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("the entry of a head of other rows: %v", err)
	}
}

func TestPartEnds(t *testing.T) {
	content := make([]byte, 30)
	for _, ends := range [][]int{{20, 10}, {40, 10}, {10, 40}, {-1}} {
		if _, err := Pack(content, ends, nil, false); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("packed %v: %v", ends, err)
		}
	}
	file, err := Pack(content, []int{0, 10, 10, 30}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := Unpack(file); err != nil || !bytes.Equal(back, content) {
		t.Errorf("read back %v (%v)", back, err)
	}
}
