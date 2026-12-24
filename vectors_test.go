// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/sakuzu/tabane-go/value"
)

// The test vectors of the format are in vectors/rows/ of github.com/sakuzu/tabane, read from the
// folder tabane next to this module. TABANE_VECTORS names another folder of them.

// parseVectorJSON reads JSON with its numbers as float64, {"$f64": hex} as the float of those
// bits, and the JSON form of a value of a kind JSON has not as that value.
func parseVectorJSON(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return floats(v)
}

// valueTags are the names of the JSON forms of the values of the kinds JSON has not.
var valueTags = map[string]bool{
	"$number": true, "$bigint": true, "$decimal": true, "$bytes": true, "$date": true,
	"$time": true, "$datetime": true, "$duration": true, "$reference": true,
}

func floats(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		return strconv.ParseFloat(string(x), 64)
	case []any:
		for i, e := range x {
			f, err := floats(e)
			if err != nil {
				return nil, err
			}
			x[i] = f
		}
	case map[string]any:
		if h, ok := x["$f64"].(string); ok && len(x) == 1 {
			b, err := hex.DecodeString(h)
			if err != nil || len(b) != 8 {
				return nil, err
			}
			return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
		}
		// A value of a kind JSON has not (a date, a reference) is its JSON form
		for k := range x {
			if len(x) == 1 && valueTags[k] {
				return value.FromJSON(x)
			}
		}
		for k, e := range x {
			f, err := floats(e)
			if err != nil {
				return nil, err
			}
			x[k] = f
		}
	}
	return v, nil
}

// toVectorJSON writes a float JSON cannot hold as {"$f64": hex}, and a value of a kind JSON has
// not as its JSON form, for comparing.
func toVectorJSON(v any) any {
	switch x := v.(type) {
	case value.BigInteger, value.Decimal, value.Bytes, value.Date, value.TimeOfDay,
		value.DateTime, value.Duration, value.Reference:
		return value.ToJSON(x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 && math.Signbit(x) {
			var b [8]byte
			binary.BigEndian.PutUint64(b[:], math.Float64bits(x))
			return map[string]any{"$f64": hex.EncodeToString(b[:])}
		}
		return x
	case []float64:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toVectorJSON(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toVectorJSON(e)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = toVectorJSON(e)
		}
		return out
	}
	return v
}

func revisionOf(v any) (Revision, bool) {
	l, ok := v.([]any)
	if !ok || len(l) != 3 {
		return Revision{}, false
	}
	s, ok1 := l[0].(float64)
	o, ok2 := l[1].(string)
	st, ok3 := l[2].(float64)
	return Revision{uint64(s), o, uint64(st)}, ok1 && ok2 && ok3
}

func rowOf(t *testing.T, v any, columns map[string]ColumnType) Row {
	t.Helper()
	m := v.(map[string]any)
	r := Row{ID: m["id"].(string)}
	r.Parent, _ = m["parent"].(string)
	r.Key, _ = m["key"].(string)
	if d, ok := m["dimensions"].(string); ok {
		r.Dimensions = Dimensions(d)
	}
	r.Deleted = m["deleted"] == true
	if created, ok := revisionOf(m["created"]); ok {
		r.Created = &created
	}
	if rv, ok := m["revisions"].(map[string]any); ok {
		r.Revisions = map[string]Revision{}
		for k, e := range rv {
			x, ok := revisionOf(e)
			if !ok {
				t.Fatalf("a revision of %s", k)
			}
			r.Revisions[k] = x
		}
	}
	if values, ok := m["values"].(map[string]any); ok {
		r.Values = map[string]any{}
		for name, x := range values {
			if s, ok := x.(map[string]any); ok && columns[name] == ShapeColumn {
				x = Shape{Name: s["name"].(string), Depth: int(s["depth"].(float64)), Points: s["points"]}
			}
			r.Values[name] = x
		}
	}
	return r
}

// rowJSON is a row as the vectors write it, with its parent and its key (SPEC.md, section 9).
func rowJSON(r Row) any {
	values := map[string]any{}
	for name, x := range r.Values {
		if s, ok := x.(Shape); ok {
			x = map[string]any{"name": s.Name, "depth": float64(s.Depth), "points": s.Points}
		}
		values[name] = x
	}
	out := map[string]any{"id": r.ID, "parent": r.Parent, "key": r.Key, "values": values}
	if r.Deleted {
		out["deleted"] = true
	}
	rev := func(x Revision) any { return []any{float64(x.Serial), x.Origin, float64(x.Number)} }
	if r.Created != nil {
		out["created"] = rev(*r.Created)
	}
	if len(r.Revisions) > 0 {
		m := map[string]any{}
		for k, x := range r.Revisions {
			m[k] = rev(x)
		}
		out["revisions"] = m
	}
	return toVectorJSON(out)
}

func cachesOf(t *testing.T, v any) []Cache {
	t.Helper()
	var out []Cache
	list, _ := v.([]any)
	for _, e := range list {
		c := e.(map[string]any)
		b, err := hex.DecodeString(c["content"].(string))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, Cache{Part: int(c["part"].(float64)), Name: c["name"].(string), Content: b})
	}
	return out
}

func sameCaches(a, b []Cache) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if a[k].Part != b[k].Part || a[k].Name != b[k].Name || !bytes.Equal(a[k].Content, b[k].Content) {
			return false
		}
	}
	return true
}

func entryJSON(e ManifestEntry) any {
	return toVectorJSON(value.Value(e.value()))
}

// inputOf returns the input of a case of rows (SPEC.md, section 9).
func inputOf(t *testing.T, input map[string]any) BlockInput {
	t.Helper()
	in := BlockInput{Parent: input["parent"].(string), Stem: input["stem"].(string), Columns: map[string]ColumnType{}}
	for name, kind := range input["columns"].(map[string]any) {
		in.Columns[name] = ColumnType(kind.(string))
	}
	if x, ok := input["targetRows"].(float64); ok {
		in.TargetRows = int(x)
	}
	if x, ok := input["targetVertices"].(float64); ok {
		in.TargetVertices = int(x)
	}
	if x, ok := input["targetBytes"].(float64); ok {
		in.TargetBytes = int(x)
	}
	for _, r := range input["rows"].([]any) {
		in.Rows = append(in.Rows, rowOf(t, r, in.Columns))
	}
	return in
}

func TestVectors(t *testing.T) {
	dir := os.Getenv("TABANE_VECTORS")
	if dir == "" {
		dir = filepath.Join("..", "tabane", "vectors", "rows")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no vectors in %s: %v", dir, err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := parseVectorJSON(data)
			if err != nil {
				t.Fatal(err)
			}
			v := raw.(map[string]any)
			in := inputOf(t, v["input"].(map[string]any))
			var named *NamedColumn
			mv, withManifest := v["manifest"].(map[string]any)
			if withManifest {
				if nc, ok := mv["namedColumn"].(map[string]any); ok {
					named = &NamedColumn{Name: nc["name"].(string)}
					if k, ok := nc["key"].(string); ok {
						named.Key = &k
					}
				}
			}

			blocks, err := WriteBlocks(in)
			if err != nil {
				t.Fatal(err)
			}
			want := v["blocks"].([]any)
			if len(blocks) != len(want) {
				t.Fatalf("%d blocks, want %d", len(blocks), len(want))
			}
			var rows []any
			var entries []ManifestEntry
			for k, b := range blocks {
				w := want[k].(map[string]any)
				if got := hex.EncodeToString(b.Content); got != w["content"] {
					t.Fatalf("block %d: content\n got %s\nwant %s", k, got, w["content"])
				}
				if DigestOf(b.Content) != w["digest"] {
					t.Fatalf("block %d: digest %s, want %s", k, DigestOf(b.Content), w["digest"])
				}
				if float64(b.Rows) != w["rows"] {
					t.Fatalf("block %d: %d rows", k, b.Rows)
				}
				cuts := make([]any, len(b.PartEnds))
				for i, c := range b.PartEnds {
					cuts[i] = float64(c)
				}
				if !reflect.DeepEqual(cuts, w["partEnds"]) {
					t.Fatalf("block %d: partEnds %v, want %v", k, cuts, w["partEnds"])
				}
				stored, err := PackBlock(b, nil, false)
				if err != nil || hex.EncodeToString(stored) != w["stored"] {
					t.Fatalf("block %d: the file of stored parts differs (%v)", k, err)
				}
				caches := cachesOf(t, w["caches"])
				files := map[string]any{"stored": w["stored"], "zstd": w["zstd"]}
				if wc, ok := w["withCaches"].(map[string]any); ok {
					files["withCaches.stored"] = wc["stored"]
					files["withCaches.zstd"] = wc["zstd"]
					withCaches, err := PackBlock(b, caches, false)
					if err != nil || hex.EncodeToString(withCaches) != wc["stored"] {
						t.Fatalf("block %d: the file of stored parts and caches differs (%v)", k, err)
					}
				}
				for name, f := range files {
					file, _ := hex.DecodeString(f.(string))
					content, err := Unpack(file)
					if err != nil {
						t.Fatalf("block %d: %s: %v", k, name, err)
					}
					if !bytes.Equal(content, b.Content) {
						t.Fatalf("block %d: the content of %s differs", k, name)
					}
					pages, got, err := ReadBlockFile(file)
					if err != nil || len(pages) != len(b.PartEnds)-1 {
						t.Fatalf("block %d: %s read as a file: %v", k, name, err)
					}
					want := caches
					if name == "stored" || name == "zstd" {
						want = nil
					}
					if !sameCaches(got, want) {
						t.Fatalf("block %d: the caches of %s: %+v", k, name, got)
					}
				}
				// A file of parts in zstd this package writes reads back too, with its caches
				for _, cs := range [][]Cache{nil, caches} {
					file, err := PackBlock(b, cs, true)
					if err != nil {
						t.Fatal(err)
					}
					if content, err := Unpack(file); err != nil || !bytes.Equal(content, b.Content) {
						t.Fatalf("block %d: zstd of this package: %v", k, err)
					}
					if _, got, err := ReadBlockFile(file); err != nil || !sameCaches(got, cs) {
						t.Fatalf("block %d: the caches of zstd of this package: %v", k, err)
					}
				}
				pages, err := ReadBlock(b.Content)
				if err != nil {
					t.Fatal(err)
				}
				for _, g := range pages {
					out, err := g.Rows()
					if err != nil {
						t.Fatal(err)
					}
					keys := g.Keys()
					for k, r := range out {
						if r.Key == "" || r.Key != keys[k] {
							t.Fatalf("block %d: the key of %s is %q, Keys says %q", k, r.ID, r.Key, keys[k])
						}
						rows = append(rows, rowJSON(r))
					}
				}
				e, err := ManifestEntryOf(b.Content, named)
				if err != nil {
					t.Fatal(err)
				}
				entries = append(entries, *e)
			}
			if wantRows := toVectorJSON(v["rows"]); !reflect.DeepEqual(rows, wantRows) {
				g, _ := json.Marshal(rows)
				w, _ := json.Marshal(wantRows)
				t.Fatalf("the rows read back\n got %s\nwant %s", g, w)
			}

			if !withManifest {
				return
			}
			wantEntries := toVectorJSON(mv["entries"])
			var written []any
			for _, e := range entries {
				written = append(written, entryJSON(e))
			}
			if !reflect.DeepEqual(written, wantEntries) {
				g, _ := json.Marshal(written)
				w, _ := json.Marshal(wantEntries)
				t.Fatalf("manifest entries written\n got %s\nwant %s", g, w)
			}
			c := mv["coordinateSystem"].(map[string]any)
			m := &Manifest{CoordinateSystem: c["system"].(string), Blocks: entries}
			if x, ok := mv["extra"].(map[string]any); ok {
				m.Extra = x
			}
			content, err := WriteManifest(m)
			if err != nil {
				t.Fatal(err)
			}
			if got := hex.EncodeToString(content); got != mv["content"] {
				t.Fatalf("manifest: content\n got %s\nwant %s", got, mv["content"])
			}
			if DigestOf(content) != mv["digest"] {
				t.Fatalf("manifest: digest")
			}
			back, err := ReadManifest(content)
			if err != nil {
				t.Fatal(err)
			}
			if back.CoordinateSystem != m.CoordinateSystem || !reflect.DeepEqual(toVectorJSON(back.Extra), toVectorJSON(m.Extra)) {
				t.Fatalf("manifest: the system or the extra read back")
			}
			var got []any
			for _, e := range back.Blocks {
				got = append(got, entryJSON(e))
			}
			if !reflect.DeepEqual(got, wantEntries) {
				g, _ := json.Marshal(got)
				w, _ := json.Marshal(wantEntries)
				t.Fatalf("manifest entries\n got %s\nwant %s", g, w)
			}
		})
	}
}

// loneSurrogate is the escape of a lone surrogate in an input of invalid.json, and loneMark what
// stands for it while the JSON is read.
var loneSurrogate = regexp.MustCompile(`\\ud[89a-f][0-9a-f]{2}`)

const loneMark = "\uf8ff"

// withLoneSurrogates puts bytes that are not UTF-8 where a string has loneMark.
func withLoneSurrogates(v any) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, loneMark, "\xed\xa0\x80")
	case []any:
		for i, e := range x {
			x[i] = withLoneSurrogates(e)
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[withLoneSurrogates(k).(string)] = withLoneSurrogates(e)
		}
		return out
	}
	return v
}

func TestInvalidVectors(t *testing.T) {
	dir := os.Getenv("TABANE_VECTORS")
	if dir == "" {
		dir = filepath.Join("..", "tabane", "vectors", "rows")
	}
	data, err := os.ReadFile(filepath.Join(dir, "..", "invalid.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Blocks    []struct{ Description, Content string }
		Files     []struct{ Description, File string }
		Manifests []struct{ Description, Content string }
		Values    []struct{ Description, Content string }
		Inputs    []struct {
			Description string
			Input       json.RawMessage
		}
	}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Blocks) == 0 || len(v.Files) == 0 || len(v.Manifests) == 0 || len(v.Values) == 0 || len(v.Inputs) == 0 {
		t.Fatal("no invalid vectors")
	}
	for _, c := range v.Manifests {
		b, _ := hex.DecodeString(c.Content)
		if _, err := ReadManifest(b); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("read a manifest of %s: %v", c.Description, err)
		}
	}
	for _, c := range v.Inputs {
		// A lone surrogate is bytes that are not UTF-8 here: encoding/json would read it as U+FFFD
		marked := loneSurrogate.ReplaceAll(c.Input, []byte(loneMark))
		raw, err := parseVectorJSON(marked)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := WriteBlocks(inputOf(t, withLoneSurrogates(raw).(map[string]any))); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("write the input of %s: %v", c.Description, err)
		}
	}
	for _, c := range v.Blocks {
		b, _ := hex.DecodeString(c.Content)
		if _, err := ReadBlock(b); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("read a block of %s: %v", c.Description, err)
		}
		// Of every cell held in runs, and of none held
		if spans, err := ReadBlockHead(b); err == nil && len(spans) == 1 {
			page := b[spans[0].Start:spans[0].End]
			if _, err := ReadPageRuns(page, "a"); !errors.Is(err, ErrUnsupportedFormat) {
				t.Errorf("read the runs of a page of %s: %v", c.Description, err)
			}
		}
		if _, err := ManifestEntryOf(b, nil); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("the entry of a block of %s: %v", c.Description, err)
		}
	}
	for _, c := range v.Values {
		b, _ := hex.DecodeString(c.Content)
		pages, err := ReadBlock(b)
		for _, flat := range []bool{false, true} {
			err := err
			for _, page := range pages {
				if err == nil {
					_, err = page.rows(flat)
				}
			}
			if !errors.Is(err, ErrUnsupportedFormat) {
				t.Errorf("read the rows of %s: %v", c.Description, err)
			}
		}
	}
	for _, c := range v.Files {
		b, _ := hex.DecodeString(c.File)
		if _, _, err := ReadBlockFile(b); !errors.Is(err, ErrUnsupportedFormat) {
			t.Errorf("read a file of %s: %v", c.Description, err)
		}
	}
}
