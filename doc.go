// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

// Package tabane reads and writes the Tabane format: rows written as blocks of columns, each
// block named by the SHA-256 of its content, and manifests that list the blocks of a set of rows.
//
// The format and its test vectors are those of github.com/sakuzu/tabane (its SPEC.md). This
// package is the implementation in Go; package value holds the values and their canonical bytes.
//
// It writes the same bytes as the implementation in TypeScript (github.com/sakuzu/tabane-ts) from
// the same input: rows of columns of a name and a type the user gives (shape, flag, value, struct),
// each row of the dimensions it gives, and files of blocks with the caches the user keeps after
// their pages, or with none.
package tabane
