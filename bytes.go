// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// maxSafe is the largest integer the format writes (2^53 - 1).
const maxSafe = 1<<53 - 1

// ErrUnsupportedFormat is the error of bytes that are not of the format.
var ErrUnsupportedFormat = errors.New("tabane: not of the format")

func formatError(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupportedFormat, fmt.Sprintf(format, a...))
}

// ErrInvalidInput is the error of rows the writer cannot write.
var ErrInvalidInput = errors.New("tabane: rows that cannot be written")

func inputError(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, a...))
}

// sink writes the bytes of the format.
type sink struct{ b []byte }

func (s *sink) byte1(b byte)   { s.b = append(s.b, b) }
func (s *sink) bytes(b []byte) { s.b = append(s.b, b...) }
func (s *sink) run(b []byte)   { s.uint(uint64(len(b))); s.b = append(s.b, b...) }
func (s *sink) str(v string)   { s.uint(uint64(len(v))); s.b = append(s.b, v...) }
func (s *sink) length() int    { return len(s.b) }
func (s *sink) finish() []byte { return s.b }
func (s *sink) uint(n uint64)  { s.b = appendUint(s.b, n) }
func (s *sink) int(n int64)    { s.b = appendInt(s.b, n) }

func appendUint(b []byte, n uint64) []byte {
	for n > 0x7f {
		b = append(b, byte(n&0x7f)|0x80)
		n >>= 7
	}
	return append(b, byte(n))
}

// appendInt writes the sign in 0x40 of the first byte with the 6 lowest bits of the magnitude.
func appendInt(b []byte, n int64) []byte {
	neg := n < 0
	m := uint64(n)
	if neg {
		m = uint64(-n)
	}
	first := byte(m & 0x3f)
	m >>= 6
	if neg {
		first |= 0x40
	}
	if m > 0 {
		first |= 0x80
	}
	b = append(b, first)
	for m > 0 {
		c := byte(m & 0x7f)
		m >>= 7
		if m > 0 {
			c |= 0x80
		}
		b = append(b, c)
	}
	return b
}

// source reads the bytes of the format.
type source struct {
	b   []byte
	pos int
}

func (r *source) done() bool { return r.pos >= len(r.b) }

func (r *source) byte1() (byte, error) {
	if r.pos >= len(r.b) {
		return 0, formatError("the bytes end early")
	}
	r.pos++
	return r.b[r.pos-1], nil
}

func (r *source) take(n uint64) ([]byte, error) {
	if n > uint64(len(r.b)-r.pos) {
		return nil, formatError("the bytes end early")
	}
	out := r.b[r.pos : r.pos+int(n)]
	r.pos += int(n)
	return out, nil
}

func (r *source) uint() (uint64, error) {
	var out uint64
	for k := 0; ; k++ {
		b, err := r.byte1()
		if err != nil {
			return 0, err
		}
		out |= uint64(b&0x7f) << (7 * k)
		if b < 0x80 {
			if k > 0 && b == 0 {
				return 0, formatError("an integer not in its fewest bytes")
			}
			if out > maxSafe {
				return 0, formatError("an integer above 2^53 - 1")
			}
			return out, nil
		}
		if k >= 7 {
			return 0, formatError("an integer above 2^53 - 1")
		}
	}
}

func (r *source) int() (int64, error) {
	first, err := r.byte1()
	if err != nil {
		return 0, err
	}
	neg := first&0x40 != 0
	out := uint64(first & 0x3f)
	if first&0x80 != 0 {
		shift := uint(6)
		for k := 0; ; k++ {
			b, err := r.byte1()
			if err != nil {
				return 0, err
			}
			out |= uint64(b&0x7f) << shift
			if b < 0x80 {
				if b == 0 {
					return 0, formatError("an integer not in its fewest bytes")
				}
				break
			}
			if k >= 7 {
				return 0, formatError("an integer above 2^53 - 1")
			}
			shift += 7
		}
	}
	if out > maxSafe {
		return 0, formatError("an integer above 2^53 - 1")
	}
	if neg && out == 0 {
		return 0, formatError("the integer -0")
	}
	if neg {
		return -int64(out), nil
	}
	return int64(out), nil
}

// count reads a count of things of at least each bytes each, checked against the bytes left.
func (r *source) count(each int) (int, error) {
	n, err := r.uint()
	if err != nil {
		return 0, err
	}
	if n*uint64(each) > uint64(len(r.b)-r.pos) {
		return 0, formatError("a count larger than the bytes left")
	}
	return int(n), nil
}

func (r *source) run() ([]byte, error) {
	n, err := r.uint()
	if err != nil {
		return nil, err
	}
	return r.take(n)
}

func (r *source) str() (string, error) {
	b, err := r.run()
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", formatError("a string that is not UTF-8")
	}
	return string(b), nil
}
