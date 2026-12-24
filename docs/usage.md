# Using tabane-go

[日本語](usage.ja.md)

This document shows how to write rows, keep them as files, read them, fetch only what changed, and
read files you did not write. The pieces of code are the functions of one program. The
[README of Tabane](https://github.com/sakuzu/tabane#readme) says what blocks, pages and manifests
are.

```go
package main

import (
    "errors"
    "fmt"
    "log"
    "os"
    "path/filepath"

    "github.com/sakuzu/tabane-go"
    "github.com/sakuzu/tabane-go/value"
)

func main() {
    folder, err := os.MkdirTemp("", "tabane-")
    if err != nil {
        log.Fatal(err)
    }
    defer os.RemoveAll(folder)
    if err := run(folder); err != nil {
        log.Print(err)
    }
}

func run(folder string) error {
    blocks, err := write()
    if err != nil {
        return err
    }
    first, err := save(folder, blocks)
    if err != nil {
        return err
    }
    if err := read(folder, first); err != nil {
        return err
    }
    second, err := change(folder, first, tabane.FormatID(origin, 4321))
    if err != nil {
        return err
    }
    fmt.Println("to fetch:", len(missing(first, second)), "of", len(second.Blocks)) // to fetch: 1 of 5

    file, err := os.ReadFile(filepath.Join(folder, second.Blocks[0].Digest))
    if err != nil {
        return err
    }
    rows, err := readChecked(file, second.Blocks[0])
    if err != nil {
        return err
    }
    fmt.Println(len(rows), "rows")
    _, err = readChecked(file[:100], second.Blocks[0])
    fmt.Println(errors.Is(err, tabane.ErrUnsupportedFormat)) // true
    if err := writeTyped(); err != nil {
        return err
    }
    return keepCache(blocks[0])
}
```

## Write rows

Name the columns and give their types, then give the rows in their order.

```go
// An origin says who made the ids: 13 digits, one per program that numbers rows
const origin = "1AAAAAAAAAAAA"

var columns = map[string]tabane.ColumnType{
    "outline": tabane.ShapeColumn,  // points, with a name and a depth
    "locked":  tabane.FlagColumn,   // set or not
    "data":    tabane.StructColumn, // an object per row, written as a column per key
}

func write() ([]*tabane.Block, error) {
    var rows []tabane.Row
    for n := 1; n <= 5000; n++ {
        x := float64(n)
        values := map[string]any{
            "outline": tabane.Shape{Name: "line", Depth: 1, Points: []any{
                []float64{x, 0}, []float64{x + 0.5, 2.25}}},
            "data": map[string]value.Value{"name": fmt.Sprintf("Wall %d", n), "height": 2.4},
        }
        if n == 1 {
            values["locked"] = true
        }
        rows = append(rows, tabane.Row{ID: tabane.FormatID(origin, uint64(n)), Values: values})
    }
    return tabane.WriteBlocks(tabane.BlockInput{
        Stem: "V", Columns: columns, Rows: rows, TargetBytes: 32 * 1024,
    })
}
```

- `Depth` is how many lists the points are in: 0 for one point, 1 for a list of points, 2 for a list
  of lists, 3 for one more. `Name` is yours: Tabane does not read it
- A row leaves out a column it has no value in
- A number of a value is a `float64`
- Points have two values, x and y. For three or four, give `Dimensions` (`XYZ`, `XYM` or `XYZM`) to
  the input or to a row
- `Parent` and `Stem` place the rows: a row belongs to a parent (the empty string for none) and has
  a key made of the stem and its number
- `WriteBlocks` cuts a block at 4 MiB when you give no `TargetBytes`. Smaller blocks mean less to
  fetch after a change, and more files. A block holds at least one page: up to 1,000 rows or 40,000
  points, unless you give `TargetRows` or `TargetVertices` (a row of more points is a page of its
  own)

What cannot be written is refused with `ErrInvalidInput`. The writer does not check that ids or keys
are unique, nor that keys are in order.

## Values JSON does not have

A `ValueColumn` or a `StructColumn` takes `nil`, `bool`, `float64`, `string`, `value.Array` and
`value.Object`, and also `BigInteger`, `Decimal`, `Bytes`, `Date`, `TimeOfDay`, `DateTime`, `Duration`
and `Reference` of the package `value`.

```go
func writeTyped() error {
    price, err := value.ParseDecimal("12.50") // the digits are kept: not the same value as 12.5
    if err != nil {
        return err
    }
    checked, err := value.ParseDate("2026-12-24")
    if err != nil {
        return err
    }
    block, err := tabane.WriteBlock(tabane.BlockInput{
        Stem:    "V",
        Columns: map[string]tabane.ColumnType{"checked": tabane.ValueColumn, "data": tabane.StructColumn},
        Rows: []tabane.Row{{
            ID: "desk 7", // any text may be an id
            Values: map[string]any{
                "checked": checked,
                "data":    map[string]value.Value{"price": price, "note": nil}, // nil is the value null: leave the key out for no value
            },
        }},
    })
    if err != nil {
        return err
    }
    rows, err := rowsOf(block.Content)
    if err != nil {
        return err
    }
    data := rows[0].Values["data"].(map[string]value.Value)
    fmt.Println(rows[0].Values["checked"], data["price"], data["note"]) // 2026-12-24 12.50 <nil>
    return nil
}
```

- An object such as `{"$decimal": "12.50"}` is stored as an object of one key. `value.FromJSON`
  makes a `Decimal` of it
- A manifest lists the ranges of ids made by `FormatID` only. To find the block of a text id, keep
  an index of your own

## Keep them as files

Keep each block as a file under its digest. The manifest lists the blocks, and has a digest too. Only
the last file, which says which manifest is the current one, is ever written over.

```go
func save(folder string, blocks []*tabane.Block) (*tabane.Manifest, error) {
    manifest := &tabane.Manifest{CoordinateSystem: "plan"}
    for _, block := range blocks {
        entry, err := saveBlock(folder, block)
        if err != nil {
            return nil, err
        }
        manifest.Blocks = append(manifest.Blocks, *entry)
    }
    return manifest, saveManifest(folder, manifest)
}

func saveBlock(folder string, block *tabane.Block) (*tabane.ManifestEntry, error) {
    entry, err := tabane.ManifestEntryOf(block.Content, nil)
    if err != nil {
        return nil, err
    }
    file, err := tabane.PackBlock(block, nil, true) // no caches, compressed
    if err != nil {
        return nil, err
    }
    return entry, os.WriteFile(filepath.Join(folder, entry.Digest), file, 0o644)
}

func saveManifest(folder string, manifest *tabane.Manifest) error {
    content, err := tabane.WriteManifest(manifest)
    if err != nil {
        return err
    }
    digest := tabane.DigestOf(content)
    if err := os.WriteFile(filepath.Join(folder, digest), content, 0o644); err != nil {
        return err
    }
    return os.WriteFile(filepath.Join(folder, "current"), []byte(digest), 0o644)
}
```

`CoordinateSystem` names what x and y are measured in, for whoever reads the manifest. Tabane does
not read it. `ReadManifest` reads the content of a manifest back.

## Read rows

```go
func read(folder string, manifest *tabane.Manifest) error {
    file, err := os.ReadFile(filepath.Join(folder, manifest.Blocks[0].Digest))
    if err != nil {
        return err
    }
    pages, _, err := tabane.ReadBlockFile(file)
    if err != nil {
        return err
    }
    page := pages[0]

    // As columns, without a Row per row
    for _, column := range page.Columns {
        switch column.Type {
        case tabane.ShapeColumn:
            for _, form := range column.Forms {
                fmt.Println(form.Name, form.Points[:4])
            }
        case tabane.StructColumn:
            for _, values := range column.Keys {
                fmt.Println(values.Key, len(values.Tags), "values")
            }
        }
    }

    // Or as a Row per row
    rows, err := page.Rows()
    if err != nil {
        return err
    }
    fmt.Println(rows[0].ID, rows[0].Values["data"])
    return nil
}
```

`Page.FlatRows` also gives a `Row` per row and takes less memory: the points of its shapes stay in one
slice, and rows that hold the same value share it, so do not change what it returns.

## Change rows and fetch only what changed

To change a row, find its block, write that block again and make a new manifest. The other entries
stay as they are.

```go
func change(folder string, manifest *tabane.Manifest, id string) (*tabane.Manifest, error) {
    _, number, _ := tabane.ParseID(id)
    for k, entry := range manifest.Blocks {
        // The range says where the id may be. The rows of the block say whether it is there
        if !mayHold(entry, number) {
            continue
        }
        file, err := os.ReadFile(filepath.Join(folder, entry.Digest))
        if err != nil {
            return nil, err
        }
        content, err := tabane.Unpack(file)
        if err != nil {
            return nil, err
        }
        pages, err := tabane.ReadBlock(content)
        if err != nil {
            return nil, err
        }
        rows, err := rowsOf(content)
        if err != nil {
            return nil, err
        }
        found := false
        for i := range rows {
            if rows[i].ID == id {
                rows[i].Values["locked"], found = true, true
            }
        }
        if !found {
            continue
        }
        block, err := tabane.WriteBlock(tabane.BlockInput{
            Stem: pages[0].Places[0].Stem, // the one the block had
            Columns: columns, Rows: rows, Dimensions: entry.Dimensions,
        })
        if err != nil {
            return nil, err
        }
        changed, err := saveBlock(folder, block)
        if err != nil {
            return nil, err
        }
        next := *manifest
        next.Blocks = append([]tabane.ManifestEntry(nil), manifest.Blocks...)
        next.Blocks[k] = *changed
        return &next, saveManifest(folder, &next)
    }
    return nil, fmt.Errorf("no row %s", id)
}

func mayHold(entry tabane.ManifestEntry, number uint64) bool {
    for _, r := range entry.IDs {
        if r.Origin == origin && r.First <= number && number <= r.Last {
            return true
        }
    }
    return false
}

func rowsOf(content []byte) ([]tabane.Row, error) {
    pages, err := tabane.ReadBlock(content)
    if err != nil {
        return nil, err
    }
    var rows []tabane.Row
    for _, page := range pages {
        r, err := page.Rows()
        if err != nil {
            return nil, err
        }
        rows = append(rows, r...)
    }
    return rows, nil
}
```

A reader that holds the first version compares the digests:

```go
func missing(held, next *tabane.Manifest) []tabane.ManifestEntry {
    have := map[string]bool{}
    for _, entry := range held.Blocks {
        have[entry.Digest] = true
    }
    var out []tabane.ManifestEntry
    for _, entry := range next.Blocks {
        if !have[entry.Digest] {
            out = append(out, entry)
        }
    }
    return out
}
```

- The rows read back carry their keys, so they keep their places when they are written again. Give
  the stem the block had, and the same `TargetRows` and `TargetVertices` if you gave any: otherwise
  the same rows get another digest, and with another stem every key is written in full
- The rows read back do not carry their dimensions. When rows of different dimensions are in one
  block, set the `Dimensions` of each row to the `Dimensions` of the shape column of the page it
  came from
- Do not write all the rows again with `WriteBlocks` after adding or removing one near the start:
  the cuts move, and every block after it changes. Write the blocks that changed
- To add a row at the end, put it after the rows of the last block and write that block with its
  stem. A row without a `Key` gets the key of its position in the block. That may be the key of
  another row once rows were taken out of the block, the block was split in two, or rows were given
  keys of their own. Then give the new row the key of the row before it followed by `RowSuffix(0)`.
  For more rows, follow the same key by `RowSuffix(1)`, `RowSuffix(2)` and so on, so that the keys
  stay short
- When a block gets too large, write its rows as two blocks

## Read files you did not write

Check the sizes a file gives, then the block against the digest its manifest gives, before you
read its rows.

```go
func readChecked(file []byte, entry tabane.ManifestEntry) ([]tabane.Row, error) {
    if entry.ContentBytes > 64<<20 || entry.RowCount > 1_000_000 {
        return nil, errors.New("a block larger than this program takes")
    }
    // The parts of a file say their sizes, and none is decompressed yet
    parts, err := tabane.FileParts(file)
    if err != nil {
        return nil, err
    }
    size := 0
    for _, part := range parts {
        size += part.ContentBytes
    }
    if size != entry.ContentBytes {
        return nil, errors.New("not the size of the manifest")
    }
    content, err := tabane.Unpack(file)
    if err != nil {
        return nil, err
    }
    if tabane.DigestOf(content) != entry.Digest {
        return nil, errors.New("not the block of the manifest")
    }
    // A page of a few dozen bytes may say it has 2^20 rows, and Rows makes a Row of each
    spans, err := tabane.ReadBlockHead(content)
    if err != nil {
        return nil, err
    }
    count := 0
    for _, span := range spans {
        count += span.Rows
    }
    if count != entry.RowCount {
        return nil, errors.New("not the number of rows of the manifest")
    }
    return rowsOf(content)
}
```

`Unpack` does not decompress the caches of a file. `ReadBlockFile` does, so before you call it with
a file you did not write, add up their `ContentBytes` (`FilePart.Caches`) as well.

The digest only says that the block is the one the manifest names. Get the manifest, or its digest,
from a place you trust.

## Keep what you made from the rows

A file may carry caches: bytes you made from the rows of a page and do not want to make again, such
as an index. They are not part of the digest, and Tabane does not read them.

```go
func keepCache(block *tabane.Block) error {
    // The part of page k is k + 1
    caches := []tabane.Cache{{Part: 1, Name: "my-index/1", Content: []byte{1, 2, 3}}}
    file, err := tabane.PackBlock(block, caches, true)
    if err != nil {
        return err
    }
    content, err := tabane.Unpack(file)
    if err != nil {
        return err
    }
    fmt.Println(tabane.DigestOf(content) == tabane.DigestOf(block.Content)) // true
    return nil
}
```

As the digest does not cover a cache, check it against the rows before you use it, or take caches only
from files you wrote.

## More

- [The reference of the API](https://pkg.go.dev/github.com/sakuzu/tabane-go)
- [The guide to the format](https://github.com/sakuzu/tabane/blob/main/GUIDE.md), down to its bytes
