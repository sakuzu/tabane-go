// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane_test

import (
	"fmt"
	"log"

	"github.com/sakuzu/tabane-go"
	"github.com/sakuzu/tabane-go/value"
)

// The example of README.md.
func Example() {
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
	// Output:
	// manifest c2c6cc8367ed07c27aa751c27e3a9305137df43d47e4d0db81873e46d1a8aead
	// line [0 0 4.5 0 4.5 3]
	// point [1.2 0.8]
	// 1AAAAAAAAAAAA-1 map[height:2.4 name:Wall]
	// 1AAAAAAAAAAAA-2 map[name:Lamp]
}
