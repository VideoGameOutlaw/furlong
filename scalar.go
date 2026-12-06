package furlong

import (
	"math"
	"strconv"
	"strings"
)

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func digitOf(c byte, base int) bool {
	switch base {
	case 2:
		return c == '0' || c == '1'
	case 8:
		return c >= '0' && c <= '7'
	case 16:
		return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	}
	return isDigit(c)
}

// digitRun reports whether s is one or more digits of the base with single
// underscores allowed only between digits.
func digitRun(s string, base int) bool {
	if s == "" {
		return false
	}
	prevDigit := false
	for i := 0; i < len(s); i++ {
		if s[i] == '_' {
			if !prevDigit {
				return false
			}
			prevDigit = false
			continue
		}
		if !digitOf(s[i], base) {
			return false
		}
		prevDigit = true
	}
	return prevDigit
}

const errIntRange = "integer does not fit in 64 bits"

// parseNumber parses an integer or float token. It returns a non-empty
// message when the token is not valid TOML.
func parseNumber(tok string) (kind Kind, i int64, f float64, msg string) {
	switch tok {
	case "inf", "+inf":
		return Float, 0, math.Inf(1), ""
	case "-inf":
		return Float, 0, math.Inf(-1), ""
	case "nan", "+nan", "-nan":
		return Float, 0, math.NaN(), ""
	case "":
		return 0, 0, 0, "invalid value"
	}
	if len(tok) > 1 && tok[0] == '0' && (tok[1] == 'x' || tok[1] == 'o' || tok[1] == 'b') {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[tok[1]]
		if !digitRun(tok[2:], base) {
			return 0, 0, 0, "invalid base-" + strconv.Itoa(base) + " integer"
		}
		u, err := strconv.ParseUint(strings.ReplaceAll(tok[2:], "_", ""), base, 64)
		if err != nil || u > math.MaxInt64 {
			return 0, 0, 0, errIntRange
		}
		return Integer, int64(u), 0, ""
	}
	p := 0
	if tok[0] == '+' || tok[0] == '-' {
		p = 1
	}
	run := func() string {
		st := p
		for p < len(tok) && (isDigit(tok[p]) || tok[p] == '_') {
			p++
		}
		return tok[st:p]
	}
	ip := run()
	if !digitRun(ip, 10) {
		return 0, 0, 0, "invalid value"
	}
	if len(ip) > 1 && ip[0] == '0' {
		return 0, 0, 0, "leading zeros are not allowed"
	}
	isFloat := false
	if p < len(tok) && tok[p] == '.' {
		p++
		if !digitRun(run(), 10) {
			return 0, 0, 0, "invalid float: digits are required after '.'"
		}
		isFloat = true
	}
	if p < len(tok) && (tok[p] == 'e' || tok[p] == 'E') {
		p++
		if p < len(tok) && (tok[p] == '+' || tok[p] == '-') {
			p++
		}
		if !digitRun(run(), 10) {
			return 0, 0, 0, "invalid float exponent"
		}
		isFloat = true
	}
	if p != len(tok) {
		return 0, 0, 0, "invalid number"
	}
	clean := strings.ReplaceAll(tok, "_", "")
	if !isFloat {
		n, err := strconv.ParseInt(clean, 10, 64)
		if err != nil {
			return 0, 0, 0, errIntRange
		}
		return Integer, n, 0, ""
	}
	// A range error still yields the right value: ±Inf or a (signed) zero.
	x, _ := strconv.ParseFloat(clean, 64)
	return Float, 0, x, ""
}

func dateShape(t string) bool {
	return len(t) >= 5 && isDigit(t[0]) && isDigit(t[1]) && isDigit(t[2]) && isDigit(t[3]) && t[4] == '-'
}

func timeShape(t string) bool {
	return len(t) >= 3 && isDigit(t[0]) && isDigit(t[1]) && t[2] == ':'
}

func daysIn(year, month int) int {
	switch month {
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// parseDatetime parses a token that looks like a date or a time.
func parseDatetime(tok string) (d Datetime, msg string) {
	p := 0
	num := func(n int) int {
		if p+n > len(tok) {
			p = len(tok) + 1
			return 0
		}
		v := 0
		for k := 0; k < n; k++ {
			if !isDigit(tok[p+k]) {
				p = len(tok) + 1
				return 0
			}
			v = v*10 + int(tok[p+k]-'0')
		}
		p += n
		return v
	}
	lit := func(c byte) {
		if p < len(tok) && tok[p] == c {
			p++
		} else {
			p = len(tok) + 1
		}
	}
	hasDate := dateShape(tok)
	if hasDate {
		d.Year = int16(num(4))
		lit('-')
		d.Month = int8(num(2))
		lit('-')
		d.Day = int8(num(2))
		if p > len(tok) {
			return d, "invalid date"
		}
		if d.Month < 1 || d.Month > 12 || d.Day < 1 || int(d.Day) > daysIn(int(d.Year), int(d.Month)) {
			return d, "date is out of range"
		}
		if p == len(tok) {
			d.Kind = LocalDate
			return d, ""
		}
		if c := tok[p]; c != 'T' && c != 't' && c != ' ' {
			return d, "invalid date"
		}
		p++
	}
	d.Hour = int8(num(2))
	lit(':')
	d.Minute = int8(num(2))
	lit(':')
	d.Second = int8(num(2))
	if p > len(tok) {
		return d, "invalid time (expected HH:MM:SS)"
	}
	if d.Hour > 23 || d.Minute > 59 || d.Second > 59 {
		return d, "time is out of range"
	}
	if p < len(tok) && tok[p] == '.' {
		p++
		st := p
		for p < len(tok) && isDigit(tok[p]) {
			if p-st < 9 {
				d.Nanosecond = d.Nanosecond*10 + int32(tok[p]-'0')
			}
			p++
		}
		if p == st {
			return d, "invalid fractional seconds"
		}
		for k := p - st; k < 9; k++ {
			d.Nanosecond *= 10
		}
	}
	switch {
	case p == len(tok):
		d.Kind = LocalTime
		if hasDate {
			d.Kind = LocalDateTime
		}
		return d, ""
	case !hasDate:
		return d, "invalid time"
	case (tok[p] == 'Z' || tok[p] == 'z') && p+1 == len(tok):
		d.Kind = OffsetDateTime
		return d, ""
	case tok[p] == '+' || tok[p] == '-':
		neg := tok[p] == '-'
		p++
		h := num(2)
		lit(':')
		m := num(2)
		if p != len(tok) {
			return d, "invalid UTC offset"
		}
		if h > 23 || m > 59 {
			return d, "UTC offset is out of range"
		}
		d.Offset = int16(h*60 + m)
		if neg {
			d.Offset = -d.Offset
		}
		d.Kind = OffsetDateTime
		return d, ""
	}
	return d, "invalid datetime"
}
