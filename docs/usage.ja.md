# tabane-go の使い方

[English](usage.md)

行を書く、ファイルに保存する、読む、変わった所だけを取得する、自分で書いていないファイルを読む、の
順に説明します。コードは 1 つのプログラムの関数です。ブロック、ページ、マニフェストが何かは、
[Tabane の README](https://github.com/sakuzu/tabane/blob/main/README.ja.md) にあります。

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

## 行を書く

列に名前と型を付け、行を順に渡します。

```go
// origin は、どこで作った id かを表す 13 桁。行に番号を付けるプログラムごとに 1 つ
const origin = "1AAAAAAAAAAAA"

var columns = map[string]tabane.ColumnType{
    "outline": tabane.ShapeColumn,  // 点。名前と深さを持つ
    "locked":  tabane.FlagColumn,   // 付いているかどうか
    "data":    tabane.StructColumn, // 1 行に 1 つのオブジェクト。キーごとの列に分けて書く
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

- `Depth` は、点が何段のリストに入っているかです。1 つの点は 0、点のリストは 1、リストのリストは 2、
  もう 1 段深い物は 3 です。`Name` は自由に付けられ、Tabane は読みません
- 値の無い列は、行に書きません
- 値の数は `float64` で渡します
- 点は x と y の 2 つの値を持ちます。3 つか 4 つの時は、入力か行に `Dimensions` (`XYZ`、`XYM`、`XYZM`) を
  渡します
- `Parent` と `Stem` は行の位置を決めます。行は親 (無い時は空の文字列) に属し、stem と番号から作ったキーを
  持ちます
- `TargetBytes` を渡さない時、`WriteBlocks` は 4 MiB でブロックを区切ります。小さくすると、変更の後に
  取得する量は減り、ファイルの数は増えます。ただし、ブロックは 1 ページより小さくなりません。1 ページは、
  `TargetRows` と `TargetVertices` を渡さない時、1,000 行か 40,000 点までです
  (1 行でそれより多くの点を持つ行は、1 行で 1 ページになります)

書けない物があると、`ErrInvalidInput` を返します。id やキーの重なりと、キーの順は確かめません。

## JSON に無い値

`ValueColumn` と `StructColumn` の列には、`nil`、`bool`、`float64`、`string`、`value.Array`、`value.Object`
のほかに、`value` パッケージの `BigInteger`、`Decimal`、`Bytes`、`Date`、`TimeOfDay`、`DateTime`、
`Duration`、`Reference` を入れられます。

```go
func writeTyped() error {
    price, err := value.ParseDecimal("12.50") // 桁を保つ。12.5 とは別の値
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
            ID: "desk 7", // id には自由な文字列も使える
            Values: map[string]any{
                "checked": checked,
                "data":    map[string]value.Value{"price": price, "note": nil}, // nil は値の null。値が無い時はキーを書かない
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

- `{"$decimal": "12.50"}` のようなオブジェクトは、キーが 1 つのオブジェクトとして保存します。`Decimal` に
  するには `value.FromJSON` を使います
- マニフェストにあるのは、`FormatID` で作る id の範囲だけです。文字列の id からブロックを探すには、自分で
  索引を持ってください

## ファイルに保存する

ブロックごとに 1 つのファイルを、ダイジェストの名前で保存します。マニフェストはブロックの一覧で、これにも
ダイジェストがあります。上書きするのは、今のマニフェストがどれかを書いた最後のファイルだけです。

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
    file, err := tabane.PackBlock(block, nil, true) // キャッシュは無し、圧縮する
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

`CoordinateSystem` は、x と y が何の座標かを、マニフェストを読む人のために書く名前です。Tabane は
読みません。マニフェストの内容は `ReadManifest` で読み戻せます。

## 行を読む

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

    // 列として読む。行ごとの Row は作らない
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

    // 行ごとの Row として読む
    rows, err := page.Rows()
    if err != nil {
        return err
    }
    fmt.Println(rows[0].ID, rows[0].Values["data"])
    return nil
}
```

`Page.FlatRows` も行ごとの `Row` を返し、使うメモリーは少なくなります。図形の点は 1 つのスライスのままで、
同じ値を持つ行はその値を共有するので、返された物は書き換えないでください。

## 行を変更し、変わった所だけを取得する

行を変更するには、その行のブロックを見つけて書き直し、新しいマニフェストを作ります。ほかのブロックの項目は
そのまま使います。

```go
func change(folder string, manifest *tabane.Manifest, id string) (*tabane.Manifest, error) {
    _, number, _ := tabane.ParseID(id)
    for k, entry := range manifest.Blocks {
        // 範囲で分かるのは、id があるかもしれない事だけ。あるかどうかは行を見る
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
            Stem: pages[0].Places[0].Stem, // 元のブロックの stem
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

最初の版を持っている読み手は、ダイジェストを比べます。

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

- 読み戻した行はキーを持っているので、書き直しても位置は変わりません。stem は元のブロックの物を渡し、
  `TargetRows` や `TargetVertices` を渡していた時は、それも同じ値を渡します。違う値を渡すと、同じ行でも
  ダイジェストが変わります。stem が違う時は、キーを 1 つずつ全部書くので大きくもなります
- 読み戻した行は次元を持っていません。次元の違う行が 1 つのブロックにある時は、行ごとに、その行があった
  ページの `shape` 列の `Dimensions` を、行の `Dimensions` に渡します
- 先頭の近くで行を足したり消したりした後に、`WriteBlocks` で全部の行を書き直さないでください。区切りが
  ずれて、それより後のブロックが全部変わります。変わったブロックだけを書きます
- 末尾に行を足すには、最後のブロックの行の後に置き、元の stem で書き直します。`Key` の無い行には、ブロックの
  中の位置で決まるキーが付きます。ブロックから行を取り除いた後、ブロックを 2 つに分けた後、自分でキーを
  付けた行がある時は、ほかの行のキーと重なることがあります。その時は、
  前の行のキーに `RowSuffix(0)` をつないだキーを付けます。続けて何行も足す時は、同じキーに
  `RowSuffix(1)`、`RowSuffix(2)` とつないでいくと、キーが長くなりません
- ブロックが大きくなりすぎたら、行を 2 つのブロックに分けて書きます

## 自分で書いていないファイルを読む

行を読む前に、ファイルに書いてある大きさを調べ、次にブロックをマニフェストのダイジェストと照らし合わせます。

```go
func readChecked(file []byte, entry tabane.ManifestEntry) ([]tabane.Row, error) {
    if entry.ContentBytes > 64<<20 || entry.RowCount > 1_000_000 {
        return nil, errors.New("a block larger than this program takes")
    }
    // 部分ごとに書いてある大きさを読む。まだ何も解凍しない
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
    // 数十バイトのページが 2^20 行あると書いている事もあり、Rows は行ごとに Row を作る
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

`Unpack` は、ファイルのキャッシュを解凍しません。`ReadBlockFile` は解凍するので、自分で書いていない
ファイルを渡す前に、キャッシュの `ContentBytes` (`FilePart.Caches`) も足して確かめてください。

ダイジェストで分かるのは、マニフェストに書いてあるブロックと同じ物だという事だけです。マニフェストか、その
ダイジェストは、信頼できる所から受け取ってください。

## 行から作った物を保存する

ファイルにはキャッシュを付けられます。索引のように、ページの行から作った物で、作り直したくない物を入れます。
キャッシュはダイジェストに含まれず、Tabane は中を読みません。

```go
func keepCache(block *tabane.Block) error {
    // ページ k の部分の番号は k + 1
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

ダイジェストはキャッシュを保証しないので、使う前に行と照らし合わせるか、自分で書いたファイルの物だけを使って
ください。

## ほかの文書

- [API リファレンス](https://pkg.go.dev/github.com/sakuzu/tabane-go) (英語)
- [形式の解説](https://github.com/sakuzu/tabane/blob/main/GUIDE.ja.md)。バイト列まで説明します
