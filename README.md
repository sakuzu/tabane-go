# tabane-go

[日本語](README.ja.md)

The implementation in Go of [Tabane](https://github.com/sakuzu/tabane), a format of rows written
as blocks of columns named by the SHA-256 of their content. The format, its values and its test
vectors are defined there; this module follows that document, and writes the same bytes as
[tabane-ts](https://github.com/sakuzu/tabane-ts) from the same input.

- `github.com/sakuzu/tabane-go`: blocks, files and manifests
- `github.com/sakuzu/tabane-go/value`: the values and their canonical bytes and JSON form

## Install

Go 1.26 or later.

```sh
go get github.com/sakuzu/tabane-go
```

## Writing and reading rows

A row has an id and values in columns the user names. A column is a `ShapeColumn` (points), a
`FlagColumn`, a `ValueColumn` (one value per row) or a `StructColumn` (an object per row, written
as a column per key).

```go
package main

import (
    "fmt"
    "log"

    "github.com/sakuzu/tabane-go"
    "github.com/sakuzu/tabane-go/value"
)

func main() {
    origin := "1AAAAAAAAAAAA"
    blocks, err := tabane.WriteBlocks(tabane.BlockInput{
        Stem: "V",
        Columns: map[string]tabane.ColumnType{
            "outline": tabane.ShapeColumn, "locked": tabane.FlagColumn, "data": tabane.StructColumn,
        },
        Rows: []tabane.Row{
            {ID: tabane.FormatID(origin, 1), Values: map[string]any{
                "outline": tabane.Shape{Name: "line", Depth: 1, Points: []any{
                    []float64{0, 0}, []float64{4.5, 0}, []float64{4.5, 3}}},
                "data": map[string]value.Value{"name": "Wall", "height": 2.4},
            }},
            {ID: tabane.FormatID(origin, 2), Values: map[string]any{
                "outline": tabane.Shape{Name: "point", Points: []float64{1.2, 0.8}},
                "locked":  true,
                "data":    map[string]value.Value{"name": "Lamp"},
            }},
        },
    })
    if err != nil {
        log.Fatal(err)
    }

    // A file per block, kept under the digest of its content, and the manifest that lists them
    files := map[string][]byte{}
    manifest := &tabane.Manifest{CoordinateSystem: "plan"}
    for _, block := range blocks {
        file, err := tabane.PackBlock(block, nil, true)
        if err != nil {
            log.Fatal(err)
        }
        entry, err := tabane.ManifestEntryOf(block.Content, nil)
        if err != nil {
            log.Fatal(err)
        }
        files[entry.Digest] = file
        manifest.Blocks = append(manifest.Blocks, *entry)
    }
    content, err := tabane.WriteManifest(manifest)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println("manifest", tabane.DigestOf(content))

    for _, entry := range manifest.Blocks {
        pages, _, err := tabane.ReadBlockFile(files[entry.Digest])
        if err != nil {
            log.Fatal(err)
        }
        for _, page := range pages {
            // The columns, as slices
            for _, column := range page.Columns {
                for _, form := range column.Forms {
                    fmt.Println(form.Name, form.Points)
                }
            }
            // Or a Row per row
            rows, err := page.Rows()
            if err != nil {
                log.Fatal(err)
            }
            for _, row := range rows {
                fmt.Println(row.ID, row.Values["data"])
            }
        }
    }
}
```

Files are compressed with zstd. A `Codec` of your own (`NewCodec`) says how much memory it may hold
for that.

## Documents

- [Using tabane-go](docs/usage.md): write rows, keep them as files, read them, fetch only what changed,
  and read files you did not write
- [The reference of the API](https://pkg.go.dev/github.com/sakuzu/tabane-go)
- [Tabane](https://github.com/sakuzu/tabane#readme): what the format is and when to use it

## Memory

Opening a page or a block takes memory that grows with its bytes, not with its rows: a page of a few
dozen bytes may say it has `MaxPageRows` rows. `Page.Rows`, `Page.FlatRows` and `Page.Keys` make something
of each row, so look at the `Length` of a page you did not write before you call them. The rows of
`FlatRows` that hold one value share it, so do not change it; those of `Rows` have a copy each.

A file may hold up to `MaxContentBytes` (1 GiB) once it is decompressed, and one that says more is
refused. `FileParts` gives the bytes each part, and each of its caches, says it holds, without
decompressing them. `ReadBlockFile` decompresses both, so add up both before you give it a file you
did not write.

## Errors

The errors of this package are `ErrInvalidInput`, for what was given and cannot be written, and
`ErrUnsupportedFormat`, for bytes that are not of the format. Those of the package `value` are
`value.ErrInvalidValue`. Test for them with `errors.Is`.

## Development

The tests read the vectors from a clone of `sakuzu/tabane` next to this one (`../tabane`);
`TABANE_VECTORS` names another folder of the vectors of rows.

```sh
go vet ./...
go test ./...
```

To report a problem, see [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

Copyright 2026 SAKAIDA Atsushi. Licensed under the Apache License 2.0 ([LICENSE](LICENSE)).
