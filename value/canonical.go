// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package value

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"unicode/utf8"
)

// The bytes of the kinds of values (SPEC.md of Tabane, section 2.2).
const (
	kindNull       = 0
	kindFalse      = 1
	kindTrue       = 2
	kindInteger    = 3
	kindNumber     = 4
	kindString     = 5
	kindArray      = 6
	kindObject     = 7
	kindDate       = 8
	kindDateTime   = 9
	kindBytes      = 10
	kindBigInteger = 11
	kindDecimal    = 12
	kindTime       = 13
	kindDuration   = 14
	kindReference  = 15
)

// ErrInvalidValue is the error of something that is not a value, or of bytes that are not the
// canonical form of one.
var ErrInvalidValue = errors.New("not a value")

func valueError(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidValue, fmt.Sprintf(format, a...))
}

// Encode returns the canonical bytes of a value.
func Encode(v Value) ([]byte, error) {
	return AppendEncode(nil, v)
}

// MustEncode is Encode for a value known to be one; it panics otherwise.
func MustEncode(v Value) []byte {
	b, err := Encode(v)
	if err != nil {
		panic(err)
	}
	return b
}

// AppendEncode appends the canonical bytes of a value to dst.
func AppendEncode(dst []byte, v Value) ([]byte, error) {
	return appendValue(dst, v, 0)
}

// AppendArrayHead appends what comes before the n elements of an array, which the caller appends:
// what writes a value in pieces, without holding it, gives the bytes AppendEncode gives.
func AppendArrayHead(dst []byte, n int) []byte {
	return appendUvarint(append(dst, kindArray), uint64(n))
}

// AppendObjectHead appends what comes before the n members of an object, each a key and a value
// the caller appends in the order of the keys.
func AppendObjectHead(dst []byte, n int) []byte {
	return appendUvarint(append(dst, kindObject), uint64(n))
}

// AppendKey appends the key of a member of an object.
func AppendKey(dst []byte, key string) []byte { return appendString(dst, key) }

// AppendStringHead appends what comes before a string of n bytes, which the caller appends.
func AppendStringHead(dst []byte, n int) []byte {
	return appendUvarint(append(dst, kindString), uint64(n))
}

// AppendNumber appends a number.
func AppendNumber(dst []byte, x float64) []byte {
	if IsSafeInteger(x) && !(x == 0 && math.Signbit(x)) {
		return appendVarint(append(dst, kindInteger), int64(x))
	}
	dst = append(dst, kindNumber)
	if math.IsNaN(x) {
		// One NaN, whatever bits it came with
		return binary.BigEndian.AppendUint64(dst, nanBits)
	}
	return binary.BigEndian.AppendUint64(dst, math.Float64bits(x))
}

func appendUvarint(dst []byte, n uint64) []byte {
	for n > 0x7f {
		dst = append(dst, byte(0x80|n&0x7f))
		n >>= 7
	}
	return append(dst, byte(n))
}

func appendVarint(dst []byte, n int64) []byte {
	neg := n < 0
	var rest uint64
	if neg {
		rest = uint64(-n)
	} else {
		rest = uint64(n)
	}
	first := byte(rest & 0x3f)
	rest >>= 6
	if rest > 0 {
		first |= 0x80
	}
	if neg {
		first |= 0x40
	}
	dst = append(dst, first)
	for rest > 0 {
		b := byte(rest & 0x7f)
		rest >>= 7
		if rest > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
	}
	return dst
}

// appendVarintMagnitude appends a signed variable-length integer of a sign and a magnitude of up
// to 64 bits.
func appendVarintMagnitude(dst []byte, neg bool, rest uint64) []byte {
	first := byte(rest & 0x3f)
	rest >>= 6
	if rest > 0 {
		first |= 0x80
	}
	if neg {
		first |= 0x40
	}
	dst = append(dst, first)
	for rest > 0 {
		b := byte(rest & 0x7f)
		rest >>= 7
		if rest > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
	}
	return dst
}

// appendBigVarint appends a signed variable-length integer of any size.
func appendBigVarint(dst []byte, n *big.Int) []byte {
	rest := new(big.Int).Abs(n)
	first := byte(rest.Uint64() & 0x3f)
	rest.Rsh(rest, 6)
	if rest.Sign() > 0 {
		first |= 0x80
	}
	if n.Sign() < 0 {
		first |= 0x40
	}
	dst = append(dst, first)
	for rest.Sign() > 0 {
		b := byte(rest.Uint64() & 0x7f)
		rest.Rsh(rest, 7)
		if rest.Sign() > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
	}
	return dst
}

func appendString(dst []byte, s string) []byte {
	dst = appendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

func appendValue(dst []byte, v Value, depth int) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return append(dst, kindNull), nil
	case bool:
		if x {
			return append(dst, kindTrue), nil
		}
		return append(dst, kindFalse), nil
	case float64:
		return AppendNumber(dst, x), nil
	case *Points:
		if !x.fits(depth) {
			return nil, valueError("points that are not a value")
		}
		dst = AppendArrayHead(dst, x.Len())
		if x.Len() == 0 {
			return dst, nil
		}
		for i := 0; i < len(x.Flat); i += x.Stride {
			dst = AppendArrayHead(dst, x.Stride)
			for _, f := range x.Flat[i : i+x.Stride] {
				dst = AppendNumber(dst, f)
			}
		}
		return dst, nil
	case string:
		if !utf8.ValidString(x) {
			return nil, valueError("a string that is not UTF-8")
		}
		return appendString(append(dst, kindString), x), nil
	case Date:
		if err := x.check(); err != nil {
			return nil, err
		}
		return appendVarint(append(dst, kindDate), x.Days), nil
	case DateTime:
		if err := x.check(); err != nil {
			return nil, err
		}
		dst = appendVarint(append(dst, kindDateTime), x.Seconds)
		dst = appendUvarint(dst, uint64(x.Nanoseconds))
		dst = append(dst, byte(x.Zone))
		if x.Zone == ZoneOffset {
			dst = appendVarint(dst, int64(x.OffsetMinutes))
		}
		return dst, nil
	case Bytes:
		dst = appendUvarint(append(dst, kindBytes), uint64(len(x)))
		return append(dst, x...), nil
	case BigInteger:
		if err := x.check(); err != nil {
			return nil, err
		}
		return appendVarintMagnitude(append(dst, kindBigInteger), x.Negative, x.Magnitude), nil
	case Decimal:
		if err := x.check(); err != nil {
			return nil, err
		}
		dst = appendUvarint(append(dst, kindDecimal), uint64(x.Scale))
		return appendBigVarint(dst, x.Coefficient), nil
	case TimeOfDay:
		if err := x.check(); err != nil {
			return nil, err
		}
		return appendUvarint(append(dst, kindTime), uint64(x.Nanoseconds)), nil
	case Duration:
		if err := x.check(); err != nil {
			return nil, err
		}
		dst = appendVarint(append(dst, kindDuration), int64(x.Months))
		dst = appendVarint(dst, int64(x.Days))
		dst = appendVarint(dst, x.Seconds)
		return appendVarint(dst, x.Nanoseconds), nil
	case Reference:
		if err := x.check(); err != nil {
			return nil, err
		}
		// The id, then the number of the members after it (none in this version)
		return append(appendString(append(dst, kindReference), x.ID), 0), nil
	case []Value:
		if depth >= MaxDepth {
			return nil, valueError("a value nested deeper than %d", MaxDepth)
		}
		dst = appendUvarint(append(dst, kindArray), uint64(len(x)))
		var err error
		for _, e := range x {
			if dst, err = appendValue(dst, e, depth+1); err != nil {
				return nil, err
			}
		}
		return dst, nil
	case map[string]Value:
		if depth >= MaxDepth {
			return nil, valueError("a value nested deeper than %d", MaxDepth)
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			if !utf8.ValidString(k) {
				return nil, valueError("a key that is not UTF-8")
			}
			keys = append(keys, k)
		}
		// The order of the UTF-8 bytes
		sort.Strings(keys)
		dst = appendUvarint(append(dst, kindObject), uint64(len(keys)))
		var err error
		for _, k := range keys {
			dst = appendString(dst, k)
			if dst, err = appendValue(dst, x[k], depth+1); err != nil {
				return nil, err
			}
		}
		return dst, nil
	}
	return nil, valueError("a %T is not a value", v)
}

type reader struct {
	b  []byte
	at int
	// place says where a long list of points is held as Points (DecodeAt)
	place PointPlace
}

func (r *reader) byte1() (byte, error) {
	if r.at >= len(r.b) {
		return 0, valueError("the bytes end too early")
	}
	c := r.b[r.at]
	r.at++
	return c, nil
}

func (r *reader) uvarint() (uint64, error) {
	var out uint64
	var shift uint
	big := false
	for i := 0; ; i++ {
		c, err := r.byte1()
		if err != nil {
			return 0, err
		}
		if i > 0 && c == 0 {
			return 0, valueError("a variable-length integer not in its shortest form")
		}
		part := uint64(c & 0x7f)
		if shift >= 53 && part != 0 || shift < 64 && part<<shift>>shift != part {
			big = true
		} else if shift < 64 {
			out += part << shift
		}
		if c&0x80 == 0 {
			break
		}
		shift += 7
	}
	if big || out > MaxSafe {
		return 0, valueError("an integer above 2^53 - 1")
	}
	return out, nil
}

func (r *reader) varint() (int64, error) {
	first, err := r.byte1()
	if err != nil {
		return 0, err
	}
	neg := first&0x40 != 0
	out := uint64(first & 0x3f)
	shift := uint(6)
	big := false
	more := first&0x80 != 0
	for more {
		c, err := r.byte1()
		if err != nil {
			return 0, err
		}
		if c == 0 {
			return 0, valueError("a variable-length integer not in its shortest form")
		}
		part := uint64(c & 0x7f)
		if shift >= 53 && part != 0 || shift < 64 && part<<shift>>shift != part {
			big = true
		} else if shift < 64 {
			out += part << shift
		}
		shift += 7
		more = c&0x80 != 0
	}
	if neg && out == 0 && !big {
		return 0, valueError("the integer -0")
	}
	if big || out > MaxSafe {
		return 0, valueError("an integer outside the safe range")
	}
	if neg {
		return -int64(out), nil
	}
	return int64(out), nil
}

// bigVarint reads a signed variable-length integer of any size, of a magnitude at most max.
func (r *reader) bigVarint(max *big.Int) (*big.Int, error) {
	first, err := r.byte1()
	if err != nil {
		return nil, err
	}
	neg := first&0x40 != 0
	out := big.NewInt(int64(first & 0x3f))
	shift := uint(6)
	more := first&0x80 != 0
	part := new(big.Int)
	for more {
		c, err := r.byte1()
		if err != nil {
			return nil, err
		}
		if c == 0 {
			return nil, valueError("a variable-length integer not in its shortest form")
		}
		part.SetUint64(uint64(c & 0x7f))
		out.Or(out, part.Lsh(part, shift))
		shift += 7
		more = c&0x80 != 0
		if out.Cmp(max) > 0 {
			return nil, valueError("an integer out of its range")
		}
	}
	if neg && out.Sign() == 0 {
		return nil, valueError("the integer -0")
	}
	if out.Cmp(max) > 0 {
		return nil, valueError("an integer out of its range")
	}
	if neg {
		out.Neg(out)
	}
	return out, nil
}

// The largest magnitudes of a big integer of each sign, and of the coefficient of a decimal.
var (
	maxNegativeBigInteger = new(big.Int).Lsh(big.NewInt(1), 63)
	maxBigInteger         = new(big.Int).SetUint64(math.MaxUint64)
	maxCoefficient        = new(big.Int).Sub(decimalLimit, big.NewInt(1))
)

func (r *reader) float64() (float64, error) {
	if r.at+8 > len(r.b) {
		return 0, valueError("the bytes end too early")
	}
	bits := binary.BigEndian.Uint64(r.b[r.at:])
	f := math.Float64frombits(bits)
	r.at += 8
	if math.IsNaN(f) && bits != nanBits {
		return 0, valueError("a NaN of other bits")
	}
	if IsSafeInteger(f) && !(f == 0 && math.Signbit(f)) {
		return 0, valueError("an integer written as a float64")
	}
	return f, nil
}

func (r *reader) string() (string, error) {
	n, err := r.uvarint()
	if err != nil {
		return "", err
	}
	if uint64(len(r.b)-r.at) < n {
		return "", valueError("the bytes end too early")
	}
	b := r.b[r.at : r.at+int(n)]
	if !utf8.Valid(b) {
		return "", valueError("a string that is not UTF-8")
	}
	r.at += int(n)
	return string(b), nil
}

func (r *reader) value(depth int) (Value, error) {
	kind, err := r.byte1()
	if err != nil {
		return nil, err
	}
	switch kind {
	case kindNull:
		return nil, nil
	case kindFalse:
		return false, nil
	case kindTrue:
		return true, nil
	case kindInteger:
		n, err := r.varint()
		return float64(n), err
	case kindNumber:
		return r.float64()
	case kindString:
		return r.string()
	case kindArray:
		if depth >= MaxDepth {
			return nil, valueError("a value nested too deep")
		}
		n, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		// Every element takes at least one byte: a count above the bytes left ends too early
		if n > uint64(len(r.b)-r.at) {
			return nil, valueError("the bytes end too early")
		}
		if r.place != nil && n >= pointsLeast && depth+1 < MaxDepth {
			if p := r.points(n); p != nil {
				return p, nil
			}
		}
		out := make([]Value, 0, n)
		for i := uint64(0); i < n; i++ {
			e, err := r.value(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	case kindObject:
		if depth >= MaxDepth {
			return nil, valueError("a value nested too deep")
		}
		n, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		if n > uint64(len(r.b)-r.at) {
			return nil, valueError("the bytes end too early")
		}
		out := make(map[string]Value, n)
		last := ""
		for i := uint64(0); i < n; i++ {
			k, err := r.string()
			if err != nil {
				return nil, err
			}
			// The keys are in the order of their bytes, each once
			if i > 0 && k <= last {
				return nil, valueError("the keys of an object are not in order or are repeated")
			}
			last = k
			place := r.place
			if place != nil {
				r.place = place(k, out)
			}
			e, err := r.value(depth + 1)
			r.place = place
			if err != nil {
				return nil, err
			}
			out[k] = e
		}
		return out, nil
	case kindDate:
		n, err := r.varint()
		if err != nil {
			return nil, err
		}
		d := Date{Days: n}
		return d, d.check()
	case kindDateTime:
		s, err := r.varint()
		if err != nil {
			return nil, err
		}
		ns, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		if ns >= secondNanoseconds {
			return nil, valueError("nanoseconds of a second of 1,000,000,000 or more")
		}
		zone, err := r.byte1()
		if err != nil {
			return nil, err
		}
		dt := DateTime{Seconds: s, Nanoseconds: int32(ns), Zone: Zone(zone)}
		switch Zone(zone) {
		case ZoneUTC, ZoneLocal:
		case ZoneOffset:
			off, err := r.varint()
			if err != nil {
				return nil, err
			}
			if off > MaxOffset || off < -MaxOffset {
				return nil, valueError("an offset of a day or more")
			}
			dt.OffsetMinutes = int32(off)
		default:
			return nil, valueError("a date-time with a bad mark of its zone")
		}
		return dt, dt.check()
	case kindBytes:
		n, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		if uint64(len(r.b)-r.at) < n {
			return nil, valueError("the bytes end too early")
		}
		out := append(Bytes{}, r.b[r.at:r.at+int(n)]...)
		r.at += int(n)
		return out, nil
	case kindBigInteger:
		max := maxBigInteger
		if r.at < len(r.b) && r.b[r.at]&0x40 != 0 {
			max = maxNegativeBigInteger
		}
		n, err := r.bigVarint(max)
		if err != nil {
			return nil, err
		}
		return bigIntegerOf(n)
	case kindDecimal:
		scale, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		if scale > MaxDecimalScale {
			return nil, valueError("a scale above 76")
		}
		c, err := r.bigVarint(maxCoefficient)
		if err != nil {
			return nil, err
		}
		return Decimal{Coefficient: c, Scale: int(scale)}, nil
	case kindTime:
		n, err := r.uvarint()
		if err != nil {
			return nil, err
		}
		t := TimeOfDay{Nanoseconds: int64(n)}
		return t, t.check()
	case kindDuration:
		var n [4]int64
		for i := range n {
			if n[i], err = r.varint(); err != nil {
				return nil, err
			}
		}
		if n[0] < minDays || n[0] > maxDays || n[1] < minDays || n[1] > maxDays {
			return nil, valueError("months or days of a duration out of their range")
		}
		d := Duration{Months: int32(n[0]), Days: int32(n[1]), Seconds: n[2], Nanoseconds: n[3]}
		return d, d.check()
	case kindReference:
		id, err := r.string()
		if err != nil {
			return nil, err
		}
		members, err := r.byte1()
		if err != nil {
			return nil, err
		}
		if members != 0 {
			return nil, valueError("a reference with members this version does not read")
		}
		ref := Reference{ID: id}
		return ref, ref.check()
	}
	return nil, valueError("an unknown kind of value %d", kind)
}

// pointsLeast is the fewest points DecodeAt holds as Points, and pointsMost the most values of a
// point it does: a short list is not worth a value of another kind.
const (
	pointsLeast = 256
	pointsMost  = 8
)

// points reads n points of the same number of finite numbers; it reads nothing and returns nil
// when the next n values are not that.
func (r *reader) points(n uint64) *Points {
	start := r.at
	p := r.tryPoints(n)
	if p == nil {
		r.at = start
	}
	return p
}

func (r *reader) tryPoints(n uint64) *Points {
	var flat []float64
	stride := uint64(0)
	for i := uint64(0); i < n; i++ {
		kind, err := r.byte1()
		if err != nil || kind != kindArray {
			return nil
		}
		m, err := r.uvarint()
		if err != nil || m == 0 || m > pointsMost || i > 0 && m != stride {
			return nil
		}
		if i == 0 {
			stride = m
			flat = make([]float64, 0, n*m)
		}
		for k := uint64(0); k < m; k++ {
			kind, err := r.byte1()
			if err != nil {
				return nil
			}
			switch kind {
			case kindInteger:
				x, err := r.varint()
				if err != nil {
					return nil
				}
				flat = append(flat, float64(x))
			case kindNumber:
				x, err := r.float64()
				if err != nil || !isFinite(x) {
					return nil
				}
				flat = append(flat, x)
			default:
				return nil
			}
		}
	}
	return &Points{Stride: int(stride), Flat: flat}
}

// PointPlace says where DecodeAt holds a long list of points as Points. Called with the key of a
// member of an object and the members read before it, it returns the place of the value of the
// member: nil for a value read as Decode reads it. A place holds in the elements of an array too.
type PointPlace func(key string, before map[string]Value) PointPlace

// Decode reads the canonical bytes of one value. Any other form, and a byte left over, is
// refused; it never rewrites what it reads.
func Decode(b []byte) (Value, error) { return DecodeAt(b, nil) }

// DecodeAt is Decode that holds each list of 256 or more points of finite numbers at a place as
// Points, and nothing else differently: only a caller that names a place gets Points. The members of
// an object are read in the order of their keys, so a place can depend on those that come first.
func DecodeAt(b []byte, place PointPlace) (Value, error) {
	r := &reader{b: b, place: place}
	v, err := r.value(0)
	if err != nil {
		return nil, err
	}
	if r.at != len(b) {
		return nil, valueError("bytes are left over after the value")
	}
	return v, nil
}
