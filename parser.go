package furlong

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

// MaxDepth bounds the number of parts in one dotted key or header, and
// the nesting of a value: arrays, inline tables and the parts of dotted
// keys inside them count together. Hostile input therefore cannot exhaust
// the stack; no table is more than 2*MaxDepth levels below the root.
const MaxDepth = 500

// Default limits used by Decode, Unmarshal and ParseDocument.
const (
	DefaultMaxBytes  = 16 << 20 // 16 MiB of input
	DefaultMaxValues = 1 << 20  // tables, arrays and scalars, implicit tables included
)

// Limits bounds the size of a document. The decoder builds one 112-byte
// node per value, and a value can be as short as two bytes of input ("a."
// in a header, "0," in an array), so the tree can be far larger than the
// text; MaxValues is what bounds memory. A zero field means the default.
// MaxBytes can never exceed 2 GiB.
type Limits struct {
	MaxBytes  int
	MaxValues int
}

func (l Limits) norm() Limits {
	if l.MaxBytes <= 0 {
		l.MaxBytes = DefaultMaxBytes
	}
	if l.MaxBytes > math.MaxInt32 {
		l.MaxBytes = math.MaxInt32
	}
	if l.MaxValues <= 0 {
		l.MaxValues = DefaultMaxValues
	}
	return l
}

// ParseError is a syntax or semantic error with its source position.
// Col counts Unicode characters, starting at 1; Offset is in bytes.
type ParseError struct {
	Line, Col, Offset int
	Msg               string
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("toml: line %d, column %d: %s", e.Line, e.Col, e.Msg)
}

type parser struct {
	s       string
	i       int
	root    *Value
	cur     *Value
	section int32 // id of the table section whose dotted keys may be extended
	nextSec int32
	depth   int
	lim     Limits
	vals    []*Value // every value; Line holds the byte offset until positions runs
	doc     *Document
}

// Decode parses a TOML document into a tree rooted at a table, within
// the default limits.
func Decode(data []byte) (*Value, error) { return DecodeWithLimits(data, Limits{}) }

// DecodeWithLimits is Decode with explicit limits.
func DecodeWithLimits(data []byte, lim Limits) (*Value, error) {
	if err := lim.check(len(data)); err != nil {
		return nil, err
	}
	return parse(string(data), nil, lim)
}

// check rejects oversized input before it is copied.
func (l Limits) check(n int) error {
	if max := l.norm().MaxBytes; n > max {
		return &ParseError{Line: 1, Col: 1, Msg: fmt.Sprintf("document is %d bytes, over the limit of %d", n, max)}
	}
	return nil
}

func parse(s string, doc *Document, lim Limits) (root *Value, err error) {
	if err := lim.check(len(s)); err != nil {
		return nil, err
	}
	p := &parser{s: s, doc: doc, section: 1, nextSec: 2, lim: lim.norm()}
	defer func() {
		if r := recover(); r != nil {
			pe, ok := r.(*ParseError)
			if !ok {
				panic(r)
			}
			root, err = nil, pe
		}
	}()
	for i := 0; !utf8.ValidString(s) && i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			p.fail(i, "invalid UTF-8")
		}
		i += n
	}
	p.root = &Value{Kind: Table, flags: flagExplicit}
	p.cur = p.root
	p.run()
	p.positions()
	return p.root, nil
}

func position(s string, off int) (line, col int) {
	line, col = 1, 1
	for i, r := range s {
		if i >= off {
			break
		}
		if r == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
	}
	return
}

func (p *parser) fail(off int, format string, args ...any) {
	line, col := position(p.s, off)
	panic(&ParseError{Line: line, Col: col, Offset: off, Msg: fmt.Sprintf(format, args...)})
}

// note registers a new value and its byte offset, and enforces MaxValues.
func (p *parser) note(v *Value, off int) {
	if len(p.vals) >= p.lim.MaxValues {
		p.fail(off, "document has more than %d values (tables, arrays and scalars)", p.lim.MaxValues)
	}
	v.Line = int32(off)
	p.vals = append(p.vals, v)
}

// positions turns the byte offset of every value into Line and Col in one
// pass over the source; the values are sorted into source order first.
func (p *parser) positions() {
	sort.Slice(p.vals, func(a, b int) bool { return p.vals[a].Line < p.vals[b].Line })
	var line, col int32 = 1, 1
	k := 0
	for i, r := range p.s {
		for k < len(p.vals) && int(p.vals[k].Line) <= i {
			p.vals[k].Line, p.vals[k].Col = line, col
			k++
		}
		if k == len(p.vals) {
			return
		}
		if r == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
	}
	for ; k < len(p.vals); k++ {
		p.vals[k].Line, p.vals[k].Col = line, col
	}
}

func (p *parser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *parser) eof() bool { return p.i >= len(p.s) }

func (p *parser) skipWS() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

// newline consumes LF or CRLF and reports whether it did.
func (p *parser) newline() bool {
	if p.peek() == '\n' {
		p.i++
		return true
	}
	if p.peek() == '\r' && p.i+1 < len(p.s) && p.s[p.i+1] == '\n' {
		p.i += 2
		return true
	}
	return false
}

func isControl(c byte) bool { return c < 0x20 && c != '\t' || c == 0x7f }

func (p *parser) comment() {
	p.i++
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '\n' || c == '\r' && p.i+1 < len(p.s) && p.s[p.i+1] == '\n' {
			return
		}
		if isControl(c) {
			p.fail(p.i, "control character U+%04X is not allowed in a comment", c)
		}
		p.i++
	}
}

// skipTrivia skips whitespace, newlines and comments (inside arrays).
func (p *parser) skipTrivia() {
	for {
		p.skipWS()
		if p.peek() == '#' {
			p.comment()
		} else if !p.newline() {
			return
		}
	}
}

func (p *parser) run() {
	for {
		p.skipWS()
		if p.eof() {
			return
		}
		if p.newline() {
			continue
		}
		c := p.s[p.i]
		if c == '#' {
			p.comment()
			continue
		}
		start := p.i
		if c == '[' {
			p.header()
		} else {
			p.keyval()
		}
		p.skipWS()
		if p.peek() == '#' {
			p.comment()
		}
		if !p.eof() && !p.newline() {
			p.fail(p.i, "expected a newline or the end of the document after a statement")
		}
		if p.doc != nil {
			p.doc.record(c == '[', start, p.i)
		}
	}
}

func isBare(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || isDigit(c) || c == '-' || c == '_'
}

func (p *parser) key() []string {
	var parts []string
	for {
		if len(parts) == MaxDepth {
			p.fail(p.i, "dotted key has more than %d parts", MaxDepth)
		}
		switch c := p.peek(); {
		case p.eof():
			p.fail(p.i, "expected a key")
		case c == '"':
			p.i++
			parts = append(parts, p.basic())
		case c == '\'':
			p.i++
			parts = append(parts, p.literal())
		default:
			st := p.i
			for p.i < len(p.s) && isBare(p.s[p.i]) {
				p.i++
			}
			if p.i == st {
				r, _ := utf8.DecodeRuneInString(p.s[st:])
				p.fail(st, "expected a key, found %q", r)
			}
			parts = append(parts, p.s[st:p.i])
		}
		p.skipWS()
		if p.peek() != '.' {
			return parts
		}
		p.i++
		p.skipWS()
	}
}

func (p *parser) keyval() {
	start := p.i
	k := p.key()
	if p.peek() != '=' {
		p.fail(p.i, "expected '=' after the key")
	}
	p.i++
	p.skipWS()
	vs := p.i
	v := p.keyed(k, start)
	p.assign(p.cur, k, v, start)
	if p.doc != nil {
		p.doc.stmts = append(p.doc.stmts, stmt{sec: len(p.doc.secs) - 1, key: k, valStart: vs, valEnd: p.i})
	}
}

// keyed parses the value of a key; each extra part of a dotted key is one
// level of nesting.
func (p *parser) keyed(k []string, off int) *Value {
	extra := len(k) - 1
	if p.depth+extra > MaxDepth {
		p.fail(off, "values are nested more than %d levels deep", MaxDepth)
	}
	p.depth += extra
	v := p.value()
	p.depth -= extra
	return v
}

func (p *parser) newTable(off int, flags uint8) *Value {
	v := &Value{Kind: Table, flags: flags, section: p.section}
	p.note(v, off)
	return v
}

// assign stores val under a possibly dotted key of tbl. Intermediate
// tables may be new, created by dotted keys of the same section, or
// implicit super-tables of a header; the latter become dotted-defined.
func (p *parser) assign(tbl *Value, key []string, val *Value, off int) {
	t := tbl
	for _, k := range key[:len(key)-1] {
		c := t.Get(k)
		switch {
		case c == nil:
			c = p.newTable(off, flagDotted)
			t.add(k, c)
		case c.Kind != Table:
			p.fail(off, "key %q is already defined as a %s", k, c.Kind)
		case c.flags&flagFrozen != 0:
			p.fail(off, "inline table %q cannot be extended", k)
		case c.flags&flagImplicit != 0:
			c.flags, c.section = flagDotted, p.section
		case c.flags&flagDotted == 0 || c.section != p.section:
			p.fail(off, "table %q is already defined and cannot be extended with dotted keys", k)
		}
		t = c
	}
	last := key[len(key)-1]
	if t.find(last) >= 0 {
		p.fail(off, "key %q is defined twice", last)
	}
	t.add(last, val)
}

func (p *parser) header() {
	start := p.i
	aot := strings.HasPrefix(p.s[p.i:], "[[")
	p.i++
	if aot {
		p.i++
	}
	p.skipWS()
	key := p.key()
	if aot && !strings.HasPrefix(p.s[p.i:], "]]") || p.peek() != ']' {
		p.fail(p.i, "expected the end of the table header")
	}
	p.i++
	if aot {
		p.i++
	}
	p.section = p.nextSec
	p.nextSec++
	t, via := p.root, false
	for _, k := range key[:len(key)-1] {
		c := t.Get(k)
		switch {
		case c == nil:
			c = p.newTable(start, flagImplicit)
			t.add(k, c)
		case c.Kind == Array && c.flags&flagAoT != 0:
			c, via = c.Elems[len(c.Elems)-1], true
		case c.Kind != Table:
			p.fail(start, "key %q is already defined as a %s", k, c.Kind)
		case c.flags&flagFrozen != 0:
			p.fail(start, "inline table %q cannot be extended", k)
		}
		t = c
	}
	last := key[len(key)-1]
	c := t.Get(last)
	var nt *Value
	switch {
	case aot && c == nil:
		nt = p.newTable(start, flagExplicit)
		arr := &Value{Kind: Array, Elems: []*Value{nt}, flags: flagAoT}
		p.note(arr, start)
		t.add(last, arr)
	case aot && c.Kind == Array && c.flags&flagAoT != 0:
		nt = p.newTable(start, flagExplicit)
		c.Elems = append(c.Elems, nt)
	case aot:
		p.fail(start, "key %q is already defined and is not an array of tables", last)
	case c == nil:
		nt = p.newTable(start, flagExplicit)
		t.add(last, nt)
	case c.Kind == Table && c.flags == flagImplicit:
		c.flags, nt = flagExplicit, c
	case c.Kind == Table:
		p.fail(start, "table %q is defined twice", last)
	default:
		p.fail(start, "key %q is already defined as a %s", last, c.Kind)
	}
	p.cur = nt
	if p.doc != nil {
		p.doc.secs = append(p.doc.secs, section{path: key, viaAoT: via || aot, lastStmt: -1})
	}
}

func (p *parser) value() *Value {
	v := &Value{}
	p.note(v, p.i)
	rest := p.s[p.i:]
	switch c := p.peek(); {
	case p.eof():
		p.fail(p.i, "expected a value")
	case c == '"':
		v.Kind = String
		if strings.HasPrefix(rest, `"""`) {
			p.i += 3
			v.Str = p.multiline('"')
		} else {
			p.i++
			v.Str = p.basic()
		}
	case c == '\'':
		v.Kind = String
		if strings.HasPrefix(rest, `'''`) {
			p.i += 3
			v.Str = p.multiline('\'')
		} else {
			p.i++
			v.Str = p.literal()
		}
	case c == '[':
		p.array(v)
	case c == '{':
		p.inline(v)
	case strings.HasPrefix(rest, "true"):
		v.Kind, v.Bool = Bool, true
		p.i += 4
	case strings.HasPrefix(rest, "false"):
		v.Kind = Bool
		p.i += 5
	default:
		p.scalar(v)
	}
	return v
}

func isTok(c byte) bool {
	return isBare(c) || c == '+' || c == ':' || c == '.'
}

func (p *parser) scalar(v *Value) {
	st := p.i
	scan := func() {
		for p.i < len(p.s) && isTok(p.s[p.i]) {
			p.i++
		}
	}
	scan()
	// "1979-05-27 07:32:00": a space may separate the date from the time.
	if p.i-st == 10 && dateShape(p.s[st:p.i]) && p.i+3 < len(p.s) && p.s[p.i] == ' ' &&
		isDigit(p.s[p.i+1]) && isDigit(p.s[p.i+2]) && p.s[p.i+3] == ':' {
		p.i++
		scan()
	}
	tok := p.s[st:p.i]
	var msg string
	if dateShape(tok) || timeShape(tok) {
		v.Time, msg = parseDatetime(tok)
		v.Kind = v.Time.Kind
	} else {
		v.Kind, v.Int, v.Float, msg = parseNumber(tok)
	}
	if msg != "" {
		p.fail(st, "%s", msg)
	}
	v.Raw = tok
}

func (p *parser) enter(off int) {
	if p.depth == MaxDepth {
		p.fail(off, "values are nested more than %d levels deep", MaxDepth)
	}
	p.depth++
}

func (p *parser) array(v *Value) {
	st := p.i
	p.enter(st)
	p.i++
	v.Kind, v.Elems = Array, []*Value{}
	for {
		p.skipTrivia()
		if p.eof() {
			p.fail(st, "unterminated array")
		}
		if p.peek() != ']' {
			v.Elems = append(v.Elems, p.value())
			p.skipTrivia()
			if p.peek() == ',' {
				p.i++
				continue
			}
		}
		if p.peek() != ']' {
			p.fail(p.i, "expected ',' or ']' in the array")
		}
		p.i++
		p.depth--
		return
	}
}

func (p *parser) inline(v *Value) {
	st := p.i
	p.enter(st)
	p.i++
	v.Kind, v.flags = Table, flagFrozen
	saved := p.section
	p.section = p.nextSec
	p.nextSec++
	p.skipWS()
	for p.peek() != '}' || v.Len() > 0 {
		ks := p.i
		k := p.key()
		if p.peek() != '=' {
			p.fail(p.i, "expected '=' after the key")
		}
		p.i++
		p.skipWS()
		val := p.keyed(k, ks)
		p.assign(v, k, val, ks)
		p.skipWS()
		if p.peek() == ',' {
			p.i++
			p.skipWS()
			continue
		}
		if p.peek() != '}' {
			if p.eof() {
				p.fail(st, "unterminated inline table")
			}
			p.fail(p.i, "expected ',' or '}' in the inline table")
		}
		break
	}
	p.i++
	p.section = saved
	p.depth--
}
