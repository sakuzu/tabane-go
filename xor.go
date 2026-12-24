// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package tabane

import (
	"math"
	"math/bits"
)

// xorSink writes float64 values as the XOR of each with the one before (SPEC.md, section 3.2).
type xorSink struct {
	out   []byte
	free  uint
	prev  uint64
	lead  int
	trail int
}

// nanBits are the bits of the one NaN of the format (math.NaN has others).
const nanBits = 0x7ff8000000000000

func newXorSink() *xorSink { return &xorSink{lead: -1} }

// write writes the lowest n bits of v, the highest first.
func (x *xorSink) write(v uint64, n uint) {
	for n > 0 {
		if x.free == 0 {
			x.out = append(x.out, 0)
			x.free = 8
		}
		take := min(n, x.free)
		chunk := byte((v >> (n - take)) & (1<<take - 1))
		x.out[len(x.out)-1] |= chunk << (x.free - take)
		x.free -= take
		n -= take
	}
}

func (x *xorSink) put(v float64) {
	b := math.Float64bits(v)
	if v != v {
		b = nanBits
	}
	d := b ^ x.prev
	x.prev = b
	if d == 0 {
		x.write(0, 1)
		return
	}
	lead := bits.LeadingZeros64(d)
	trail := bits.TrailingZeros64(d)
	if lead > 31 {
		lead = 31
	}
	if x.lead >= 0 && lead >= x.lead && trail >= x.trail {
		x.write(0b10, 2)
		x.write(d>>uint(x.trail), uint(64-x.lead-x.trail))
		return
	}
	sig := 64 - lead - trail
	x.write(0b11, 2)
	x.write(uint64(lead), 5)
	x.write(uint64(sig-1), 6)
	x.write(d>>uint(trail), uint(sig))
	x.lead = lead
	x.trail = trail
}

func (x *xorSink) finish() []byte { return x.out }

// xorSource reads what an xorSink wrote.
type xorSource struct {
	b     []byte
	pos   uint
	prev  uint64
	lead  int
	trail int
}

func newXorSource(b []byte) *xorSource { return &xorSource{b: b, lead: -1} }

func (x *xorSource) read(n uint) (uint64, error) {
	var v uint64
	for n > 0 {
		i := x.pos >> 3
		if i >= uint(len(x.b)) {
			return 0, formatError("a stream of floats ends early")
		}
		off := x.pos & 7
		avail := 8 - off
		take := min(n, avail)
		c := uint64(x.b[i]>>(avail-take)) & (1<<take - 1)
		v = v<<take | c
		x.pos += take
		n -= take
	}
	return v, nil
}

func (x *xorSource) get() (float64, error) {
	bit, err := x.read(1)
	if err != nil {
		return 0, err
	}
	if bit == 1 {
		ctl, err := x.read(1)
		if err != nil {
			return 0, err
		}
		var d uint64
		if ctl == 0 {
			if x.lead < 0 {
				return 0, formatError("a float in a window before any window")
			}
			w, err := x.read(uint(64 - x.lead - x.trail))
			if err != nil {
				return 0, err
			}
			d = w << uint(x.trail)
		} else {
			lead, err := x.read(5)
			if err != nil {
				return 0, err
			}
			s, err := x.read(6)
			if err != nil {
				return 0, err
			}
			sig := int(s) + 1
			trail := 64 - int(lead) - sig
			if trail < 0 {
				return 0, formatError("a window of a float past its 64 bits")
			}
			w, err := x.read(uint(sig))
			if err != nil {
				return 0, err
			}
			d = w << uint(trail)
			x.lead = int(lead)
			x.trail = trail
		}
		x.prev ^= d
	}
	v := math.Float64frombits(x.prev)
	if v != v && x.prev != nanBits {
		return 0, formatError("a NaN of other bits")
	}
	return v, nil
}

// finished reports whether every byte was read but the 0 bits that pad the last.
func (x *xorSource) finished() bool {
	used := (x.pos + 7) >> 3
	if used != uint(len(x.b)) {
		return false
	}
	off := x.pos & 7
	if off == 0 {
		return true
	}
	return x.b[len(x.b)-1]&(1<<(8-off)-1) == 0
}
