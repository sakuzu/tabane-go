// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import "math"

// maxDecimals is the most decimal digits tried.
const maxDecimals = 13

// maxDecimalInteger is the largest integer of a decimal value, in magnitude.
const maxDecimalInteger = 1 << 51

// pow10 holds the powers of ten, exact.
var pow10 = func() [maxDecimals + 1]float64 {
	var p [maxDecimals + 1]float64
	p[0] = 1
	for d := 1; d <= maxDecimals; d++ {
		p[d] = p[d-1] * 10
	}
	return p
}()

// decimalAt returns the integer of v at d digits when it reads back to v (SPEC.md, section 3.3).
// Each step is one rounded float64 operation: the conversions keep the compiler from fusing a
// multiplication and an addition, which would round once instead of twice.
func decimalAt(v float64, d int) (int64, bool) {
	if v == 0 && math.Signbit(v) || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	p := pow10[d]
	x := float64(v * p)
	k := math.Floor(x)
	if float64(x-k) >= 0.5 {
		k++
	}
	if math.Abs(k) > maxDecimalInteger {
		return 0, false
	}
	if float64(k/p) != v {
		return 0, false
	}
	return int64(k), true
}

// fewestDecimals returns the fewest digits v is decimal at (-1 for none).
func fewestDecimals(v float64) int {
	for d := 0; d <= maxDecimals; d++ {
		if _, ok := decimalAt(v, d); ok {
			return d
		}
	}
	return -1
}
