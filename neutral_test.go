// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// neutralTerms is scripts/neutral-terms.json: what the core of this repository does not know,
// the meaning of coordinates, the earth, a product and a device. A word of Words is looked for
// in every token, a word of ProseWords in the tokens of a Markdown file and of the comments of
// code, and a string of Substrings in the text as it is. Cases are examples of the cut of a text
// into tokens that every implementation of the check passes.
type neutralTerms struct {
	Words      []string `json:"words"`
	ProseWords []string `json:"proseWords"`
	Substrings []string `json:"substrings"`
	Cases      []struct {
		Text   string   `json:"text"`
		Tokens []string `json:"tokens"`
	} `json:"cases"`
}

func loadNeutralTerms(t *testing.T) *neutralTerms {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("scripts", "neutral-terms.json"))
	if err != nil {
		t.Fatal(err)
	}
	var terms neutralTerms
	if err := json.Unmarshal(data, &terms); err != nil {
		t.Fatal(err)
	}
	// A maintainer may add lists of words of their own in scripts/terms.local/, which git ignores
	local := filepath.Join("scripts", "terms.local")
	names, err := filepath.Glob(filepath.Join(local, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var linked neutralTerms
		if err := json.Unmarshal(data, &linked); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		terms.Words = append(terms.Words, linked.Words...)
		terms.ProseWords = append(terms.ProseWords, linked.ProseWords...)
		terms.Substrings = append(terms.Substrings, linked.Substrings...)
	}
	return &terms
}

func isLowerByte(c byte) bool  { return c >= 'a' && c <= 'z' }
func isUpperByte(c byte) bool  { return c >= 'A' && c <= 'Z' }
func isDigitByte(c byte) bool  { return c >= '0' && c <= '9' }
func isLetterByte(c byte) bool { return isLowerByte(c) || isUpperByte(c) }

// cutsBefore reports whether a token ends before the byte at i of a run of ASCII letters and
// digits: between a lower-case and an upper-case letter, before the last upper-case letter of a
// run followed by a lower-case one, and between a letter and a digit.
func cutsBefore(run string, i int) bool {
	a, b := run[i-1], run[i]
	var c byte
	if i+1 < len(run) {
		c = run[i+1]
	}
	return (isLowerByte(a) && isUpperByte(b)) ||
		(isUpperByte(a) && isUpperByte(b) && isLowerByte(c)) ||
		(isLetterByte(a) && isDigitByte(b)) ||
		(isDigitByte(a) && isLetterByte(b))
}

// neutralTokens cuts a text into tokens, lower-cased, at every byte that is not an ASCII letter
// or digit and then by cutsBefore.
func neutralTokens(text string) []string {
	out := []string{}
	runs := strings.FieldsFunc(text, func(r rune) bool {
		return r > 0x7f || !(isLetterByte(byte(r)) || isDigitByte(byte(r)))
	})
	for _, run := range runs {
		start := 0
		for i := 1; i < len(run); i++ {
			if cutsBefore(run, i) {
				out = append(out, strings.ToLower(run[start:i]))
				start = i
			}
		}
		out = append(out, strings.ToLower(run[start:]))
	}
	return out
}

// commentText gives the comments of a source file, every other byte but the line breaks made a
// space, so that its lines are the lines of the file. Strings are skipped so that a slash in one
// does not start a comment; a backquoted string of Go has no escapes.
func commentText(text string, goSource bool) string {
	var out strings.Builder
	n := len(text)
	blank := func(from, to int) {
		for k := from; k < to; k++ {
			if text[k] == '\n' {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		}
	}
	for i := 0; i < n; {
		c := text[i]
		var d byte
		if i+1 < n {
			d = text[i+1]
		}
		switch {
		case c == '/' && d == '/':
			j := strings.IndexByte(text[i:], '\n')
			if j < 0 {
				j = n
			} else {
				j += i
			}
			out.WriteString(text[i:j])
			i = j
		case c == '/' && d == '*':
			j := strings.Index(text[i+2:], "*/")
			if j < 0 {
				j = n
			} else {
				j += i + 2 + 2
			}
			out.WriteString(text[i:j])
			i = j
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			escapes := !(goSource && c == '`')
			for j < n && text[j] != c {
				if c != '`' && text[j] == '\n' {
					break
				}
				if escapes && text[j] == '\\' {
					j++
				}
				j++
			}
			j = min(j+1, n)
			blank(i, j)
			i = j
		default:
			blank(i, i+1)
			i++
		}
	}
	return out.String()
}

type neutralHit struct {
	line int
	word string
}

// neutralHits gives the hits of one file in the order of its lines.
func neutralHits(path, text string, terms *neutralTerms) []neutralHit {
	lines := strings.Split(text, "\n")
	var comments []string
	if strings.HasSuffix(path, ".go") {
		comments = strings.Split(commentText(text, true), "\n")
	}
	prose := strings.HasSuffix(path, ".md")
	var hits []neutralHit
	for k, line := range lines {
		var found []string
		for _, tok := range neutralTokens(line) {
			if slices.Contains(terms.Words, tok) || (prose && slices.Contains(terms.ProseWords, tok)) {
				found = append(found, tok)
			}
		}
		if comments != nil && k < len(comments) {
			for _, tok := range neutralTokens(comments[k]) {
				if slices.Contains(terms.ProseWords, tok) {
					found = append(found, tok)
				}
			}
		}
		for _, s := range terms.Substrings {
			for rest := line; ; {
				at := strings.Index(rest, s)
				if at < 0 {
					break
				}
				found = append(found, s)
				rest = rest[at+len(s):]
			}
		}
		for _, w := range found {
			hits = append(hits, neutralHit{k + 1, w})
		}
	}
	return hits
}

// TestNeutralCases checks the cut of the texts of the cases of the list.
func TestNeutralCases(t *testing.T) {
	terms := loadNeutralTerms(t)
	if len(terms.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range terms.Cases {
		if got := neutralTokens(c.Text); !slices.Equal(got, c.Tokens) {
			t.Errorf("the cut of %q is %q, expected %q", c.Text, got, c.Tokens)
		}
	}
}

// TestNeutralTerms checks that the core (every .go file and README.md) holds no word of the
// list, and names each hit as file:line:word.
func TestNeutralTerms(t *testing.T) {
	terms := loadNeutralTerms(t)
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != "." && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") || d.Name() == "README.md" {
			files = append(files, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	var report []string
	withHits := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		hits := neutralHits(f, string(data), terms)
		if len(hits) > 0 {
			withHits++
		}
		for _, h := range hits {
			report = append(report, fmt.Sprintf("%s:%d:%s", f, h.line, h.word))
		}
	}
	if len(report) > 0 {
		t.Errorf("%d hits in %d of %d files:\n%s", len(report), withHits, len(files), strings.Join(report, "\n"))
	}
}
