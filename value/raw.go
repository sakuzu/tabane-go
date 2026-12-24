// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package value

import (
	"sort"
	"unicode/utf8"
)

// SplitObject checks that b is the canonical bytes of one object and returns the canonical bytes
// of each of its members, without decoding them, for a program that passes them on as they are.
func SplitObject(b []byte) (map[string][]byte, error) {
	r := &reader{b: b}
	kind, err := r.byte1()
	if err != nil {
		return nil, err
	}
	if kind != kindObject {
		return nil, valueError("not an object")
	}
	n, err := r.uvarint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(b)-r.at) {
		return nil, valueError("the bytes end too early")
	}
	out := make(map[string][]byte, n)
	last := ""
	for i := uint64(0); i < n; i++ {
		k, err := r.string()
		if err != nil {
			return nil, err
		}
		if i > 0 && k <= last {
			return nil, valueError("the keys of an object are not in order or are repeated")
		}
		last = k
		start := r.at
		if _, err := r.value(1); err != nil {
			return nil, err
		}
		out[k] = b[start:r.at]
	}
	if r.at != len(b) {
		return nil, valueError("bytes are left over after the value")
	}
	return out, nil
}

// RawObject builds the canonical bytes of an object from the canonical bytes of its members.
type RawObject struct {
	keys []string
	vals map[string][]byte
}

// NewRawObject returns an empty object to build.
func NewRawObject() *RawObject {
	return &RawObject{vals: map[string][]byte{}}
}

// Raw sets a member to bytes that are already the canonical bytes of a value.
func (o *RawObject) Raw(key string, b []byte) *RawObject {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = b
	return o
}

// Set sets a member to a value.
func (o *RawObject) Set(key string, v Value) *RawObject {
	return o.Raw(key, MustEncode(v))
}

// Bytes returns the canonical bytes of the object.
func (o *RawObject) Bytes() []byte {
	return o.AppendTo(nil)
}

// AppendTo appends the canonical bytes of the object to dst.
func (o *RawObject) AppendTo(dst []byte) []byte {
	keys := append([]string(nil), o.keys...)
	sort.Strings(keys)
	dst = appendUvarint(append(dst, kindObject), uint64(len(keys)))
	for _, k := range keys {
		if !utf8.ValidString(k) {
			panic("a key that is not UTF-8")
		}
		dst = appendString(dst, k)
		dst = append(dst, o.vals[k]...)
	}
	return dst
}
