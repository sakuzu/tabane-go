// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package value

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// The JSON form of values (SPEC.md of Tabane, section 2.3): a number JSON cannot write (NaN, the
// infinities, -0, and an integer outside the safe range, which a reader keeps as a big integer) is
// {"$number": text}, a value of a kind JSON has not {"$bigint": text}, {"$decimal": text},
// {"$bytes": base64}, {"$date": text}, {"$time": text}, {"$datetime": text},
// {"$duration": text} or {"$reference": id}, and an object whose one key is one of these names or
// $object is wrapped as {"$object": value}. Every other value is itself.

var jsonTags = map[string]bool{
	"$number": true, "$bigint": true, "$decimal": true, "$bytes": true, "$date": true,
	"$time": true, "$datetime": true, "$duration": true, "$reference": true, "$object": true,
}

// notFinite holds the numbers JSON cannot write, by their text.
var notFinite = map[string]float64{
	"NaN": NaN, "Infinity": math.Inf(1), "-Infinity": math.Inf(-1), "-0": math.Copysign(0, -1),
}

var (
	bigIntegerRe = regexp.MustCompile(`^-?[1-9][0-9]*$`)
	integerRe    = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
)

// ParseJSON reads JSON as plain Go values: nil, bool, float64 (read as JavaScript reads a number),
// string, []any and map[string]any. An integer written without a fraction or an exponent outside
// -(2^53 - 1) to 2^53 - 1 is kept as it is written: a BigInteger, or a Decimal of the scale 0
// beyond 64 bits. A string or a key with a lone surrogate (an escape \uD800 to \uDFFF that is not
// one of a pair) and bytes that are not UTF-8 are refused, as they are not of a value (SPEC.md of
// Tabane, section 2.1): encoding/json would read them as U+FFFD. So are a number past float64
// (1e999) and anything after the value. It does not read the JSON form of values; see FromJSON.
func ParseJSON(data []byte) (any, error) {
	if !utf8.Valid(data) {
		return nil, valueError("a JSON that is not UTF-8")
	}
	if err := checkSurrogates(data); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, valueError("not JSON: %v", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, valueError("not JSON: more after the value")
	}
	return plainNumbers(v)
}

// checkSurrogates refuses an escape of a lone surrogate in the text of JSON: a high surrogate not
// followed by an escape of a low one, or a low one not after a high one. A backslash is only in a
// string of JSON, so each escape is read in order from the start.
func checkSurrogates(data []byte) error {
	for i := bytes.IndexByte(data, '\\'); i >= 0; {
		next := i + 2
		if i+1 < len(data) && data[i+1] == 'u' {
			u, ok := escapeUnit(data, i)
			if !ok {
				// Not an escape of JSON: the decoder refuses it
				return nil
			}
			next = i + 6
			switch {
			case u >= 0xd800 && u <= 0xdbff:
				if lo, ok := escapeUnit(data, next); !ok || lo < 0xdc00 || lo > 0xdfff {
					return valueError("a string with a lone surrogate")
				}
				next += 6
			case u >= 0xdc00 && u <= 0xdfff:
				return valueError("a string with a lone surrogate")
			}
		}
		if next >= len(data) {
			return nil
		}
		j := bytes.IndexByte(data[next:], '\\')
		if j < 0 {
			return nil
		}
		i = next + j
	}
	return nil
}

// escapeUnit reads the UTF-16 unit of an escape \uXXXX at i (ok is false when there is none).
func escapeUnit(data []byte, i int) (uint16, bool) {
	if i+6 > len(data) || data[i] != '\\' || data[i+1] != 'u' {
		return 0, false
	}
	n, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
	return uint16(n), err == nil
}

// numberOf reads a number of JSON.
func numberOf(s string) (any, error) {
	if integerRe.MatchString(s) {
		n, _ := new(big.Int).SetString(s, 10)
		if new(big.Int).Abs(n).Cmp(big.NewInt(MaxSafe)) > 0 {
			if b, err := bigIntegerOf(n); err == nil {
				return b, nil
			}
			d := Decimal{Coefficient: n, Scale: 0}
			if err := d.check(); err != nil {
				return nil, err
			}
			return d, nil
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, valueError("not a number of float64: %s", s)
	}
	return f, nil
}

func plainNumbers(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		return numberOf(string(x))
	case []any:
		for i, e := range x {
			n, err := plainNumbers(e)
			if err != nil {
				return nil, err
			}
			x[i] = n
		}
	case map[string]any:
		for k, e := range x {
			n, err := plainNumbers(e)
			if err != nil {
				return nil, err
			}
			x[k] = n
		}
	}
	return v, nil
}

// durationOfMembers reads the members of the JSON form of a duration with both signs.
func durationOfMembers(o map[string]any) (Duration, error) {
	if len(o) != 4 {
		return Duration{}, valueError("not the members of a duration")
	}
	var n [4]int64
	for i, k := range []string{"months", "days", "seconds", "nanoseconds"} {
		f, ok := o[k].(float64)
		if !ok || f != math.Trunc(f) || math.Abs(f) > MaxSafe {
			return Duration{}, valueError("not the %s of a duration", k)
		}
		n[i] = int64(f)
	}
	if n[0] < minDays || n[0] > maxDays || n[1] < minDays || n[1] > maxDays {
		return Duration{}, valueError("months or days of a duration out of their range")
	}
	d := Duration{Months: int32(n[0]), Days: int32(n[1]), Seconds: n[2], Nanoseconds: n[3]}
	return d, d.check()
}

// tagValue returns the value of one tag of the JSON form; ok is false when the object is not one.
func tagValue(tag string, x any) (v Value, ok bool, err error) {
	s, isStr := x.(string)
	if !isStr {
		o, isObj := x.(map[string]any)
		if !isObj {
			return nil, false, nil
		}
		switch tag {
		case "$duration":
			d, err := durationOfMembers(o)
			return d, true, err
		case "$reference":
			return nil, true, valueError("a reference with members this version does not read")
		}
		return nil, false, nil
	}
	switch tag {
	case "$number":
		if n, found := notFinite[s]; found {
			return n, true, nil
		}
		// One text per number: a float64 integer outside the safe range as ECMAScript writes it
		f, perr := strconv.ParseFloat(s, 64)
		if perr != nil || math.IsInf(f, 0) || math.IsNaN(f) || f != math.Trunc(f) ||
			math.Abs(f) <= MaxSafe || numberText(f) != s {
			return nil, true, valueError("not the text of a number JSON cannot write: %s", s)
		}
		return f, true, nil
	case "$bigint":
		if !bigIntegerRe.MatchString(s) {
			return nil, true, valueError("not a big integer: %s", s)
		}
		n, _ := new(big.Int).SetString(s, 10)
		b, err := bigIntegerOf(n)
		return b, true, err
	case "$decimal":
		d, err := ParseDecimal(s)
		return d, true, err
	case "$bytes":
		b, err := parseBase64(s)
		return b, true, err
	case "$date":
		d, err := ParseDate(s)
		return d, true, err
	case "$time":
		t, err := ParseTimeOfDay(s)
		return t, true, err
	case "$datetime":
		d, err := ParseDateTime(s)
		return d, true, err
	case "$duration":
		d, err := ParseDuration(s)
		return d, true, err
	case "$reference":
		r := Reference{ID: s}
		return r, true, r.check()
	}
	return nil, false, nil
}

// FromJSON returns the value of its JSON form, read by ParseJSON. Applied to any JSON, it
// changes only the forms of the values of kinds JSON has not, the numbers JSON cannot write and
// wrapped objects. A float64 that is not finite, which JSON has not, is refused,
// and so is what is not a value (IsValue).
func FromJSON(j any) (Value, error) {
	v, err := fromJSON(j)
	if err != nil {
		return nil, err
	}
	if !IsValue(v) {
		return nil, valueError("not a value: %T", j)
	}
	return v, nil
}

func fromJSON(j any) (Value, error) {
	switch x := j.(type) {
	case float64:
		if !isFinite(x) {
			return nil, valueError("%v is not JSON", x)
		}
	case []any:
		out := make([]Value, len(x))
		for i, e := range x {
			v, err := fromJSON(e)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case map[string]any:
		if len(x) == 1 {
			for k, e := range x {
				if k == "$object" {
					if inner, ok := e.(map[string]any); ok {
						out := make(map[string]Value, len(inner))
						for ik, ie := range inner {
							v, err := fromJSON(ie)
							if err != nil {
								return nil, err
							}
							out[ik] = v
						}
						return out, nil
					}
				}
				v, ok, err := tagValue(k, e)
				if err != nil {
					return nil, err
				}
				if ok {
					return v, nil
				}
			}
		}
		out := make(map[string]Value, len(x))
		for k, e := range x {
			v, err := fromJSON(e)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	}
	return j, nil
}

// ToJSON returns the JSON form of a value, to be written by encoding/json.
func ToJSON(v Value) any {
	switch x := v.(type) {
	case Date:
		return map[string]any{"$date": x.String()}
	case TimeOfDay:
		return map[string]any{"$time": x.String()}
	case DateTime:
		return map[string]any{"$datetime": x.String()}
	case Duration:
		if x.mixedSigns() {
			return map[string]any{"$duration": map[string]any{
				"months": float64(x.Months), "days": float64(x.Days),
				"seconds": float64(x.Seconds), "nanoseconds": float64(x.Nanoseconds),
			}}
		}
		return map[string]any{"$duration": x.String()}
	case BigInteger:
		return map[string]any{"$bigint": x.String()}
	case Decimal:
		return map[string]any{"$decimal": x.String()}
	case Bytes:
		return map[string]any{"$bytes": x.String()}
	case Reference:
		return map[string]any{"$reference": x.ID}
	case float64:
		switch {
		case math.IsNaN(x):
			return map[string]any{"$number": "NaN"}
		case math.IsInf(x, 1):
			return map[string]any{"$number": "Infinity"}
		case math.IsInf(x, -1):
			return map[string]any{"$number": "-Infinity"}
		case x == 0 && math.Signbit(x):
			return map[string]any{"$number": "-0"}
		case x == math.Trunc(x) && math.Abs(x) > MaxSafe:
			// Its digits would read as a big integer
			return map[string]any{"$number": numberText(x)}
		}
		return x
	case *Points:
		return ToJSON(x.Nested())
	case []Value:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = ToJSON(e)
		}
		return out
	case map[string]Value:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = ToJSON(e)
		}
		if len(x) == 1 {
			for k := range x {
				if jsonTags[k] {
					return map[string]any{"$object": out}
				}
			}
		}
		return out
	}
	return v
}
