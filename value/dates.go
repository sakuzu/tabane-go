// SPDX-FileCopyrightText: 2026 SAKAIDA Atsushi
// SPDX-License-Identifier: Apache-2.0

package value

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// MaxOffset is the largest offset from UTC, in minutes (23:59).
const MaxOffset = 1439

// The range of a date: the days of a 32-bit signed integer.
const (
	minDays = -(1 << 31)
	maxDays = 1<<31 - 1
)

// The nanoseconds of a second and of a day.
const (
	secondNanoseconds = 1_000_000_000
	dayNanoseconds    = 86_400 * secondNanoseconds
)

// The first and the last date-time: the instant in microseconds is a 64-bit signed integer.
const (
	minSeconds            = -9_223_372_036_855
	minSecondsNanoseconds = 224_192_000
	maxSeconds            = 9_223_372_036_854
	maxSecondsNanoseconds = 775_807_999
)

// Date is a day of the proleptic Gregorian calendar, without a time or a zone: the number of
// days since 1970-01-01, from -2^31 to 2^31 - 1. Its text is YYYY-MM-DD (a year outside 0000 to
// 9999 is written with a sign and at least 6 digits).
type Date struct {
	Days int64
}

func (d Date) check() error {
	if d.Days < minDays || d.Days > maxDays {
		return valueError("not a day: %d", d.Days)
	}
	return nil
}

// Zone is the zone of a date-time. Its value is the mark of the zone in the canonical bytes.
type Zone uint8

// The zones of a date-time.
const (
	// ZoneUTC is an instant.
	ZoneUTC Zone = 0
	// ZoneOffset is an instant with the offset from UTC of its source.
	ZoneOffset Zone = 1
	// ZoneLocal is the time of a wall clock, not an instant.
	ZoneLocal Zone = 2
)

// DateTime is a date and a time: the seconds since 1970-01-01T00:00:00 (rounded down) and the
// nanoseconds within the second, in a zone. The seconds of an instant (ZoneUTC, ZoneOffset) count
// from 1970-01-01T00:00:00Z; those of a local date-time from midnight of 1970-01-01 of its wall
// clock. OffsetMinutes is the offset from UTC of ZoneOffset (-1439 to 1439), and 0 for the
// others. The instant in microseconds is a 64-bit signed integer.
type DateTime struct {
	Seconds       int64
	Nanoseconds   int32
	Zone          Zone
	OffsetMinutes int32
}

func (d DateTime) check() error {
	if d.Nanoseconds < 0 || d.Nanoseconds >= secondNanoseconds {
		return valueError("not nanoseconds of a second: %d", d.Nanoseconds)
	}
	if d.Seconds < minSeconds || d.Seconds == minSeconds && d.Nanoseconds < minSecondsNanoseconds ||
		d.Seconds > maxSeconds || d.Seconds == maxSeconds && d.Nanoseconds > maxSecondsNanoseconds {
		return valueError("a date-time out of its range: %d", d.Seconds)
	}
	switch d.Zone {
	case ZoneOffset:
		if d.OffsetMinutes > MaxOffset || d.OffsetMinutes < -MaxOffset {
			return valueError("not an offset: %d", d.OffsetMinutes)
		}
	case ZoneUTC, ZoneLocal:
		if d.OffsetMinutes != 0 {
			return valueError("an offset of a date-time of another zone than an offset")
		}
	default:
		return valueError("not a zone: %d", d.Zone)
	}
	return nil
}

// TimeOfDay is a time of a day without a date or a zone: the nanoseconds since midnight, 0 to
// 86,399,999,999,999. Its text is HH:MM:SS, then . and the digits of the nanoseconds without the
// zeros at their end when they are not 0.
type TimeOfDay struct {
	Nanoseconds int64
}

func (t TimeOfDay) check() error {
	if t.Nanoseconds < 0 || t.Nanoseconds >= dayNanoseconds {
		return valueError("not a time: %d", t.Nanoseconds)
	}
	return nil
}

// Duration is a length of time: months and days (32-bit signed integers), seconds (from
// -(2^53 - 1) to 2^53 - 1) and the nanoseconds within the second (-999,999,999 to 999,999,999,
// of the sign of the seconds). Its text is the duration of ISO 8601 (P1M2DT3.5S).
type Duration struct {
	Months      int32
	Days        int32
	Seconds     int64
	Nanoseconds int64
}

func (d Duration) check() error {
	if d.Seconds > MaxSafe || d.Seconds < -MaxSafe {
		return valueError("not seconds of a duration: %d", d.Seconds)
	}
	if d.Nanoseconds >= secondNanoseconds || d.Nanoseconds <= -secondNanoseconds {
		return valueError("not nanoseconds of a duration: %d", d.Nanoseconds)
	}
	if d.Seconds > 0 && d.Nanoseconds < 0 || d.Seconds < 0 && d.Nanoseconds > 0 {
		return valueError("the seconds and the nanoseconds of a duration of two signs")
	}
	return nil
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// daysFromCivil returns the days since 1970-01-01 of a day of the proleptic Gregorian calendar.
// This and civilFromDays follow days_from_civil and civil_from_days of Howard Hinnant's
// "chrono-Compatible Low-Level Date Algorithms".
func daysFromCivil(y, m, d int64) int64 {
	yy := y
	if m <= 2 {
		yy--
	}
	era := floorDiv(yy, 400)
	yoe := yy - era*400
	mp := (m + 9) % 12
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// civilFromDays returns the day of the proleptic Gregorian calendar of a number of days since
// 1970-01-01.
func civilFromDays(days int64) (y, m, d int64) {
	z := days + 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d = doy - (153*mp+2)/5 + 1
	if mp < 10 {
		m = mp + 3
	} else {
		m = mp - 9
	}
	y = yoe + era*400
	if m <= 2 {
		y++
	}
	return y, m, d
}

func pad(n int64, width int) string {
	s := strconv.FormatInt(n, 10)
	if len(s) < width {
		s = strings.Repeat("0", width-len(s)) + s
	}
	return s
}

func yearText(y int64) string {
	if y >= 0 && y <= 9999 {
		return pad(y, 4)
	}
	if y < 0 {
		return "-" + pad(-y, 6)
	}
	return "+" + pad(y, 6)
}

var (
	dateRe     = regexp.MustCompile(`^([+-][0-9]{6,}|[0-9]{4})-([0-9]{2})-([0-9]{2})$`)
	timeRe     = regexp.MustCompile(`^([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]{1,9}))?$`)
	dateTimeRe = regexp.MustCompile(`^([+-][0-9]{6,}|[0-9]{4})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]{1,9}))?(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	durationRe = regexp.MustCompile(`^(-)?P(?:([0-9]+)Y)?(?:([0-9]+)M)?(?:([0-9]+)D)?(?:T(?:([0-9]+)H)?(?:([0-9]+)M)?(?:([0-9]+)(?:\.([0-9]{1,9}))?S)?)?$`)
)

// The largest year whose days can be a safe integer, with room for the arithmetic
const maxYear = 30_000_000_000_000

func parseDay(ys, ms, ds string) (int64, error) {
	y, err := strconv.ParseInt(strings.TrimPrefix(ys, "+"), 10, 64)
	if err != nil || y > maxYear || y < -maxYear {
		return 0, valueError("a day too far: %s", ys)
	}
	m, _ := strconv.ParseInt(ms, 10, 64)
	d, _ := strconv.ParseInt(ds, 10, 64)
	if ys[0] == '-' && y == 0 {
		return 0, valueError("the year -0")
	}
	if m < 1 || m > 12 || d < 1 {
		return 0, valueError("no day %s-%s-%s", ys, ms, ds)
	}
	days := daysFromCivil(y, m, d)
	_, bm, bd := civilFromDays(days)
	if bm != m || bd != d {
		return 0, valueError("no day %s-%s-%s", ys, ms, ds)
	}
	if days > maxDays || days < minDays {
		return 0, valueError("a day out of its range: %s-%s-%s", ys, ms, ds)
	}
	return days, nil
}

// fractionNanoseconds returns the nanoseconds of the digits of a fraction (1 to 9 of them).
func fractionNanoseconds(digits string) int64 {
	if digits == "" {
		return 0
	}
	n, _ := strconv.ParseInt(digits+strings.Repeat("0", 9-len(digits)), 10, 64)
	return n
}

// fractionText returns the digits of nanoseconds after a point, without the zeros at their end
// ("" for 0).
func fractionText(nanoseconds int64) string {
	if nanoseconds == 0 {
		return ""
	}
	return "." + strings.TrimRight(pad(nanoseconds, 9), "0")
}

func timeNanoseconds(hs, ms, ss, fraction string) (int64, error) {
	h, _ := strconv.ParseInt(hs, 10, 64)
	m, _ := strconv.ParseInt(ms, 10, 64)
	s, _ := strconv.ParseInt(ss, 10, 64)
	if h > 23 || m > 59 || s > 59 {
		return 0, valueError("not a time: %s:%s:%s", hs, ms, ss)
	}
	return (h*3600+m*60+s)*secondNanoseconds + fractionNanoseconds(fraction), nil
}

func timeText(secondsOfDay, nanoseconds int64) string {
	return pad(secondsOfDay/3600, 2) + ":" + pad(secondsOfDay%3600/60, 2) + ":" +
		pad(secondsOfDay%60, 2) + fractionText(nanoseconds)
}

// ParseDate reads a date from its text YYYY-MM-DD.
func ParseDate(text string) (Date, error) {
	m := dateRe.FindStringSubmatch(text)
	if m == nil {
		return Date{}, valueError("not a date: %s", text)
	}
	days, err := parseDay(m[1], m[2], m[3])
	if err != nil {
		return Date{}, err
	}
	return Date{Days: days}, nil
}

// String returns the text of the date.
func (d Date) String() string {
	y, m, dd := civilFromDays(d.Days)
	return fmt.Sprintf("%s-%s-%s", yearText(y), pad(m, 2), pad(dd, 2))
}

// ParseTimeOfDay reads a time from its text HH:MM:SS, with 1 to 9 digits of a fraction.
func ParseTimeOfDay(text string) (TimeOfDay, error) {
	m := timeRe.FindStringSubmatch(text)
	if m == nil {
		return TimeOfDay{}, valueError("not a time: %s", text)
	}
	n, err := timeNanoseconds(m[1], m[2], m[3], m[4])
	if err != nil {
		return TimeOfDay{}, err
	}
	return TimeOfDay{Nanoseconds: n}, nil
}

// String returns the text of the time.
func (t TimeOfDay) String() string {
	return timeText(t.Nanoseconds/secondNanoseconds, t.Nanoseconds%secondNanoseconds)
}

// ParseDateTime reads a date-time from its text: YYYY-MM-DDTHH:MM:SS, an optional fraction of
// 1 to 9 digits, then nothing (local), Z (UTC) or an offset +HH:MM / -HH:MM (the time is the
// local time of the offset).
func ParseDateTime(text string) (DateTime, error) {
	m := dateTimeRe.FindStringSubmatch(text)
	if m == nil {
		return DateTime{}, valueError("not a date-time: %s", text)
	}
	days, err := parseDay(m[1], m[2], m[3])
	if err != nil {
		return DateTime{}, err
	}
	ofDay, err := timeNanoseconds(m[4], m[5], m[6], m[7])
	if err != nil {
		return DateTime{}, err
	}
	local := days*86400 + ofDay/secondNanoseconds
	dt := DateTime{Seconds: local, Nanoseconds: int32(ofDay % secondNanoseconds)}
	switch {
	case m[8] == "":
		dt.Zone = ZoneLocal
	case m[8] == "Z":
		dt.Zone = ZoneUTC
	default:
		oh, _ := strconv.ParseInt(m[8][1:3], 10, 64)
		om, _ := strconv.ParseInt(m[8][4:6], 10, 64)
		if om > 59 {
			return DateTime{}, valueError("not an offset: %s", text)
		}
		offset := oh*60 + om
		if m[8][0] == '-' {
			offset = -offset
		}
		if offset > MaxOffset || offset < -MaxOffset {
			return DateTime{}, valueError("not an offset: %s", text)
		}
		dt.Zone = ZoneOffset
		dt.OffsetMinutes = int32(offset)
		dt.Seconds = local - offset*60
	}
	if err := dt.check(); err != nil {
		return DateTime{}, err
	}
	return dt, nil
}

// String returns the text of the date-time.
func (d DateTime) String() string {
	local := d.Seconds + int64(d.OffsetMinutes)*60
	days := floorDiv(local, 86400)
	y, m, dd := civilFromDays(days)
	var b strings.Builder
	fmt.Fprintf(&b, "%s-%s-%sT%s", yearText(y), pad(m, 2), pad(dd, 2),
		timeText(local-days*86400, int64(d.Nanoseconds)))
	switch d.Zone {
	case ZoneUTC:
		b.WriteString("Z")
	case ZoneOffset:
		a := int64(d.OffsetMinutes)
		sign := "+"
		if a < 0 {
			sign = "-"
			a = -a
		}
		b.WriteString(sign + pad(a/60, 2) + ":" + pad(a%60, 2))
	}
	return b.String()
}

// parseDigits reads digits as an integer of at most 2^53 - 1 (ok is false beyond).
func parseDigits(s string) (int64, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n <= MaxSafe
}

// ParseDuration reads a duration from its text of ISO 8601: P, then years, months and days, and
// after T hours, minutes and seconds (the seconds with 1 to 9 digits of a fraction), - before P
// for a negative one (P1Y2M3DT4H5M6.5S, -P1D).
func ParseDuration(text string) (Duration, error) {
	m := durationRe.FindStringSubmatch(text)
	if m == nil || strings.HasSuffix(text, "P") || strings.HasSuffix(text, "T") {
		return Duration{}, valueError("not a duration: %s", text)
	}
	var n [6]int64
	for i := range n {
		v, ok := parseDigits(m[i+2])
		if !ok {
			return Duration{}, valueError("a duration out of its range: %s", text)
		}
		n[i] = v
	}
	if n[0] > MaxSafe/12 || n[3] > MaxSafe/3600 || n[4] > MaxSafe/60 {
		return Duration{}, valueError("a duration out of its range: %s", text)
	}
	months := n[0]*12 + n[1]
	days := n[2]
	seconds := n[3]*3600 + n[4]*60 + n[5]
	if months > MaxSafe || seconds > MaxSafe {
		return Duration{}, valueError("a duration out of its range: %s", text)
	}
	if months > maxDays || days > maxDays {
		return Duration{}, valueError("a duration out of its range: %s", text)
	}
	nanoseconds := fractionNanoseconds(m[8])
	d := Duration{Months: int32(months), Days: int32(days), Seconds: seconds, Nanoseconds: nanoseconds}
	if m[1] != "" {
		d = Duration{Months: -d.Months, Days: -d.Days, Seconds: -d.Seconds, Nanoseconds: -d.Nanoseconds}
	}
	if err := d.check(); err != nil {
		return Duration{}, err
	}
	return d, nil
}

func sign64(v int64) int64 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// mixedSigns reports whether the members of a duration have both signs (it has no text in ISO
// 8601).
func (d Duration) mixedSigns() bool {
	all := [3]int64{int64(d.Months), int64(d.Days), d.Seconds + sign64(d.Nanoseconds)}
	pos, neg := false, false
	for _, v := range all {
		pos = pos || v > 0
		neg = neg || v < 0
	}
	return pos && neg
}

func durationText(months, days, seconds, nanoseconds int64) string {
	part := func(v int64, unit string) string {
		if v == 0 {
			return ""
		}
		return strconv.FormatInt(v, 10) + unit
	}
	years := months / 12
	date := part(years, "Y") + part(months-years*12, "M") + part(days, "D")
	hours := seconds / 3600
	minutes := (seconds - hours*3600) / 60
	rest := seconds - hours*3600 - minutes*60
	time := part(hours, "H") + part(minutes, "M")
	if rest != 0 || nanoseconds != 0 {
		sign := ""
		if rest < 0 || nanoseconds < 0 {
			sign = "-"
		}
		a, an := rest, nanoseconds
		if a < 0 {
			a = -a
		}
		if an < 0 {
			an = -an
		}
		time += sign + strconv.FormatInt(a, 10) + fractionText(an) + "S"
	}
	if date == "" && time == "" {
		return "PT0S"
	}
	if time != "" {
		date += "T" + time
	}
	return "P" + date
}

// String returns the text of ISO 8601 of the duration (P1M2DT3.5S, -P1D, PT0S). A duration with
// members of both signs has no text in ISO 8601: its text then gives each part its own sign
// (P1M-2D), which ParseDuration does not read.
func (d Duration) String() string {
	m, dd, s, n := int64(d.Months), int64(d.Days), d.Seconds, d.Nanoseconds
	if m <= 0 && dd <= 0 && s <= 0 && n <= 0 && (m < 0 || dd < 0 || s < 0 || n < 0) {
		return "-" + durationText(-m, -dd, -s, -n)
	}
	return durationText(m, dd, s, n)
}
