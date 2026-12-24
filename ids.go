// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"encoding/binary"
	"strings"
)

// base32 is Crockford's base 32.
const base32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// keyDigits are the digits of a key, in the order of their values and their codes.
const keyDigits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var base32Value [256]int8

func init() {
	for i := range base32Value {
		base32Value[i] = -1
	}
	for i := 0; i < len(base32); i++ {
		base32Value[base32[i]] = int8(i)
	}
}

// IsOrigin reports whether s is an origin: 13 digits of Crockford's base 32, the first 0 to F.
func IsOrigin(s string) bool {
	if len(s) != 13 {
		return false
	}
	for i := 0; i < 13; i++ {
		v := base32Value[s[i]]
		if v < 0 || i == 0 && v > 15 {
			return false
		}
	}
	return true
}

func originNumber(s string) uint64 {
	var n uint64
	for i := 0; i < 13; i++ {
		n = n<<5 | uint64(base32Value[s[i]])
	}
	return n
}

func originText(n uint64) string {
	var b [13]byte
	for i := 12; i >= 0; i-- {
		b[i] = base32[n&31]
		n >>= 5
	}
	return string(b[:])
}

func base32Of(n uint64) string {
	var b [13]byte
	i := len(b)
	for {
		i--
		b[i] = base32[n%32]
		n /= 32
		if n == 0 {
			break
		}
	}
	return string(b[i:])
}

// FormatID is the text of an id: the origin, "-", the number in base 32.
func FormatID(origin string, number uint64) string {
	return origin + "-" + base32Of(number)
}

// ParseID returns the origin and the number of the text of an id.
func ParseID(text string) (string, uint64, bool) {
	if len(text) < 15 || len(text) > 25 || text[13] != '-' || !IsOrigin(text[:13]) || text[14] == '0' {
		return "", 0, false
	}
	var n uint64
	for i := 14; i < len(text); i++ {
		v := base32Value[text[i]]
		if v < 0 {
			return "", 0, false
		}
		if n > maxSafe {
			return "", 0, false
		}
		n = n*32 + uint64(v)
	}
	if n < 1 || n > maxSafe {
		return "", 0, false
	}
	return text[:13], n, true
}

// RowSuffix is the suffix of row i of a run: the number of its digits (one key digit), then its
// digits in base 61 written with 1 to z.
func RowSuffix(i uint64) string {
	var d []byte
	for {
		d = append(d, keyDigits[1+i%61])
		i /= 61
		if i == 0 {
			break
		}
	}
	var b strings.Builder
	b.WriteByte(keyDigits[len(d)])
	for k := len(d) - 1; k >= 0; k-- {
		b.WriteByte(d[k])
	}
	return b.String()
}

// rowOfSuffix is the row whose suffix is s, when s is the suffix of a row a key can number: a row
// of at most maxSafe-1, written as that row plus 1.
func rowOfSuffix(s string) (uint64, bool) {
	if len(s) < 2 {
		return 0, false
	}
	// 61^9 is above maxSafe, so no such row has more than 9 digits
	digits := strings.IndexByte(keyDigits, s[0])
	if digits < 1 || digits > 9 || len(s) != digits+1 || digits > 1 && s[1] == keyDigits[1] {
		return 0, false
	}
	var i uint64
	for k := 1; k < len(s); k++ {
		v := strings.IndexByte(keyDigits, s[k])
		if v < 1 {
			return 0, false
		}
		i = i*61 + uint64(v-1)
	}
	return i, i < maxSafe
}

// rowOfKey is the row whose key after stem is key, when key is stem and such a suffix.
func rowOfKey(key, stem string) (uint64, bool) {
	if !strings.HasPrefix(key, stem) {
		return 0, false
	}
	return rowOfSuffix(key[len(stem):])
}

func originBytes(origin string) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], originNumber(origin))
	return b[:]
}
