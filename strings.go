package furlong

import (
	"strings"
	"unicode/utf8"
)

// basic parses the rest of a single-line basic string; the opening quote
// has been consumed.
func (p *parser) basic() string {
	var sb strings.Builder
	st, seg := p.i-1, p.i
	for {
		if p.eof() {
			p.fail(st, "unterminated string")
		}
		switch c := p.s[p.i]; {
		case c == '"':
			sb.WriteString(p.s[seg:p.i])
			p.i++
			return sb.String()
		case c == '\\':
			sb.WriteString(p.s[seg:p.i])
			p.i++
			p.escape(&sb)
			seg = p.i
		case c == '\n' || c == '\r':
			p.fail(st, "unterminated string (newline in a single-line string)")
		case isControl(c):
			p.fail(p.i, "control character U+%04X must be escaped in a string", c)
		default:
			p.i++
		}
	}
}

// literal parses the rest of a single-line literal string.
func (p *parser) literal() string {
	st := p.i
	for {
		if p.eof() {
			p.fail(st-1, "unterminated string")
		}
		switch c := p.s[p.i]; {
		case c == '\'':
			p.i++
			return p.s[st : p.i-1]
		case c == '\n' || c == '\r':
			p.fail(st-1, "unterminated string (newline in a single-line string)")
		case isControl(c):
			p.fail(p.i, "control character U+%04X is not allowed in a literal string", c)
		default:
			p.i++
		}
	}
}

// escape decodes one escape sequence; the backslash has been consumed.
func (p *parser) escape(sb *strings.Builder) {
	at := p.i - 1
	if p.eof() {
		p.fail(at, "unterminated string")
	}
	c := p.s[p.i]
	p.i++
	n := 0
	switch c {
	case 'b':
		sb.WriteByte('\b')
	case 't':
		sb.WriteByte('\t')
	case 'n':
		sb.WriteByte('\n')
	case 'f':
		sb.WriteByte('\f')
	case 'r':
		sb.WriteByte('\r')
	case '"', '\\':
		sb.WriteByte(c)
	case 'u':
		n = 4
	case 'U':
		n = 8
	default:
		r, _ := utf8.DecodeRuneInString(p.s[p.i-1:])
		p.fail(at, "invalid escape sequence '\\%c'", r)
	}
	if n == 0 {
		return
	}
	var r uint32
	for k := 0; k < n; k++ {
		if p.eof() || !digitOf(p.s[p.i], 16) {
			p.fail(at, "escape '\\%c' needs %d hexadecimal digits", c, n)
		}
		d := p.s[p.i] | 0x20
		if d >= 'a' {
			d -= 'a' - 10
		} else {
			d -= '0'
		}
		r = r<<4 | uint32(d)
		p.i++
	}
	if r > 0x10FFFF || r >= 0xD800 && r <= 0xDFFF {
		p.fail(at, "escape U+%X is not a Unicode scalar value", r)
	}
	sb.WriteRune(rune(r))
}

// multiline parses the rest of a """basic""" or ”'literal”' string; the
// opening delimiter has been consumed. CRLF in the content becomes LF.
func (p *parser) multiline(q byte) string {
	var sb strings.Builder
	st := p.i - 3
	p.newline()
	seg := p.i
	for {
		if p.eof() {
			p.fail(st, "unterminated multi-line string")
		}
		switch c := p.s[p.i]; {
		case c == q:
			// Up to two quotes may sit directly before the closing three.
			n := 1
			for n < 5 && p.i+n < len(p.s) && p.s[p.i+n] == q {
				n++
			}
			p.i += n
			if n >= 3 {
				sb.WriteString(p.s[seg : p.i-3])
				return sb.String()
			}
		case c == '\\' && q == '"':
			sb.WriteString(p.s[seg:p.i])
			p.i++
			j := p.i
			for j < len(p.s) && (p.s[j] == ' ' || p.s[j] == '\t') {
				j++
			}
			p.i, j = j, p.i
			if p.newline() {
				// Line-ending backslash: drop whitespace up to the next content.
				for p.newline() || p.peek() == ' ' || p.peek() == '\t' {
					if c := p.peek(); c == ' ' || c == '\t' {
						p.skipWS()
					}
				}
			} else {
				p.i = j
				p.escape(&sb)
			}
			seg = p.i
		case c == '\n':
			p.i++
		case c == '\r':
			sb.WriteString(p.s[seg:p.i])
			if !p.newline() {
				p.fail(p.i, "bare carriage return is not allowed in a string")
			}
			sb.WriteByte('\n')
			seg = p.i
		case isControl(c):
			p.fail(p.i, "control character U+%04X is not allowed in a multi-line string", c)
		default:
			p.i++
		}
	}
}
