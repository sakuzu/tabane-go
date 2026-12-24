// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

// Package surface fixes the public names of the packages of the module: the exported constants,
// variables, types, functions and methods of each package are the names of its list below, so
// that every change to the surface is deliberate.
package surface

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// exported returns the exported names of the package in a folder: its top-level names, and the
// methods of its exported types as Type.Method.
func exported(t *testing.T, dir string) []string {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range pkgs {
		for _, f := range p.Files {
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					if d.Recv == nil {
						out = append(out, d.Name.Name)
						continue
					}
					typ := d.Recv.List[0].Type
					if s, ok := typ.(*ast.StarExpr); ok {
						typ = s.X
					}
					if id, ok := typ.(*ast.Ident); ok && id.IsExported() {
						out = append(out, id.Name+"."+d.Name.Name)
					}
				case *ast.GenDecl:
					for _, s := range d.Specs {
						switch s := s.(type) {
						case *ast.TypeSpec:
							if s.Name.IsExported() {
								out = append(out, s.Name.Name)
							}
						case *ast.ValueSpec:
							for _, n := range s.Names {
								if n.IsExported() {
									out = append(out, n.Name)
								}
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestSurface(t *testing.T) {
	for pkg, want := range surface {
		got := exported(t, filepath.Join("..", "..", pkg))
		sort.Strings(want)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("the public names of %s are\n%s", pkg, `"`+strings.Join(got, `", "`)+`"`)
		}
	}
}

// surface holds the public names of each package.
var surface = map[string][]string{
	".": {
		"Block", "BlockInput", "Cache", "CellRevision", "CellRun", "Codec", "Codec.FileParts", "Codec.Pack",
		"Codec.PackBlock", "Codec.ReadBlockFile", "Codec.ReadBlockFileRuns", "Codec.Unpack", "CodecOptions", "Column",
		"ColumnType", "CreatedRun", "DefaultTargetBytes", "DefaultTargetRows", "DefaultTargetVertices", "Dimensions",
		"Dimensions.Stride", "ErrInvalidInput", "ErrUnsupportedFormat", "FileCache",
		"FileCache.Content", "FilePart", "FilePart.Content", "FileParts", "FlagColumn", "FlatPoints",
		"FlatPoints.WalkPoints", "Form",
		"FormatID", "IDRange", "IDRun", "Interval", "IsDigest", "IsOrigin", "KeyValues", "StructColumn", "Manifest",
		"ManifestEntry", "ManifestEntryOf", "MaxContentBytes", "MaxPageRows", "DigestOf",
		"NamedColumn", "NewCodec", "KeyRange", "Pack", "PackBlock", "PageCellRun", "ParseID", "PartMethod", "PartStored", "PartZstd", "Place", "Place.Key",
		"PointWalker", "ReadBlock", "ReadBlockFile", "ReadBlockFileRuns", "ReadBlockHead", "ReadManifest",
		"ReadPage", "ReadPageRuns", "Revision", "Row", "Page", "Page.FlatRows", "Page.Keys",
		"Page.Rows", "PageSpan", "RowSuffix", "Shape", "ShapeColumn",
		"Unpack", "ValueExtent", "Version", "ValueColumn", "WriteBlock", "WriteBlocks", "WriteManifest", "XY", "XYM",
		"XYZ", "XYZM",
	},
	"value": {
		"AppendArrayHead", "AppendEncode", "AppendKey", "AppendNumber", "AppendObjectHead",
		"AppendStringHead", "Array", "BigInteger", "BigInteger.String", "Bytes",
		"Bytes.String", "Clone", "Date", "Date.String", "DateTime",
		"DateTime.String", "Decimal", "Decimal.String", "Decode", "DecodeAt", "Duration",
		"Duration.String", "Encode", "ErrInvalidValue", "FromJSON",
		"IsSafeInteger", "IsValue", "MaxDecimalScale", "MaxDepth", "MaxOffset", "MaxSafe",
		"MustEncode", "NaN", "NewRawObject", "Object", "ParseDate", "ParseDateTime", "ParseDecimal",
		"ParseDuration", "ParseJSON", "ParseTimeOfDay", "PointPlace", "Points", "Points.Len", "Points.Nested", "RawObject", "RawObject.AppendTo",
		"RawObject.Bytes", "RawObject.Raw", "RawObject.Set", "Reference", "Reference.String", "Same",
		"SplitObject", "TimeOfDay", "TimeOfDay.String", "ToJSON", "Value", "Zone", "ZoneLocal",
		"ZoneOffset", "ZoneUTC",
	},
}
