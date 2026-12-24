# tabane-go

[English](README.md)

[Tabane](https://github.com/sakuzu/tabane) の Go の実装です。
Tabane は、行を列ごとにまとめたブロックとして書き、各ブロックを内容の SHA-256 で名付ける形式です。
形式と値とテストベクトルは、そちらで定めています。このモジュールはその仕様に従い、同じ入力から
[tabane-ts](https://github.com/sakuzu/tabane-ts) と同じバイト列を書きます。

- `github.com/sakuzu/tabane-go`。ブロックとファイルとマニフェストを扱います
- `github.com/sakuzu/tabane-go/value`。値と、その正規化したバイト列と JSON の形を扱います

## インストール

Go 1.26 以上が要ります。

```sh
go get github.com/sakuzu/tabane-go
```

## 行を書いて読む

行は id と、利用者が名前を付けた列の値を持ちます。列の型は、`ShapeColumn` (点)、`FlagColumn`、
`ValueColumn` (行ごとに 1 つの値)、`StructColumn` (行ごとのオブジェクト。キーごとの列として書きます)
の 4 つです。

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

    // ブロックごとのファイルを内容のダイジェストで持ち、マニフェストがそれを並べます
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
            // 列を slice のまま読みます
            for _, column := range page.Columns {
                for _, form := range column.Forms {
                    fmt.Println(form.Name, form.Points)
                }
            }
            // 行ごとの Row にもできます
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

ファイルは zstd で圧縮します。圧縮に使ってよいメモリーは、自分の `Codec` (`NewCodec`) で決められます。

## 文書

- [tabane-go の使い方](docs/usage.ja.md): 行を書く、ファイルに保存する、読む、変わった所だけを取得する、
  自分で書いていないファイルを読む
- [API リファレンス](https://pkg.go.dev/github.com/sakuzu/tabane-go) (英語)
- [Tabane](https://github.com/sakuzu/tabane/blob/main/README.ja.md): どんな形式で、どんな時に使うか

## メモリー

ページやブロックを開くメモリーは、行の数ではなくバイトの数に応じて増えます。数十バイトのページが、
`MaxPageRows` 行あると書いている事もあります。`Page.Rows`、`Page.FlatRows`、`Page.Keys` は行ごとに
物を作るので、自分で書いていないページでは、呼ぶ前にページの `Length` を見てください。`FlatRows` の行は
同じ値を共有するので、値を書き換えないでください。`Rows` の行は、それぞれコピーを持ちます。

ファイルの内容は、解凍して `MaxContentBytes` (1 GiB) までです。それより大きいと書いてあるファイルは
拒否します。`FileParts` は、部分と、部分ごとのキャッシュについて、書いてある内容の大きさを解凍せずに
返します。`ReadBlockFile` は両方を解凍するので、自分で書いていないファイルを渡す前に、両方の大きさを
足して確かめてください。

## エラー

このパッケージのエラーは、渡された物を書けない時は `ErrInvalidInput`、バイトが形式に合わない時は
`ErrUnsupportedFormat` です。パッケージ `value` のエラーは `value.ErrInvalidValue` です。`errors.Is` で
確かめます。

## 開発

テストは隣の `sakuzu/tabane` の clone (`../tabane`) からベクトルを読みます。
`TABANE_VECTORS` で、行のベクトルを別のフォルダーから読めます。

```sh
go vet ./...
go test ./...
```

問題の報告のしかたは [CONTRIBUTING.md](CONTRIBUTING.md) と [SECURITY.md](SECURITY.md) にあります
(英語のみ)。

Copyright 2026 SAKAIDA Atsushi。ライセンスは Apache License 2.0 です ([LICENSE](LICENSE))。
