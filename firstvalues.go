// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import "math"

// Values written from the first value of their list (SPEC.md, section 3.4). A value v is written
// from a first value f at d digits as a step k and a residual r: x = (v - f) × 10^d, k is floor(x)
// plus 1 when x - floor(x) >= 0.5, c = f + k / 10^d, and r is the bits of v minus the bits of c. Each
// step is one rounded float64 operation: the conversions keep the compiler from fusing two of them.

// maxResidual is the largest residual of a value written from the first value of its list.
const maxResidual = 63

// scaleFromFirstValues is the mark of the points of a form some of whose rows are written from
// their first values.
const scaleFromFirstValues = -3

// maxStep is the largest step of a value written from the first value of its list, in magnitude.
const maxStep = 1 << 51

// fromFirst returns the value a reader makes of the first value, the step and the digits, before
// its residual.
func fromFirst(first float64, k int64, digits int) float64 {
	q := float64(float64(k) / pow10[digits])
	return float64(first + q)
}

// withResidual returns the value whose bits are those of c plus the residual.
func withResidual(c float64, residual int64) float64 {
	return math.Float64frombits(uint64(int64(math.Float64bits(c)) + residual))
}

// stepOf returns the step and the residual of v from the first value of its list at digits, or
// false when v cannot be written so.
func stepOf(v, first float64, digits int) (int64, int64, bool) {
	diff := float64(v - first)
	x := float64(diff * pow10[digits])
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, 0, false
	}
	k := math.Floor(x)
	if float64(x-k) >= 0.5 {
		k++
	}
	if math.Abs(k) > maxStep {
		return 0, 0, false
	}
	step := int64(k)
	bv, bc := math.Float64bits(v), math.Float64bits(fromFirst(first, step, digits))
	switch {
	case bv >= bc && bv-bc <= maxResidual:
		return step, int64(bv - bc), true
	case bv < bc && bc-bv <= maxResidual:
		return step, -int64(bc - bv), true
	}
	return 0, 0, false
}

// firstValueDigits returns the fewest digits at which every value of dimension d of a row that is
// not the first of its list can be written from the first value of its list: -1 for none, or when
// every list of the row has its first value only. The row starts at the point start, and its lists
// end at listEnds, in points.
func firstValueDigits(values []float64, start int, listEnds []int, stride, d int) int {
	any := false
	from := start
	for _, end := range listEnds {
		if end-from >= 2 {
			any = true
		}
		from = end
	}
	if !any {
		return -1
	}
	for digits := 0; digits <= maxDecimals; digits++ {
		ok := true
		from = start
		for _, end := range listEnds {
			if end == from {
				continue
			}
			first := values[from*stride+d]
			for p := from + 1; p < end && ok; p++ {
				if _, _, good := stepOf(values[p*stride+d], first, digits); !good {
					ok = false
				}
			}
			if !ok {
				break
			}
			from = end
		}
		if ok {
			return digits
		}
	}
	return -1
}
