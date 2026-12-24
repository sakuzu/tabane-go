# Changelog

All notable changes to `github.com/sakuzu/tabane-go` are recorded here. This file follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The module follows semantic versioning,
apart from the versions of the format of Tabane it implements, and each version published is
tagged `vX.Y.Z`.

## [1.0.0] - Unreleased

The first version. It implements Tabane 1.0.0, and passes its test vectors.

### Added

In `github.com/sakuzu/tabane-go`:

- Blocks: `WriteBlock` and `WriteBlocks` write them, `ReadBlock`, `ReadBlockHead` and `ReadPage` read
  them as columns, `Page.Rows` and `Page.FlatRows` as a `Row` per row
- Files: `PackBlock` and `ReadBlockFile` for blocks with their caches, `Pack`, `Unpack` and
  `FileParts` for the parts of a file, and a `Codec` that limits the memory of zstd
- Manifests: `ManifestEntryOf`, `WriteManifest`, `ReadManifest`, and `DigestOf` for digests
- Ids and suffixes of keys: `FormatID`, `ParseID`, `IsOrigin` and `RowSuffix`

In `github.com/sakuzu/tabane-go/value`: a type for each kind of value, their canonical bytes
(`Encode`, `Decode`) and their JSON form (`ParseJSON`, `FromJSON`, `ToJSON`).

What to know before you use it:

- Errors are `ErrInvalidInput`, `ErrUnsupportedFormat` and `value.ErrInvalidValue`, for `errors.Is`
- Opening a page takes memory in proportion to its bytes, not to the rows it says it has. `Page.Rows`,
  `Page.FlatRows` and `Page.Keys` make something of each row
- Rows of `Page.FlatRows` that hold the same value share it, so do not change what it returns. Those
  of `Page.Rows` have a copy each
- A file holds at most 1 GiB of content (`MaxContentBytes`), its caches included
- The dimensions of points are given, never guessed from the points: `XY` unless you say otherwise
- It has no function yet for the key after another, which tabane-ts has (`keyAfter`)
- It needs Go 1.26 or later
