package furlong

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Document is a parsed TOML file that can be edited in place. Set and
// Delete splice the original bytes, so comments, spacing, key order and
// number spellings outside the touched statement survive unchanged.
type Document struct {
	src   []byte
	root  *Value
	stmts []stmt
	secs  []section
	lim   Limits
}

// stmt is one top-level "key = value" line (possibly spanning lines).
// Its full path is the path of its section followed by key; storing the
// two halves apart keeps a statement's cost independent of header length.
type stmt struct {
	sec                int
	key                []string
	valStart, valEnd   int
	lineStart, lineEnd int
}

// section is the root or one [header] with the statements below it.
type section struct {
	path     []string
	viaAoT   bool // the header is, or passes through, an array of tables
	start    int  // start of the header line
	lastEnd  int  // end of the header line or of the last statement
	lastStmt int  // index of the last statement, or -1
}

// under reports whether the statement's path starts with prefix, and with
// exact set, whether it equals prefix.
func (d *Document) under(st *stmt, prefix []string, exact bool) bool {
	a, b := d.secs[st.sec].path, st.key
	if len(prefix) > len(a)+len(b) || exact && len(prefix) != len(a)+len(b) {
		return false
	}
	return hasPrefix(a, prefix[:min(len(a), len(prefix))]) && (len(prefix) <= len(a) || hasPrefix(b, prefix[len(a):]))
}

// ErrUnsupportedEdit is returned when an edit cannot be expressed as a
// splice that yields exactly the intended document, for example a key
// inside an inline table or inside an array of tables.
var ErrUnsupportedEdit = errors.New("toml: edit is not supported for this key")

// ErrNoKey is returned by Delete when the key does not exist.
var ErrNoKey = errors.New("toml: key not found")

// ParseDocument parses data for editing, within the default limits.
func ParseDocument(data []byte) (*Document, error) { return ParseDocumentWithLimits(data, Limits{}) }

// ParseDocumentWithLimits is ParseDocument with explicit limits, which
// also apply to the text after every later edit.
func ParseDocumentWithLimits(data []byte, lim Limits) (*Document, error) {
	if err := lim.check(len(data)); err != nil {
		return nil, err
	}
	d := &Document{src: append([]byte(nil), data...), secs: []section{{lastStmt: -1}}, lim: lim}
	root, err := parse(string(d.src), d, lim)
	if err != nil {
		return nil, err
	}
	d.root = root
	return d, nil
}

// Bytes returns the current text of the document.
func (d *Document) Bytes() []byte { return append([]byte(nil), d.src...) }

// Root returns the decoded tree of the current text. Do not modify it.
func (d *Document) Root() *Value { return d.root }

func (d *Document) record(header bool, start, end int) {
	for start > 0 && d.src[start-1] != '\n' {
		start--
	}
	sec := &d.secs[len(d.secs)-1]
	if header {
		sec.start = start
	} else {
		st := &d.stmts[len(d.stmts)-1]
		st.lineStart, st.lineEnd = start, end
		sec.lastStmt = len(d.stmts) - 1
	}
	sec.lastEnd = end
}

func parsePath(key string) ([]string, error) {
	p := &parser{s: key}
	var path []string
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("toml: invalid key %q", key)
			}
		}()
		p.skipWS()
		path = p.key()
		return nil
	}()
	if err == nil && !p.eof() {
		err = fmt.Errorf("toml: invalid key %q", key)
	}
	return path, err
}

func hasPrefix(path, prefix []string) bool {
	if len(prefix) > len(path) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func dotted(path []string) string {
	parts := make([]string, len(path))
	for i, k := range path {
		parts[i] = encodeKey(k)
	}
	return strings.Join(parts, ".")
}

// try reparses a candidate text and adopts it if it decodes to want.
func (d *Document) try(text []byte, want ...*Value) bool {
	nd, err := ParseDocumentWithLimits(text, d.lim)
	if err != nil {
		return false
	}
	for _, w := range want {
		if nd.root.Equal(w) {
			*d = *nd
			return true
		}
	}
	return false
}

// newlineAt picks the line ending for text inserted at pos: the ending of
// the line just before it, or else the first line ending of the file.
func (d *Document) newlineAt(pos int) string {
	i := pos - 1
	if i < 0 || d.src[i] != '\n' {
		i = bytes.IndexByte(d.src, '\n')
	}
	if i > 0 && d.src[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

func splice(src []byte, at, end int, text string) []byte {
	out := make([]byte, 0, len(src)+len(text))
	out = append(out, src[:at]...)
	out = append(out, text...)
	return append(out, src[end:]...)
}

// Set assigns a value to a key given in TOML dotted-key syntax, such as
// `server.port` or `owner."full name"`. An existing value is replaced in
// place; a new key of an existing table is added after that table's last
// statement, and a key of a new table gets a [table] at the end of the file. The value may
// be anything Marshal accepts, or a *Value; it is written inline.
//
// Every edit is verified: the candidate text is reparsed and must decode
// to the old tree with exactly this key changed, otherwise the document is
// left untouched and ErrUnsupportedEdit is returned.
func (d *Document) Set(key string, value any) error {
	path, err := parsePath(key)
	if err != nil {
		return err
	}
	val, err := ToValue(value)
	if err != nil {
		return err
	}
	var e encoder
	if err := e.inline(val, 0); err != nil {
		return err
	}
	text := e.b.String()
	want := d.root.Clone()
	t := want
	for _, k := range path[:len(path)-1] {
		c := t.Get(k)
		if c == nil {
			c = NewTable()
			t.Set(k, c)
		} else if c.Kind != Table {
			return fmt.Errorf("%w: %q is not a table", ErrUnsupportedEdit, k)
		}
		t = c
	}
	t.Set(path[len(path)-1], val.Clone())

	for i := range d.stmts {
		if st := &d.stmts[i]; !d.secs[st.sec].viaAoT && d.under(st, path, true) {
			if d.try(splice(d.src, st.valStart, st.valEnd, text), want) {
				return nil
			}
			break
		}
	}
	parent := path[:len(path)-1]
	inSection := func() bool {
		for i := len(d.secs) - 1; i >= 0; i-- {
			sec := d.secs[i]
			if sec.viaAoT || !hasPrefix(parent, sec.path) {
				continue
			}
			nl := d.newlineAt(sec.lastEnd)
			line := dotted(path[len(sec.path):]) + " = " + text + nl
			if sec.lastStmt >= 0 { // copy the indentation of the last statement
				st := d.stmts[sec.lastStmt]
				rest := d.src[st.lineStart:st.valStart]
				line = string(rest[:len(rest)-len(bytes.TrimLeft(rest, " \t"))]) + line
			}
			if sec.lastEnd > 0 && d.src[sec.lastEnd-1] != '\n' {
				line = nl + line
			}
			if d.try(splice(d.src, sec.lastEnd, sec.lastEnd, line), want) {
				return true
			}
		}
		return false
	}
	newTable := func() bool {
		if len(parent) == 0 {
			return false
		}
		nl := d.newlineAt(len(d.src))
		add := "[" + dotted(parent) + "]" + nl + encodeKey(path[len(path)-1]) + " = " + text + nl
		if n := len(d.src); n > 0 && d.src[n-1] != '\n' {
			add = nl + nl + add
		} else if n > 0 {
			add = nl + add
		}
		return d.try(splice(d.src, len(d.src), len(d.src), add), want)
	}
	// A table that already exists is extended where it lives; a new table
	// gets its own header, with a dotted key as the fallback.
	if d.root.Lookup(parent...) != nil {
		if inSection() || newTable() {
			return nil
		}
	} else if newTable() || inSection() {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrUnsupportedEdit, key)
}

// Delete removes a key given in TOML dotted-key syntax. Deleting a value
// removes its whole statement (including a comment on the same line);
// deleting a table removes its header, the statements below it, and all
// of its sub-tables. Parent tables that existed only because of the
// deleted key disappear with it. The edit is verified like Set.
func (d *Document) Delete(key string) error {
	path, err := parsePath(key)
	if err != nil {
		return err
	}
	want := d.root.Clone()
	chain := []*Value{want}
	for _, k := range path[:len(path)-1] {
		c := chain[len(chain)-1].Get(k)
		if c == nil || c.Kind != Table {
			return ErrNoKey
		}
		chain = append(chain, c)
	}
	if !chain[len(chain)-1].Delete(path[len(path)-1]) {
		return ErrNoKey
	}
	// Second acceptable outcome: emptied parents are gone too.
	pruned := want.Clone()
	pc := []*Value{pruned}
	for _, k := range path[:len(path)-1] {
		pc = append(pc, pc[len(pc)-1].Get(k))
	}
	for i := len(pc) - 1; i > 0 && pc[i].Len() == 0; i-- {
		pc[i-1].Delete(path[i-1])
	}

	var cuts [][2]int
	for i := range d.stmts {
		if st := &d.stmts[i]; d.under(st, path, false) {
			cuts = append(cuts, [2]int{st.lineStart, st.lineEnd})
		}
	}
	for _, sec := range d.secs[1:] {
		if hasPrefix(sec.path, path) {
			cuts = append(cuts, [2]int{sec.start, sec.lastEnd})
		}
	}
	sort.Slice(cuts, func(a, b int) bool { return cuts[a][0] < cuts[b][0] })
	var out []byte
	pos := 0
	for _, c := range cuts {
		if c[0] > pos {
			out = append(out, d.src[pos:c[0]]...)
		}
		if c[1] > pos {
			pos = c[1]
		}
	}
	out = append(out, d.src[pos:]...)
	if len(cuts) > 0 && d.try(out, want, pruned) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrUnsupportedEdit, key)
}
