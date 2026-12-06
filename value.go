// Package furlong is a TOML 1.0 decoder, encoder and format-preserving
// editor that uses only the Go standard library.
package furlong

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Kind identifies the TOML type of a Value.
type Kind uint8

// The ten TOML value kinds. The four datetime kinds stay distinct.
const (
	String Kind = iota + 1
	Integer
	Float
	Bool
	OffsetDateTime
	LocalDateTime
	LocalDate
	LocalTime
	Array
	Table
)

var kindNames = [...]string{"invalid", "string", "integer", "float", "bool",
	"datetime", "datetime-local", "date-local", "time-local", "array", "table"}

// String returns the toml-test type name of the kind.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "invalid"
}

// Datetime holds any of the four TOML datetime kinds. Fields that the kind
// does not carry are zero. Offset is minutes east of UTC. The fields are
// small integers so that a Value stays compact; convert with int(d.Year).
type Datetime struct {
	Kind                 Kind
	Month, Day           int8
	Hour, Minute, Second int8
	Year                 int16
	Offset               int16
	Nanosecond           int32
}

// String formats the datetime canonically: 'T' separator, fraction without
// trailing zeros, and "Z" for a zero offset.
func (d Datetime) String() string {
	var b strings.Builder
	if d.Kind != LocalTime {
		fmt.Fprintf(&b, "%04d-%02d-%02d", d.Year, d.Month, d.Day)
	}
	if d.Kind == LocalDate {
		return b.String()
	}
	if d.Kind != LocalTime {
		b.WriteByte('T')
	}
	fmt.Fprintf(&b, "%02d:%02d:%02d", d.Hour, d.Minute, d.Second)
	if d.Nanosecond != 0 {
		b.WriteString(strings.TrimRight(fmt.Sprintf(".%09d", d.Nanosecond), "0"))
	}
	if d.Kind == OffsetDateTime {
		if d.Offset == 0 {
			b.WriteByte('Z')
		} else {
			o, sign := d.Offset, byte('+')
			if o < 0 {
				o, sign = -o, '-'
			}
			fmt.Fprintf(&b, "%c%02d:%02d", sign, o/60, o%60)
		}
	}
	return b.String()
}

// Time converts an offset datetime to a time.Time. Local kinds are
// interpreted in UTC.
func (d Datetime) Time() time.Time {
	loc := time.UTC
	if d.Offset != 0 {
		loc = time.FixedZone("", int(d.Offset)*60)
	}
	mo, da := d.Month, d.Day
	if d.Kind == LocalTime {
		mo, da = 1, 1
	}
	return time.Date(int(d.Year), time.Month(mo), int(da), int(d.Hour), int(d.Minute), int(d.Second), int(d.Nanosecond), loc)
}

const (
	flagImplicit = 1 << iota // table created as a super-table of a header
	flagExplicit             // table defined by its own header
	flagDotted               // table created by a dotted key
	flagFrozen               // inline table: closed for extension
	flagAoT                  // array created by [[header]]
)

// Value is one node of a decoded document. Kind selects which fields are
// meaningful. Raw keeps the source spelling of integers, floats and
// datetimes (for example "0xDEAD_BEEF" or "1e6"); the encoder reuses it
// when it still matches the value.
//
// A Value is 112 bytes on 64-bit platforms. The field order and the narrow
// integer types are deliberate: every scalar of a document is one Value.
type Value struct {
	Kind    Kind
	Bool    bool
	flags   uint8
	section int32

	// Line and Col give the 1-based position of the value in the source
	// (0 for values built in code). Col counts Unicode characters.
	Line, Col int32

	Int   int64
	Float float64
	Str   string
	Raw   string
	Time  Datetime
	Elems []*Value // Array elements

	tab *table
}

type entry struct {
	key string
	val *Value
}

// table holds the children of a Table in insertion order. Small tables
// are searched linearly; idx is built once a table outgrows indexAt keys.
type table struct {
	ents []entry
	idx  map[string]int32
}

const indexAt = 8

func (v *Value) entries() []entry {
	if v.tab == nil {
		return nil
	}
	return v.tab.ents
}

func (v *Value) find(key string) int {
	t := v.tab
	if t == nil {
		return -1
	}
	if t.idx != nil {
		if i, ok := t.idx[key]; ok {
			return int(i)
		}
		return -1
	}
	for i := range t.ents {
		if t.ents[i].key == key {
			return i
		}
	}
	return -1
}

// add appends a key that is known to be absent.
func (v *Value) add(key string, c *Value) {
	if v.tab == nil {
		v.tab = &table{}
	}
	t := v.tab
	t.ents = append(t.ents, entry{key, c})
	if t.idx != nil {
		t.idx[key] = int32(len(t.ents) - 1)
	} else if len(t.ents) > indexAt {
		t.idx = make(map[string]int32, 2*len(t.ents))
		for i, e := range t.ents {
			t.idx[e.key] = int32(i)
		}
	}
}

// NewTable returns an empty table.
func NewTable() *Value { return &Value{Kind: Table} }

// NewString returns a string value.
func NewString(s string) *Value { return &Value{Kind: String, Str: s} }

// NewInt returns an integer value.
func NewInt(i int64) *Value { return &Value{Kind: Integer, Int: i} }

// NewFloat returns a float value.
func NewFloat(f float64) *Value { return &Value{Kind: Float, Float: f} }

// NewBool returns a boolean value.
func NewBool(b bool) *Value { return &Value{Kind: Bool, Bool: b} }

// NewArray returns an array holding elems.
func NewArray(elems ...*Value) *Value { return &Value{Kind: Array, Elems: elems} }

// NewDatetime returns a datetime value of the kind stored in d.
func NewDatetime(d Datetime) *Value { return &Value{Kind: d.Kind, Time: d} }

// Keys returns the keys of a table in insertion order, as a new slice.
func (v *Value) Keys() []string {
	ents := v.entries()
	keys := make([]string, len(ents))
	for i, e := range ents {
		keys[i] = e.key
	}
	return keys
}

// Len returns the number of keys of a table or elements of an array.
func (v *Value) Len() int {
	if v.Kind == Array {
		return len(v.Elems)
	}
	return len(v.entries())
}

// Get returns the child of a table, or nil.
func (v *Value) Get(key string) *Value {
	if v == nil || v.Kind != Table {
		return nil
	}
	if i := v.find(key); i >= 0 {
		return v.tab.ents[i].val
	}
	return nil
}

// Lookup follows a path of keys through nested tables.
func (v *Value) Lookup(path ...string) *Value {
	for _, k := range path {
		v = v.Get(k)
	}
	return v
}

// Set inserts or replaces a key of a table.
func (v *Value) Set(key string, c *Value) {
	if i := v.find(key); i >= 0 {
		v.tab.ents[i].val = c
		return
	}
	v.add(key, c)
}

// Delete removes a key of a table and reports whether it was present.
func (v *Value) Delete(key string) bool {
	i := v.find(key)
	if i < 0 {
		return false
	}
	t := v.tab
	t.ents = append(t.ents[:i], t.ents[i+1:]...)
	t.ents[:len(t.ents)+1][len(t.ents)] = entry{}
	if t.idx != nil {
		delete(t.idx, key)
		for j := i; j < len(t.ents); j++ {
			t.idx[t.ents[j].key] = int32(j)
		}
	}
	return true
}

// Clone returns a deep copy.
func (v *Value) Clone() *Value {
	c := *v
	c.flags, c.section, c.tab = 0, 0, nil
	if v.Kind == Array {
		c.Elems = make([]*Value, len(v.Elems))
		for i, e := range v.Elems {
			c.Elems[i] = e.Clone()
		}
	}
	if ents := v.entries(); len(ents) > 0 {
		c.tab = &table{ents: make([]entry, len(ents))}
		for i, e := range ents {
			c.tab.ents[i] = entry{e.key, e.val.Clone()}
		}
		if v.tab.idx != nil {
			c.tab.idx = make(map[string]int32, len(v.tab.idx))
			for k, i := range v.tab.idx {
				c.tab.idx[k] = i
			}
		}
	}
	return &c
}

// Equal reports whether two trees hold the same data. Table key order,
// source spelling and positions are ignored; NaN equals NaN and floats are
// otherwise compared bit for bit.
func (v *Value) Equal(o *Value) bool {
	if v == nil || o == nil || v.Kind != o.Kind {
		return v == o
	}
	switch v.Kind {
	case String:
		return v.Str == o.Str
	case Integer:
		return v.Int == o.Int
	case Float:
		if math.IsNaN(v.Float) || math.IsNaN(o.Float) {
			return math.IsNaN(v.Float) && math.IsNaN(o.Float)
		}
		return math.Float64bits(v.Float) == math.Float64bits(o.Float)
	case Bool:
		return v.Bool == o.Bool
	case Array:
		if len(v.Elems) != len(o.Elems) {
			return false
		}
		for i := range v.Elems {
			if !v.Elems[i].Equal(o.Elems[i]) {
				return false
			}
		}
		return true
	case Table:
		if v.Len() != o.Len() {
			return false
		}
		for _, e := range v.entries() {
			if !e.val.Equal(o.Get(e.key)) {
				return false
			}
		}
		return true
	}
	return v.Time == o.Time
}

// Interface converts the tree to plain Go values: map[string]any, []any,
// string, int64, float64, bool, time.Time for offset datetimes and Datetime
// for the three local kinds.
func (v *Value) Interface() any {
	switch v.Kind {
	case String:
		return v.Str
	case Integer:
		return v.Int
	case Float:
		return v.Float
	case Bool:
		return v.Bool
	case OffsetDateTime:
		return v.Time.Time()
	case Array:
		a := make([]any, len(v.Elems))
		for i, e := range v.Elems {
			a[i] = e.Interface()
		}
		return a
	case Table:
		m := make(map[string]any, v.Len())
		for _, e := range v.entries() {
			m[e.key] = e.val.Interface()
		}
		return m
	}
	return v.Time
}
