// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package value

import (
	"encoding/base64"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BigInteger is an integer outside -(2^53 - 1) to 2^53 - 1, from -2^63 to 2^64 - 1: an integer a
// number cannot hold exactly. An integer inside that range is a number, never a big integer. It is
// its sign and its magnitude.
type BigInteger struct {
	Negative  bool
	Magnitude uint64
}

func (b BigInteger) check() error {
	if b.Magnitude <= MaxSafe {
		return valueError("%s is a number, not a big integer", b.String())
	}
	if b.Negative && b.Magnitude > 1<<63 {
		return valueError("%s is outside -2^63 to 2^64 - 1", b.String())
	}
	return nil
}

// String returns the digits of the big integer in base 10.
func (b BigInteger) String() string {
	s := strconv.FormatUint(b.Magnitude, 10)
	if b.Negative {
		return "-" + s
	}
	return s
}

// bigIntegerOf returns the big integer of an integer (an error when it is a number or out of the
// range of a big integer).
func bigIntegerOf(n *big.Int) (BigInteger, error) {
	m := new(big.Int).Abs(n)
	if !m.IsUint64() {
		return BigInteger{}, valueError("%s is outside -2^63 to 2^64 - 1", n.String())
	}
	b := BigInteger{Negative: n.Sign() < 0, Magnitude: m.Uint64()}
	return b, b.check()
}

// Decimal is a number of base 10 with a scale: the coefficient (an integer of at most 76 digits)
// and the scale (the digits after the point, 0 to 76). 1.10 (110, 2) and 1.1 (11, 1) are two
// values.
type Decimal struct {
	Coefficient *big.Int
	Scale       int
}

// MaxDecimalScale is the largest scale of a decimal.
const MaxDecimalScale = 76

// decimalLimit is the first magnitude a coefficient cannot have (10^76).
var decimalLimit = new(big.Int).Exp(big.NewInt(10), big.NewInt(MaxDecimalScale), nil)

func (d Decimal) check() error {
	if d.Coefficient == nil {
		return valueError("a decimal without a coefficient")
	}
	if new(big.Int).Abs(d.Coefficient).Cmp(decimalLimit) >= 0 {
		return valueError("a coefficient of more than 76 digits")
	}
	if d.Scale < 0 || d.Scale > MaxDecimalScale {
		return valueError("not a scale: %d", d.Scale)
	}
	return nil
}

var decimalRe = regexp.MustCompile(`^(-)?(0|[1-9][0-9]*)(?:\.([0-9]+))?$`)

// ParseDecimal reads a decimal from its text: digits with - when negative and . before the digits
// of the scale (123.45, -0.50, 100), without an exponent.
func ParseDecimal(text string) (Decimal, error) {
	m := decimalRe.FindStringSubmatch(text)
	if m == nil {
		return Decimal{}, valueError("not a decimal: %s", text)
	}
	c, _ := new(big.Int).SetString(m[2]+m[3], 10)
	if m[1] != "" {
		if c.Sign() == 0 {
			return Decimal{}, valueError("the decimal -0: %s", text)
		}
		c.Neg(c)
	}
	d := Decimal{Coefficient: c, Scale: len(m[3])}
	return d, d.check()
}

// String returns the text of the decimal, with the zeros of its scale (1.10).
func (d Decimal) String() string {
	negative := d.Coefficient.Sign() < 0
	digits := new(big.Int).Abs(d.Coefficient).String()
	if d.Scale > 0 {
		if len(digits) < d.Scale+1 {
			digits = strings.Repeat("0", d.Scale+1-len(digits)) + digits
		}
		at := len(digits) - d.Scale
		digits = digits[:at] + "." + digits[at:]
	}
	if negative {
		return "-" + digits
	}
	return digits
}

// Bytes is any run of bytes, as a value.
type Bytes []byte

// String returns the base64 of the bytes (RFC 4648, with the padding).
func (b Bytes) String() string {
	return base64.StdEncoding.EncodeToString(b)
}

// parseBase64 reads a base64 (RFC 4648, with the padding); any other form is refused.
func parseBase64(text string) (Bytes, error) {
	b, err := base64.StdEncoding.DecodeString(text)
	// One text per bytes: the bits after the last byte are 0, and no other character
	if err != nil || base64.StdEncoding.EncodeToString(b) != text {
		return nil, valueError("not a base64: %s", text)
	}
	return Bytes(b), nil
}

// Reference is a value that names a record by its id. It stays a value when the
// record is deleted or not there; a reference is not the string of its id.
type Reference struct {
	ID string
}

func (r Reference) check() error {
	if r.ID == "" || !utf8.ValidString(r.ID) {
		return valueError("not the id of a reference: %q", r.ID)
	}
	return nil
}

// String returns the id.
func (r Reference) String() string {
	return r.ID
}

// numberText returns the text of a finite float64 as ECMAScript writes a number
// (Number.prototype.toString): the shortest digits that read back to it, in positional notation
// for an exponent of the digits from -7 to 20, otherwise with e+ or e-.
func numberText(f float64) string {
	if f == 0 {
		return "0"
	}
	if f < 0 {
		return "-" + numberText(-f)
	}
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, exp, _ := strings.Cut(e, "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	x, _ := strconv.Atoi(exp)
	k := len(digits)
	n := x + 1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	out := digits[:1]
	if k > 1 {
		out += "." + digits[1:]
	}
	return out + "e" + sign + strconv.Itoa(int(math.Abs(float64(n-1))))
}
