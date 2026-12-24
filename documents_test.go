// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocuments runs the code of each document: its pieces of Go, one after the other, are one
// program.
func TestDocuments(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program per document")
	}
	pieces := regexp.MustCompile("(?ms)^```go\n(.*?)^```$")
	for path, printed := range map[string]string{
		"README.md":        "",
		"README.ja.md":     "",
		"docs/usage.md":    "to fetch: 1 of 5\n1000 rows\ntrue\n2026-12-24 12.50 <nil>\ntrue\n",
		"docs/usage.ja.md": "to fetch: 1 of 5\n1000 rows\ntrue\n2026-12-24 12.50 <nil>\ntrue\n",
	} {
		t.Run(path, func(t *testing.T) {
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var code strings.Builder
			for _, piece := range pieces.FindAllSubmatch(text, -1) {
				code.Write(piece[1])
			}
			file := filepath.Join(t.TempDir(), "main.go")
			if err := os.WriteFile(file, []byte(code.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("go", "run", file).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.HasSuffix(string(out), printed) {
				t.Fatalf("printed\n%s\nwhich does not end with\n%s", out, printed)
			}
		})
	}
}
