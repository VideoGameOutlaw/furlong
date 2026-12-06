package furlong

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Encode writes a tree as TOML. The output is deterministic: keys keep
// their insertion order, plain values come before sub-tables, non-empty
// arrays that hold only tables become [[arrays of tables]], and every
// other array or nested table is written inline. Integer, float and
// datetime spellings from Raw are reused while they still match the value.
func Encode(root *Value) ([]byte, error) {
	if root == nil || root.Kind != Table {
		return nil, errors.New("toml: the document root must be a table")
	}
	e := &encoder{}
	if err := e.table(nil, root); err != nil {
		return nil, err
	}
	return []byte(e.b.String()), nil
}

type encoder struct{ b strings.Builder }

func isAoT(v *Value) bool {
	if v.Kind != Array || len(v.Elems) == 0 {
		return false
	}
	for _, e := range v.Elems {
		if e == nil || e.Kind != Table {
			return false
		}
	}
	return true
}

func (e *encoder) table(path []string, t *Value) error {
	var later []entry
	for _, ent := range t.entries() {
		k, c := ent.key, ent.val
		if c == nil {
			return fmt.Errorf("toml: key %q has a nil value", k)
		}
		if c.Kind == Table || isAoT(c) {
			later = append(later, ent)
			continue
		}
		e.b.WriteString(encodeKey(k) + " = ")
		if err := e.inline(c, 0); err != nil {
			return err
		}
		e.b.WriteByte('\n')
	}
	for _, ent := range later {
		k, c := ent.key, ent.val
		sub := append(path[:len(path):len(path)], encodeKey(k))
		elems, open, shut := []*Value{c}, "[", "]"
		if c.Kind == Array {
			elems, open, shut = c.Elems, "[[", "]]"
		}
		for _, el := range elems {
			// A table that only holds sub-tables needs no header of its own.
			plain := el.Len() == 0 || c.Kind == Array
			for _, ce := range el.entries() {
				if g := ce.val; g != nil && g.Kind != Table && !isAoT(g) {
					plain = true
				}
			}
			if plain {
				if e.b.Len() > 0 {
					e.b.WriteByte('\n')
				}
				e.b.WriteString(open + strings.Join(sub, ".") + shut + "\n")
			}
			if err := e.table(sub, el); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *encoder) inline(v *Value, depth int) error {
	if v == nil {
		return errors.New("toml: nil value")
	}
	if depth > 2*MaxDepth {
		return errors.New("toml: value is nested too deeply to encode")
	}
	switch v.Kind {
	case String:
		if !utf8.ValidString(v.Str) {
			return errors.New("toml: string is not valid UTF-8")
		}
		e.b.WriteString(encodeString(v.Str))
	case Integer:
		if k, i, _, msg := parseNumber(v.Raw); msg == "" && k == Integer && i == v.Int {
			e.b.WriteString(v.Raw)
		} else {
			e.b.WriteString(strconv.FormatInt(v.Int, 10))
		}
	case Float:
		e.b.WriteString(encodeFloat(v))
	case Bool:
		e.b.WriteString(strconv.FormatBool(v.Bool))
	case OffsetDateTime, LocalDateTime, LocalDate, LocalTime:
		if d, msg := parseDatetime(v.Raw); msg == "" && d == v.Time && v.Raw != "" {
			e.b.WriteString(v.Raw)
			break
		}
		s := v.Time.String()
		if d, msg := parseDatetime(s); msg != "" || d != v.Time || d.Kind != v.Kind {
			return fmt.Errorf("toml: invalid %s value %q", v.Kind, s)
		}
		e.b.WriteString(s)
	case Array:
		e.b.WriteByte('[')
		for i, el := range v.Elems {
			if i > 0 {
				e.b.WriteString(", ")
			}
			if err := e.inline(el, depth+1); err != nil {
				return err
			}
		}
		e.b.WriteByte(']')
	case Table:
		e.b.WriteByte('{')
		for i, ent := range v.entries() {
			if i > 0 {
				e.b.WriteString(", ")
			}
			e.b.WriteString(encodeKey(ent.key) + " = ")
			if err := e.inline(ent.val, depth+1); err != nil {
				return err
			}
		}
		e.b.WriteByte('}')
	default:
		return fmt.Errorf("toml: value has invalid kind %d", v.Kind)
	}
	return nil
}

func encodeFloat(v *Value) string {
	f := v.Float
	if k, _, g, msg := parseNumber(v.Raw); msg == "" && k == Float &&
		(math.Float64bits(g) == math.Float64bits(f) || math.IsNaN(g) && math.IsNaN(f)) {
		return v.Raw
	}
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

func encodeKey(k string) string {
	bare := k != ""
	for i := 0; i < len(k); i++ {
		bare = bare && isBare(k[i])
	}
	if bare {
		return k
	}
	return encodeString(k)
}

func encodeString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// TaggedJSON renders the tree in the tagged JSON form used by toml-test:
// tables are objects, arrays are arrays, and every scalar is an object
// {"type": T, "value": "text"}. Keys are sorted. A non-empty indent
// pretty-prints.
func (v *Value) TaggedJSON(indent string) []byte {
	var b strings.Builder
	v.tagged(&b, indent, "\n")
	return []byte(b.String())
}

func jsonString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f || r == 0x2028 || r == 0x2029:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

func (v *Value) tagged(b *strings.Builder, indent, nl string) {
	sep := func(i, n int, in string) {
		if i > 0 {
			b.WriteByte(',')
		}
		if indent != "" && n > 0 {
			b.WriteString(in)
		}
	}
	var text string
	switch v.Kind {
	case Table:
		keys := sortedKeys(v)
		b.WriteByte('{')
		for i, k := range keys {
			sep(i, 1, nl+indent)
			jsonString(b, k)
			b.WriteByte(':')
			if indent != "" {
				b.WriteByte(' ')
			}
			v.Get(k).tagged(b, indent, nl+indent)
		}
		sep(0, len(keys), nl)
		b.WriteByte('}')
		return
	case Array:
		b.WriteByte('[')
		for i, el := range v.Elems {
			sep(i, 1, nl+indent)
			el.tagged(b, indent, nl+indent)
		}
		sep(0, len(v.Elems), nl)
		b.WriteByte(']')
		return
	case String:
		text = v.Str
	case Integer:
		text = strconv.FormatInt(v.Int, 10)
	case Float:
		text = encodeFloat(&Value{Float: v.Float})
	case Bool:
		text = strconv.FormatBool(v.Bool)
	default:
		text = v.Time.String()
	}
	b.WriteString(`{"type":`)
	if indent != "" {
		b.WriteByte(' ')
	}
	jsonString(b, v.Kind.String())
	b.WriteString(`,`)
	if indent != "" {
		b.WriteByte(' ')
	}
	b.WriteString(`"value":`)
	if indent != "" {
		b.WriteByte(' ')
	}
	jsonString(b, text)
	b.WriteByte('}')
}
