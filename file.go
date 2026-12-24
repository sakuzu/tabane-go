// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"sync"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

// The magic of a file, TBNF.
var fileMagic = []byte("TBNF")

// PartMethod is how a part of a file holds its content.
type PartMethod string

// The methods of the parts of a file.
const (
	// PartStored holds the content as it is
	PartStored PartMethod = "stored"
	// PartZstd holds the content compressed with zstd
	PartZstd PartMethod = "zstd"
)

// The numbers of the methods in a file.
const (
	partStored = 0
	partZstd   = 1
)

// MaxContentBytes is the most bytes of content a file is read to (a file that says more is refused).
const MaxContentBytes = 1 << 30

// CodecOptions says how much memory a Codec may hold for zstd. 0 is the default of zstd for each.
// The bytes of zstd may differ with them; the content, and so its digest, do not.
type CodecOptions struct {
	// Encoders is the most parts compressed at once. Each encoder holds its window and its tables,
	// and a part waits for a free one (the default: one per GOMAXPROCS)
	Encoders int
	// WindowBytes is the window of an encoder: a power of 2 from 1 KiB to 512 MiB. A smaller window
	// holds less and may compress less
	WindowBytes int
	// Decoders is the most parts decompressed at once
	Decoders int
}

// Codec compresses and decompresses the parts and the caches of files, within its options. It may
// be used by many goroutines at once. The functions of the same names use one of the default
// options.
type Codec struct {
	encoder *zstd.Encoder
	decoder *zstd.Decoder
}

// NewCodec returns a Codec of the options given.
func NewCodec(options CodecOptions) (*Codec, error) {
	var encoding []zstd.EOption
	if options.Encoders != 0 {
		encoding = append(encoding, zstd.WithEncoderConcurrency(options.Encoders))
	}
	if options.WindowBytes != 0 {
		encoding = append(encoding, zstd.WithWindowSize(options.WindowBytes))
	}
	encoder, err := zstd.NewWriter(nil, encoding...)
	if err != nil {
		return nil, inputError("the options of a codec: %v", err)
	}
	decoding := decoderOptions()
	if options.Decoders != 0 {
		decoding = append(decoding, zstd.WithDecoderConcurrency(options.Decoders))
	}
	decoder, err := zstd.NewReader(nil, decoding...)
	if err != nil {
		return nil, inputError("the options of a codec: %v", err)
	}
	return &Codec{encoder: encoder, decoder: decoder}, nil
}

func decoderOptions() []zstd.DOption {
	return []zstd.DOption{zstd.WithDecoderMaxMemory(MaxContentBytes), zstd.WithDecodeAllCapLimit(true)}
}

// defaultCodec is the Codec of the functions of this package.
var defaultCodec = sync.OnceValue(func() *Codec {
	// The default options are always good
	c, _ := NewCodec(CodecOptions{})
	return c
})

// DigestOf returns the digest of a content: its SHA-256 in lowercase hex.
func DigestOf(content []byte) string {
	h := sha256.Sum256(content)
	return hex.EncodeToString(h[:])
}

// IsDigest reports whether s is a digest: 64 lowercase hex digits.
func IsDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Cache is bytes the user of the format keeps after a part of a file (a page), so as not to
// make them again from its rows: the part it follows (numbered from 0; the part of page k of
// a block is k + 1), its name (one or more characters) and its content. The format reads neither
// its name nor its content (SPEC.md, section 6).
type Cache struct {
	Part    int
	Name    string
	Content []byte
}

type stored struct {
	method       byte
	contentBytes int
	stored       []byte
}

func (c *Codec) storeOf(raw []byte, compress bool) stored {
	if compress && len(raw) > 0 {
		if packed := c.encoder.EncodeAll(raw, nil); len(packed) < len(raw) {
			return stored{partZstd, len(raw), packed}
		}
	}
	return stored{partStored, len(raw), raw}
}

// Pack returns the file of a content cut where its parts end, and of the caches after their
// parts (SPEC.md, section 6), each part and each cache compressed with zstd when compress is true
// and it gets smaller. The caches are put in the order of their parts, then of their names; no
// cache follows the first part, which is never one page. Caches may be nil.
func Pack(content []byte, partEnds []int, caches []Cache, compress bool) ([]byte, error) {
	return defaultCodec().Pack(content, partEnds, caches, compress)
}

// Pack is the function Pack, within the options of the Codec.
func (c *Codec) Pack(content []byte, partEnds []int, caches []Cache, compress bool) ([]byte, error) {
	var ends []int
	for k, end := range partEnds {
		if end < 0 || end > len(content) || k > 0 && end < partEnds[k-1] {
			return nil, inputError("the partEnds of a file are not in order")
		}
		if end > 0 && end < len(content) {
			ends = append(ends, end)
		}
	}
	ends = append(ends, len(content))
	var parts []stored
	start := 0
	for _, end := range ends {
		parts = append(parts, c.storeOf(content[start:end], compress))
		start = end
	}
	sorted := append([]Cache(nil), caches...)
	for _, cache := range sorted {
		if cache.Part < 1 || cache.Part >= len(parts) {
			return nil, inputError("a cache after the part %d", cache.Part)
		}
		if cache.Name == "" || !utf8.ValidString(cache.Name) {
			return nil, inputError("a cache without a name")
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Part != sorted[j].Part {
			return sorted[i].Part < sorted[j].Part
		}
		return sorted[i].Name < sorted[j].Name
	})
	for k := 1; k < len(sorted); k++ {
		if sorted[k].Part == sorted[k-1].Part && sorted[k].Name == sorted[k-1].Name {
			return nil, inputError("two caches of the name %s", sorted[k].Name)
		}
	}
	cacheStored := make([]stored, len(sorted))
	for k, cache := range sorted {
		cacheStored[k] = c.storeOf(cache.Content, compress)
	}
	out := &sink{}
	out.bytes(fileMagic)
	out.uint(uint64(len(parts)))
	for _, f := range parts {
		out.byte1(f.method)
		out.uint(uint64(f.contentBytes))
		out.uint(uint64(len(f.stored)))
	}
	out.uint(uint64(len(sorted)))
	for k, cache := range sorted {
		out.uint(uint64(cache.Part))
		out.str(cache.Name)
		out.byte1(cacheStored[k].method)
		out.uint(uint64(cacheStored[k].contentBytes))
		out.uint(uint64(len(cacheStored[k].stored)))
	}
	next := 0
	for p, f := range parts {
		out.bytes(f.stored)
		for ; next < len(sorted) && sorted[next].Part == p; next++ {
			out.bytes(cacheStored[next].stored)
		}
	}
	return out.finish(), nil
}

// PackBlock returns the file of a block: its head and each page in a part of its own, and
// the caches after the parts of their pages (nil for none).
func PackBlock(b *Block, caches []Cache, compress bool) ([]byte, error) {
	return defaultCodec().PackBlock(b, caches, compress)
}

// PackBlock is the function PackBlock, within the options of the Codec.
func (c *Codec) PackBlock(b *Block, caches []Cache, compress bool) ([]byte, error) {
	for _, cache := range caches {
		if cache.Part < 1 || cache.Part >= len(b.PartEnds) {
			return nil, inputError("a cache after the part %d", cache.Part)
		}
	}
	return c.Pack(b.Content, b.PartEnds, caches, compress)
}

// FileCache is a cache of a file, as stored.
type FileCache struct {
	Name   string
	Method PartMethod
	// ContentBytes is the number of bytes of its content
	ContentBytes int
	// Stored is the bytes of the cache as the file holds them
	Stored []byte
	// codec decompresses it (nil: the default)
	codec *Codec
}

// FilePart is a part of a file.
type FilePart struct {
	Method PartMethod
	// ContentBytes is the number of bytes of the content the part holds
	ContentBytes int
	// Stored is the bytes of the part as the file holds them
	Stored []byte
	// Caches are the caches that follow the part, in the order of their names
	Caches []FileCache
	// codec decompresses it (nil: the default)
	codec *Codec
}

type storedHead struct {
	method       PartMethod
	contentBytes uint64
	stored       uint64
}

func readStoredHead(r *source) (storedHead, error) {
	m, err := r.byte1()
	if err != nil {
		return storedHead{}, err
	}
	if m != partStored && m != partZstd {
		return storedHead{}, formatError("a part of %d", m)
	}
	raw, err := r.uint()
	if err != nil {
		return storedHead{}, err
	}
	n, err := r.uint()
	if err != nil {
		return storedHead{}, err
	}
	if m == partStored && raw != n {
		return storedHead{}, formatError("a stored part of two lengths")
	}
	method := PartStored
	if m == partZstd {
		method = PartZstd
	}
	return storedHead{method, raw, n}, nil
}

// FileParts reads the parts of a file, each with the caches that follow it.
func FileParts(file []byte) ([]FilePart, error) { return defaultCodec().FileParts(file) }

// FileParts is the function FileParts: the Content of its parts and caches is within the options
// of the Codec.
func (c *Codec) FileParts(file []byte) ([]FilePart, error) {
	r := &source{b: file}
	magic, err := r.take(4)
	if err != nil || !bytes.Equal(magic, fileMagic) {
		return nil, formatError("not a file")
	}
	count, err := r.count(3)
	if err != nil {
		return nil, err
	}
	heads := make([]storedHead, count)
	// The bytes of the content and of the caches together
	total := uint64(0)
	for k := range heads {
		if heads[k], err = readStoredHead(r); err != nil {
			return nil, err
		}
		total += heads[k].contentBytes
		if total > MaxContentBytes {
			return nil, formatError("a content of more than %d bytes", MaxContentBytes)
		}
	}
	cc, err := r.count(5)
	if err != nil {
		return nil, err
	}
	type cacheHead struct {
		part int
		name string
		head storedHead
	}
	caches := make([]cacheHead, cc)
	for k := range caches {
		part, err := r.uint()
		if err != nil {
			return nil, err
		}
		name, err := r.str()
		if err != nil {
			return nil, err
		}
		if part < 1 || part >= uint64(count) {
			return nil, formatError("a cache after a part that is not one page")
		}
		if name == "" {
			return nil, formatError("a cache without a name")
		}
		if k > 0 && (caches[k-1].part > int(part) || caches[k-1].part == int(part) && caches[k-1].name >= name) {
			return nil, formatError("caches out of their order")
		}
		h, err := readStoredHead(r)
		if err != nil {
			return nil, err
		}
		total += h.contentBytes
		if total > MaxContentBytes {
			return nil, formatError("a content of more than %d bytes", MaxContentBytes)
		}
		caches[k] = cacheHead{int(part), name, h}
	}
	parts := make([]FilePart, count)
	next := 0
	for p, h := range heads {
		b, err := r.take(h.stored)
		if err != nil {
			return nil, err
		}
		parts[p] = FilePart{Method: h.method, ContentBytes: int(h.contentBytes), Stored: b, codec: c}
		for ; next < len(caches) && caches[next].part == p; next++ {
			cache := caches[next]
			b, err := r.take(cache.head.stored)
			if err != nil {
				return nil, err
			}
			parts[p].Caches = append(parts[p].Caches, FileCache{Name: cache.name, Method: cache.head.method,
				ContentBytes: int(cache.head.contentBytes), Stored: b, codec: c})
		}
	}
	if !r.done() {
		return nil, formatError("bytes are left after the parts")
	}
	return parts, nil
}

// maxRatio is the most bytes of content a byte of zstd gives: a block gives 128 KiB at most, and takes
// 4 bytes at least.
const maxRatio = 128 << 10 / 4

// largePart is the bytes of the content of a part that is read by a decoder of its own.
const largePart = 1 << 20

func contentOf(c *Codec, method PartMethod, storedBytes []byte, contentBytes int) ([]byte, error) {
	if method == PartStored {
		return storedBytes, nil
	}
	// The length is what the file says: nothing is made for a length its bytes cannot give
	if uint64(contentBytes) > uint64(len(storedBytes))*maxRatio {
		return nil, formatError("a part that does not hold its length")
	}
	if c == nil {
		c = defaultCodec()
	}
	decoder := c.decoder
	if contentBytes >= largePart {
		// A decoder keeps what it read and wrote last, one for each it runs at once
		var err error
		if decoder, err = zstd.NewReader(nil, append(decoderOptions(), zstd.WithDecoderConcurrency(1))...); err != nil {
			return nil, formatError("a part that does not decompress: %v", err)
		}
		defer decoder.Close()
	}
	out, err := decoder.DecodeAll(storedBytes, make([]byte, 0, contentBytes))
	if err != nil {
		return nil, formatError("a part that does not decompress: %v", err)
	}
	if len(out) != contentBytes {
		return nil, formatError("a part that does not hold its length")
	}
	return out, nil
}

// Content returns the content of a part.
func (f FilePart) Content() ([]byte, error) {
	return contentOf(f.codec, f.Method, f.Stored, f.ContentBytes)
}

// Content returns the content of a cache.
func (c FileCache) Content() ([]byte, error) {
	return contentOf(c.codec, c.Method, c.Stored, c.ContentBytes)
}

// Unpack returns the content of a file (its caches are not read).
func Unpack(file []byte) ([]byte, error) { return defaultCodec().Unpack(file) }

// Unpack is the function Unpack, within the options of the Codec.
func (c *Codec) Unpack(file []byte) ([]byte, error) {
	parts, err := c.FileParts(file)
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, f := range parts {
		c, err := f.Content()
		if err != nil {
			return nil, err
		}
		out = append(out, c...)
	}
	return out, nil
}

// ReadBlockFile reads the pages of a file of a block, a part at a time when its parts are
// those of its pages, else from its whole content, and the caches that follow them, whose
// content it gives as it is. A cache after a part that is not one page is refused.
// The memory it takes grows with the bytes of the content and the caches, decompressed: a file of
// few bytes may hold up to MaxContentBytes of them.
func ReadBlockFile(file []byte) ([]*Page, []Cache, error) {
	return defaultCodec().ReadBlockFile(file)
}

// ReadBlockFile is the function ReadBlockFile, within the options of the Codec.
func (c *Codec) ReadBlockFile(file []byte) ([]*Page, []Cache, error) {
	return c.ReadBlockFileRuns(file, "")
}

// ReadBlockFileRuns is ReadBlockFile that reads each page as ReadPageRuns does.
func ReadBlockFileRuns(file []byte, prefix string) ([]*Page, []Cache, error) {
	return defaultCodec().ReadBlockFileRuns(file, prefix)
}

// ReadBlockFileRuns is the function ReadBlockFileRuns, within the options of the Codec.
func (c *Codec) ReadBlockFileRuns(file []byte, prefix string) ([]*Page, []Cache, error) {
	parts, err := c.FileParts(file)
	if err != nil {
		return nil, nil, err
	}
	var caches []Cache
	for p, f := range parts {
		for _, cache := range f.Caches {
			b, err := cache.Content()
			if err != nil {
				return nil, nil, err
			}
			caches = append(caches, Cache{Part: p, Name: cache.Name, Content: b})
		}
	}
	if len(parts) >= 2 {
		head, err := parts[0].Content()
		if err != nil {
			return nil, nil, err
		}
		if spans, ok := headOfPart(head); ok && len(spans) == len(parts)-1 {
			match := true
			for k, s := range spans {
				if parts[k+1].ContentBytes != s.length {
					match = false
				}
			}
			if match {
				out := make([]*Page, len(spans))
				for k, s := range spans {
					b, err := parts[k+1].Content()
					if err != nil {
						return nil, nil, err
					}
					g, err := ReadPageRuns(b, prefix)
					if err != nil {
						return nil, nil, err
					}
					if g.Length != s.rows {
						return nil, nil, formatError("a page of other rows than the head says")
					}
					out[k] = g
				}
				if _, err := parentsOfPages(out); err != nil {
					return nil, nil, err
				}
				return out, caches, nil
			}
		}
	}
	if len(caches) > 0 {
		return nil, nil, formatError("a cache after a part that is not one page")
	}
	content, err := c.Unpack(file)
	if err != nil {
		return nil, nil, err
	}
	pages, err := readBlockRuns(content, prefix)
	if err != nil {
		return nil, nil, err
	}
	return pages, nil, nil
}

type pageHead struct{ rows, length int }

// headOfPart reads the pages a part says, when it is the head of a block and nothing more.
func headOfPart(b []byte) ([]pageHead, bool) {
	r := &source{b: b}
	magic, err := r.take(4)
	if err != nil || !bytes.Equal(magic, blockMagic) {
		return nil, false
	}
	if v, err := r.uint(); err != nil || v != Version {
		return nil, false
	}
	count, err := r.count(2)
	if err != nil {
		return nil, false
	}
	out := make([]pageHead, count)
	for k := range out {
		rows, err1 := r.uint()
		length, err2 := r.uint()
		if err1 != nil || err2 != nil || rows > MaxPageRows || length > MaxContentBytes {
			return nil, false
		}
		out[k] = pageHead{int(rows), int(length)}
	}
	return out, r.done()
}
