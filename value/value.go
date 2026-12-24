// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

// Package value holds the values of Tabane and their canonical bytes (SPEC.md of
// github.com/sakuzu/tabane, section 2).
//
// A value is one of these Go types:
//
//   - nil (null)
//   - bool
//   - float64 (a number, NaN and the infinities included; 1 and 1.0 are one value, 0 and -0 are
//     two)
//   - BigInteger (an integer outside -(2^53 - 1) to 2^53 - 1)
//   - Decimal
//   - string (well-formed UTF-8)
//   - Bytes
//   - Date
//   - TimeOfDay
//   - DateTime
//   - Duration
//   - Reference
//   - []Value (an array)
//   - map[string]Value (an object)
//   - *Points (an array of arrays of numbers, held in one run: only DecodeAt makes one)
//
// The canonical form writes a value as one byte of its kind followed by its contents, so that
// the same value gives the same bytes in every implementation. Arrays and objects nest at most
// MaxDepth deep.
package value

import (
	"bytes"
	"math"
	"math/big"
	"unicode/utf8"
)

// Value is a value of Tabane: nil, bool, float64, BigInteger, Decimal, string, Bytes, Date,
// TimeOfDay, DateTime, Duration, Reference, []Value, map[string]Value or *Points.
type Value = any

// Object is an object value.
type Object = map[string]Value

// Array is an array value.
type Array = []Value

// MaxDepth is the deepest nesting of arrays and objects a value may have.
const MaxDepth = 32

// MaxSafe is the largest integer a number holds exactly (2^53 - 1).
const MaxSafe = 1<<53 - 1

// IsSafeInteger reports whether a number is an integer from -(2^53 - 1) to 2^53 - 1.
func IsSafeInteger(f float64) bool {
	return f == math.Trunc(f) && math.Abs(f) <= MaxSafe
}

// NaN is the one NaN of Tabane, with the bits 7ff8000000000000 (math.NaN has other bits).
var NaN = math.Float64frombits(nanBits)

const nanBits = 0x7ff8000000000000

// isFinite reports whether a number is neither NaN nor an infinity.
func isFinite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// IsValue reports whether v is a value of Tabane (numbers, NaN and the infinities
// included, well-formed strings, nesting at most MaxDepth deep).
func IsValue(v Value) bool {
	return isValue(v, 0)
}

func isValue(v Value, depth int) bool {
	switch x := v.(type) {
	case nil, bool, float64, Bytes:
		return true
	case Date:
		return x.check() == nil
	case DateTime:
		return x.check() == nil
	case TimeOfDay:
		return x.check() == nil
	case Duration:
		return x.check() == nil
	case BigInteger:
		return x.check() == nil
	case Decimal:
		return x.check() == nil
	case Reference:
		return x.check() == nil
	case string:
		return utf8.ValidString(x)
	case *Points:
		return x.fits(depth)
	case []Value:
		if depth >= MaxDepth {
			return false
		}
		for _, e := range x {
			if !isValue(e, depth+1) {
				return false
			}
		}
		return true
	case map[string]Value:
		if depth >= MaxDepth {
			return false
		}
		for k, e := range x {
			if !utf8.ValidString(k) || !isValue(e, depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

// Points is a list of points held in one run of numbers, not as an array of arrays: what DecodeAt
// gives for a long list of points. It is the same value as those arrays in every function of this
// package, and its canonical bytes are theirs. It is not changed once made.
type Points struct {
	// Stride is the number of values of each point
	Stride int
	// Flat holds the values of the points, one point after the other
	Flat []float64
}

// Len returns the number of points.
func (p *Points) Len() int {
	if p.Stride <= 0 {
		return 0
	}
	return len(p.Flat) / p.Stride
}

// Nested returns the points as an array of arrays.
func (p *Points) Nested() []Value {
	out := make([]Value, p.Len())
	for i := range out {
		point := make([]Value, p.Stride)
		for k := range point {
			point[k] = p.Flat[i*p.Stride+k]
		}
		out[i] = point
	}
	return out
}

// fits reports whether the points are a value at a depth: each of the same number of values, and
// not nested deeper than MaxDepth.
func (p *Points) fits(depth int) bool {
	if p == nil || depth >= MaxDepth {
		return false
	}
	return len(p.Flat) == 0 || p.Stride > 0 && len(p.Flat)%p.Stride == 0 && depth+1 < MaxDepth
}

// sameNumber reports whether two numbers are the same value.
func sameNumber(x, y float64) bool {
	if math.IsNaN(x) && math.IsNaN(y) {
		return true
	}
	return math.Float64bits(x) == math.Float64bits(y)
}

// samePoints reports whether a value is the same value as some points.
func samePoints(p *Points, b Value) bool {
	switch y := b.(type) {
	case *Points:
		if y == nil || p.Len() != y.Len() || p.Len() > 0 && p.Stride != y.Stride {
			return false
		}
		for i, x := range p.Flat {
			if !sameNumber(x, y.Flat[i]) {
				return false
			}
		}
		return true
	case []Value:
		if p.Len() != len(y) {
			return false
		}
		for i, e := range y {
			point, ok := e.([]Value)
			if !ok || len(point) != p.Stride {
				return false
			}
			for k, c := range point {
				n, ok := c.(float64)
				if !ok || !sameNumber(p.Flat[i*p.Stride+k], n) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// Same reports whether two values are the same value: of the same kind, and an integer and the
// same float64 are the same, NaN is the same as NaN, 0 and -0 are not, a decimal keeps its scale,
// a date-time its zone and offset, and the keys of an object are in any order.
func Same(a, b Value) bool {
	if _, ok := b.(*Points); ok {
		a, b = b, a
	}
	switch x := a.(type) {
	case *Points:
		return x != nil && samePoints(x, b)
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && sameNumber(x, y)
	case string:
		y, ok := b.(string)
		return ok && x == y
	case Date:
		y, ok := b.(Date)
		return ok && x == y
	case DateTime:
		y, ok := b.(DateTime)
		return ok && x == y
	case TimeOfDay:
		y, ok := b.(TimeOfDay)
		return ok && x == y
	case Duration:
		y, ok := b.(Duration)
		return ok && x == y
	case BigInteger:
		y, ok := b.(BigInteger)
		return ok && x == y
	case Decimal:
		y, ok := b.(Decimal)
		return ok && x.Scale == y.Scale && x.Coefficient != nil && y.Coefficient != nil &&
			x.Coefficient.Cmp(y.Coefficient) == 0
	case Bytes:
		y, ok := b.(Bytes)
		return ok && bytes.Equal(x, y)
	case Reference:
		y, ok := b.(Reference)
		return ok && x == y
	case []Value:
		y, ok := b.([]Value)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Same(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]Value:
		y, ok := b.(map[string]Value)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, e := range x {
			f, ok := y[k]
			if !ok || !Same(e, f) {
				return false
			}
		}
		return true
	}
	return false
}

// Clone returns a deep copy of a value.
func Clone(v Value) Value {
	switch x := v.(type) {
	case Bytes:
		return append(Bytes{}, x...)
	case *Points:
		return &Points{Stride: x.Stride, Flat: append([]float64(nil), x.Flat...)}
	case Decimal:
		if x.Coefficient != nil {
			x.Coefficient = new(big.Int).Set(x.Coefficient)
		}
		return x
	case []Value:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = Clone(e)
		}
		return out
	case map[string]Value:
		out := make(map[string]Value, len(x))
		for k, e := range x {
			out[k] = Clone(e)
		}
		return out
	}
	return v
}
