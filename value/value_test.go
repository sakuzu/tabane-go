// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package value

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

type valueVectors struct {
	values []struct {
		name  string
		value any
		f64   string
		hex   string
	}
	invalid  []struct{ name, hex string }
	readable []struct {
		name, hex string
		json      any
	}
	invalidJSON []struct {
		name string
		json any
	}
	invalidText []struct{ name, text string }
}

func readValueVectors(t *testing.T) valueVectors {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "tabane", "vectors", "values.json"))
	if err != nil {
		t.Fatal(err)
	}
	j, err := ParseJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	root := j.(map[string]any)
	var out valueVectors
	for _, e := range root["values"].([]any) {
		o := e.(map[string]any)
		c := struct {
			name  string
			value any
			f64   string
			hex   string
		}{name: o["name"].(string), hex: o["hex"].(string)}
		if f, ok := o["f64"].(string); ok {
			c.f64 = f
		} else {
			c.value = o["value"]
		}
		out.values = append(out.values, c)
	}
	for _, e := range root["invalid"].([]any) {
		o := e.(map[string]any)
		out.invalid = append(out.invalid, struct{ name, hex string }{o["name"].(string), o["hex"].(string)})
	}
	for _, e := range root["readable"].([]any) {
		o := e.(map[string]any)
		out.readable = append(out.readable, struct {
			name, hex string
			json      any
		}{o["name"].(string), o["hex"].(string), o["json"]})
	}
	for _, e := range root["invalidJSON"].([]any) {
		o := e.(map[string]any)
		out.invalidJSON = append(out.invalidJSON, struct {
			name string
			json any
		}{o["name"].(string), o["json"]})
	}
	for _, e := range root["invalidText"].([]any) {
		o := e.(map[string]any)
		out.invalidText = append(out.invalidText, struct{ name, text string }{o["name"].(string), o["text"].(string)})
	}
	return out
}

func TestValueVectors(t *testing.T) {
	v := readValueVectors(t)
	if len(v.values) == 0 || len(v.invalid) == 0 {
		t.Fatal("no vectors")
	}
	for _, c := range v.values {
		var val Value
		if c.f64 != "" {
			b, _ := hex.DecodeString(c.f64)
			val = math.Float64frombits(binary.BigEndian.Uint64(b))
		} else {
			var err error
			if val, err = FromJSON(c.value); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		b, err := Encode(val)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if hex.EncodeToString(b) != c.hex {
			t.Errorf("%s: %s, want %s", c.name, hex.EncodeToString(b), c.hex)
		}
		raw, _ := hex.DecodeString(c.hex)
		back, err := Decode(raw)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !Same(back, val) {
			t.Errorf("%s: read back %#v", c.name, back)
		}
		// One JSON form per value: the one of the vector
		if c.f64 == "" {
			got, _ := json.Marshal(ToJSON(back))
			want, _ := json.Marshal(c.value)
			if string(got) != string(want) {
				t.Errorf("%s: the JSON %s, want %s", c.name, got, want)
			}
		}
	}
	for _, c := range v.readable {
		val, err := FromJSON(c.json)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if b, err := Encode(val); err != nil || hex.EncodeToString(b) != c.hex {
			t.Errorf("%s: %s %v, want %s", c.name, hex.EncodeToString(b), err, c.hex)
		}
	}
	for _, c := range v.invalidJSON {
		if val, err := FromJSON(c.json); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%s: read as %#v", c.name, val)
		}
	}
	for _, c := range v.invalidText {
		if val, err := ParseJSON([]byte(c.text)); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%s: read as %#v (%v)", c.name, val, err)
		}
	}
	for _, c := range v.invalid {
		raw, _ := hex.DecodeString(c.hex)
		if _, err := Decode(raw); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%s: decoded (%v)", c.name, err)
		}
	}
}

func TestValueEdges(t *testing.T) {
	for _, hx := range []string{
		"0504efbbbf61", // a string that starts with a byte order mark is kept as it is
		"03bfffffffffffff1f",
		"0880808080808080807f", // the days of a date above 2^53 - 1
	} {
		raw, _ := hex.DecodeString(hx)
		v, err := Decode(raw)
		if hx == "0880808080808080807f" {
			if err == nil {
				t.Errorf("%s: an integer above 2^53 read as %v", hx, v)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", hx, err)
		}
		b, _ := Encode(v)
		if hex.EncodeToString(b) != hx {
			t.Errorf("%s: written again as %s", hx, hex.EncodeToString(b))
		}
	}
	if Same(0.0, math.Copysign(0, -1)) {
		t.Error("0 and -0 are the same")
	}
	// Every NaN is the one NaN of Tabane
	if b, err := Encode(math.NaN()); err != nil || hex.EncodeToString(b) != "047ff8000000000000" {
		t.Errorf("NaN: %x %v", b, err)
	}
	if !Same(math.NaN(), NaN) || Same(NaN, math.Inf(1)) {
		t.Error("the sameness of NaN")
	}
	deep := Value(nil)
	for i := 0; i < MaxDepth; i++ {
		deep = []Value{deep}
	}
	if _, err := Encode(deep); err != nil {
		t.Errorf("depth %d: %v", MaxDepth, err)
	}
	if _, err := Encode([]Value{deep}); err == nil {
		t.Errorf("depth %d encoded", MaxDepth+1)
	}
}

func TestDates(t *testing.T) {
	for _, s := range []string{"1970-01-01", "2026-10-16", "-000044-03-15", "+010000-01-01", "0000-02-29"} {
		d, err := ParseDate(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if d.String() != s {
			t.Errorf("%s: %s", s, d.String())
		}
	}
	for _, s := range []string{"2026-02-30", "-000000-01-01", "2026-13-01", "26-01-01"} {
		if _, err := ParseDate(s); err == nil {
			t.Errorf("%s parsed", s)
		}
	}
	for _, s := range []string{"2026-10-16T09:30:00+09:00", "1969-12-31T23:59:59.999999Z", "2026-10-16T00:30:00.123456-03:30", "2026-10-16T09:30:00", "2026-10-16T09:30:00.000000001Z"} {
		d, err := ParseDateTime(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		if d.String() != s {
			t.Errorf("%s: %s", s, d.String())
		}
	}
	if d, _ := ParseDateTime("2026-10-16T00:30:00.5Z"); d.Nanoseconds != 500_000_000 {
		t.Errorf("a fraction of 1 digit: %d", d.Nanoseconds)
	}
	for _, s := range []string{"2026-10-16T24:00:00Z", "2026-10-16T00:00:00+24:00", "2026-10-16T00:00:00+01:60"} {
		if _, err := ParseDateTime(s); err == nil {
			t.Errorf("%s parsed", s)
		}
	}
}

func TestKinds(t *testing.T) {
	for f, want := range map[float64]string{
		1 << 60: "1152921504606847000", 1e21: "1e+21", 0.5: "0.5", 1.5e-7: "1.5e-7",
		123456789012345680000: "123456789012345680000", 1e-6: "0.000001", -2e300: "-2e+300",
	} {
		if got := numberText(f); got != want {
			t.Errorf("%v: %s, want %s", f, got, want)
		}
	}
	for text, want := range map[string]string{
		"P14M": "P1Y2M", "PT3600S": "PT1H", "-P1DT0.5S": "-P1DT0.5S", "P1Y2M3DT4H5M6.000000007S": "P1Y2M3DT4H5M6.000000007S",
	} {
		d, err := ParseDuration(text)
		if err != nil || d.String() != want {
			t.Errorf("%s: %s %v, want %s", text, d.String(), err, want)
		}
	}
	for _, text := range []string{"P", "PT", "-P", "P1M-2D", "P1.5D", "PT99999999999999999999S"} {
		if _, err := ParseDuration(text); err == nil {
			t.Errorf("%s parsed", text)
		}
	}
	if (Duration{Months: 1, Days: -2, Seconds: 3, Nanoseconds: 500_000_000}).String() != "P1M-2DT3.5S" {
		t.Error("the text of a duration of both signs")
	}
	if Same(BigInteger{Magnitude: 1 << 60}, float64(1<<60)) {
		t.Error("a big integer is the float64 of the same integer")
	}
	d1, _ := ParseDecimal("1.10")
	d2, _ := ParseDecimal("1.1")
	if Same(d1, d2) || d1.String() != "1.10" {
		t.Error("the scale of a decimal")
	}
	if _, err := ParseDecimal("-0.0"); err == nil {
		t.Error("the decimal -0 parsed")
	}
	if Same(Reference{ID: "a"}, "a") || !Same(Reference{ID: "a"}, Reference{ID: "a"}) {
		t.Error("a reference and its id")
	}
	if _, err := Encode(Reference{}); err == nil {
		t.Error("a reference to the empty id encoded")
	}
	j, err := ParseJSON([]byte(`[9007199254740993, -9223372036854775808, 18446744073709551616, 9007199254740991, 1e30]`))
	if err != nil {
		t.Fatal(err)
	}
	a := j.([]any)
	if b, ok := a[0].(BigInteger); !ok || b.String() != "9007199254740993" {
		t.Errorf("a big integer of JSON: %#v", a[0])
	}
	if b, ok := a[1].(BigInteger); !ok || b.String() != "-9223372036854775808" {
		t.Errorf("the smallest big integer of JSON: %#v", a[1])
	}
	if d, ok := a[2].(Decimal); !ok || d.String() != "18446744073709551616" {
		t.Errorf("an integer beyond 64 bits of JSON: %#v", a[2])
	}
	if _, ok := a[3].(float64); !ok {
		t.Errorf("a safe integer of JSON: %#v", a[3])
	}
	if _, ok := a[4].(float64); !ok {
		t.Errorf("a number with an exponent of JSON: %#v", a[4])
	}
}

// TestParseJSONSurrogates: a string or a key with a lone surrogate is not a value (SPEC.md of
// Tabane, section 2.1), and its JSON is refused, as tabane-ts refuses it; a pair, and an escaped
// backslash before u, are read
func TestParseJSONSurrogates(t *testing.T) {
	for _, text := range []string{
		`"a\ud800"`,
		`"\udc00"`,
		`{"\ud800": 1}`,
		`["\ud800\u0041"]`,
		`"\ud800\\udc00"`,
		`"\udc00\ud800"`,
		`[1e30, "\ud83d", 18446744073709551616]`,
	} {
		if v, err := ParseJSON([]byte(text)); err == nil {
			t.Errorf("%s: read as %#v", text, v)
		}
	}
	for text, want := range map[string]Value{
		`"\ud83d\ude00"`:           "\U0001F600",
		`"\\ud800"`:                `\ud800`,
		`{"\u00e9": "\u00e9"}`:     map[string]Value{"\u00e9": "\u00e9"},
		`["a\\", "\ud83d\ude00b"]`: []Value{`a\`, "\U0001F600b"},
	} {
		j, err := ParseJSON([]byte(text))
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		v, err := FromJSON(j)
		if err != nil || !Same(v, want) {
			t.Errorf("%s: %#v %v, want %#v", text, v, err, want)
		}
	}
}

func manyPoints(n, stride int) (*Points, []Value) {
	p := &Points{Stride: stride}
	nested := make([]Value, n)
	for i := range nested {
		point := make([]Value, stride)
		for k := range point {
			x := float64(i)*1.5 + float64(k)
			p.Flat = append(p.Flat, x)
			point[k] = x
		}
		nested[i] = point
	}
	return p, nested
}

// TestPoints holds that Points is the same value as its arrays in every function of the package.
func TestPoints(t *testing.T) {
	p, nested := manyPoints(300, 3)
	if !IsValue(p) || !Same(p, nested) || !Same(nested, p) || !Same(p, &Points{Stride: 3, Flat: p.Flat}) {
		t.Fatal("points are not the value of their arrays")
	}
	in := map[string]Value{"a": p}
	if !Same(in, map[string]Value{"a": nested}) || !Same(Clone(in), in) {
		t.Fatal("points in an object are not the value of their arrays")
	}
	if c := Clone(p).(*Points); &c.Flat[0] == &p.Flat[0] {
		t.Fatal("a clone shares the points")
	}
	flat, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := MustEncode(map[string]Value{"a": nested}); !bytes.Equal(flat, want) {
		t.Fatal("points encode otherwise than their arrays")
	}
	a, _ := json.Marshal(ToJSON(p))
	b, _ := json.Marshal(ToJSON(nested))
	if !bytes.Equal(a, b) {
		t.Fatal("points are other JSON than their arrays")
	}
	other := &Points{Stride: 3, Flat: append([]float64(nil), p.Flat...)}
	other.Flat[7] = math.Copysign(0, -1)
	if Same(p, other) || Same(p, nested[:299]) || Same(p, 1.0) || Same(p, nil) || Same(nil, p) {
		t.Fatal("other values are the same as points")
	}
	empty := &Points{Stride: 2}
	if !IsValue(empty) || !Same(empty, []Value{}) || !bytes.Equal(MustEncode(empty), MustEncode([]Value{})) {
		t.Fatal("no points are not the empty array")
	}
	for _, bad := range []*Points{{Stride: 0, Flat: []float64{1}}, {Stride: 2, Flat: []float64{1}}, nil} {
		if IsValue(bad) {
			t.Fatalf("%v is a value", bad)
		}
		if _, err := Encode(bad); err == nil {
			t.Fatalf("%v encoded", bad)
		}
	}
	deep := Value(p)
	for i := 0; i < MaxDepth-2; i++ {
		deep = []Value{deep}
	}
	if !IsValue(deep) {
		t.Fatal("points as deep as an array may be are not a value")
	}
	if IsValue([]Value{deep}) {
		t.Fatal("points deeper than an array may be are a value")
	}
}

// TestDecodeAt holds that a list of points is flat only at a place, and that every read gives the
// value Decode gives.
func TestDecodeAt(t *testing.T) {
	_, long := manyPoints(300, 2)
	short := long[:255]
	mixed := append(append([]Value(nil), long...), []Value{1.0})
	nonFinite := append(append([]Value(nil), long...), []Value{math.Inf(1), 1.0})
	nulls := append(append([]Value(nil), long...), []Value{1.0, nil})
	v := map[string]Value{
		"here":  []Value{long, short, mixed, nonFinite, nulls},
		"other": map[string]Value{"here": long},
		"plain": long,
	}
	b := MustEncode(v)
	var place PointPlace
	place = func(key string, before map[string]Value) PointPlace {
		if key == "here" {
			return func(string, map[string]Value) PointPlace { return nil }
		}
		return nil
	}
	got, err := DecodeAt(b, place)
	if err != nil {
		t.Fatal(err)
	}
	if !Same(got, v) || !bytes.Equal(MustEncode(got), b) {
		t.Fatal("DecodeAt gives another value")
	}
	o := got.(map[string]Value)
	list := o["here"].([]Value)
	if _, ok := list[0].(*Points); !ok {
		t.Fatal("a long list at a place is not flat")
	}
	for i := 1; i < len(list); i++ {
		if _, ok := list[i].(*Points); ok {
			t.Fatalf("the list %d is flat", i)
		}
	}
	if _, ok := o["plain"].([]Value); !ok {
		t.Fatal("a list out of a place is flat")
	}
	if _, ok := o["other"].(map[string]Value)["here"].([]Value); !ok {
		t.Fatal("a list under another member is flat")
	}
	plain, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plain.(map[string]Value)["here"].([]Value)[0].([]Value); !ok {
		t.Fatal("Decode gives points")
	}
	// A place may read the members before it
	seen := false
	if _, err := DecodeAt(MustEncode(map[string]Value{"a": 1.0, "b": 2.0}), func(key string, before map[string]Value) PointPlace {
		seen = seen || key == "b" && before["a"] == 1.0
		return nil
	}); err != nil || !seen {
		t.Fatal("a place does not read the members before it")
	}
}

// TestAppendHeads holds that a value written in pieces has the bytes of the value.
func TestAppendHeads(t *testing.T) {
	var dst []byte
	dst = AppendObjectHead(dst, 2)
	dst = AppendKey(dst, "a")
	dst = AppendArrayHead(dst, 2)
	dst = AppendNumber(dst, 1)
	dst = AppendNumber(dst, 1.5)
	dst = AppendKey(dst, "b")
	dst = append(AppendStringHead(dst, 3), "xyz"...)
	want := MustEncode(map[string]Value{"a": []Value{1.0, 1.5}, "b": "xyz"})
	if !bytes.Equal(dst, want) {
		t.Fatal("pieces give other bytes")
	}
	for _, x := range []float64{0, math.Copysign(0, -1), 1 << 53, math.NaN(), math.Inf(-1), -3} {
		if !bytes.Equal(AppendNumber(nil, x), MustEncode(x)) {
			t.Fatalf("%v", x)
		}
	}
}

// JSON of bytes that are not UTF-8, and numbers JSON has not, are refused.
func TestJSONRefused(t *testing.T) {
	for _, text := range []string{"\"\xff\"", "{\"\xff\":1}", "[1,]", "1 x", "{} {}"} {
		if v, err := ParseJSON([]byte(text)); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%q: read as %#v (%v)", text, v, err)
		}
	}
	if v, err := ParseJSON([]byte(" 1e308\n")); err != nil || v != 1e308 {
		t.Errorf("1e308: %v %v", v, err)
	}
	deep := any("a")
	for range MaxDepth + 1 {
		deep = []any{deep}
	}
	for _, v := range []any{deep, 1, float32(1), struct{}{}, "a\xff", map[string]any{"\xff": nil}, math.Inf(1), math.Inf(-1), math.NaN(), []any{math.Inf(1)}, map[string]any{"a": NaN}} {
		if got, err := FromJSON(v); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%v: read as %#v (%v)", v, got, err)
		}
	}
}
