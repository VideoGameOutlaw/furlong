package furlong

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestLimits(t *testing.T) {
	if _, err := DecodeWithLimits([]byte("a = 1\nb = 2\n"), Limits{MaxBytes: 8}); err == nil ||
		!strings.Contains(err.Error(), "document is 12 bytes, over the limit of 8") {
		t.Errorf("MaxBytes: %v", err)
	}
	// "a = [1, 2]" is three values: the array and two integers.
	if _, err := DecodeWithLimits([]byte("a = [1, 2]"), Limits{MaxValues: 3}); err != nil {
		t.Errorf("three values within a limit of three: %v", err)
	}
	_, err := DecodeWithLimits([]byte("a = [1, 2]\nb = 3"), Limits{MaxValues: 3})
	var pe *ParseError
	if !errors.As(err, &pe) || pe.Line != 2 || pe.Col != 5 || !strings.Contains(pe.Msg, "more than 3 values") {
		t.Errorf("MaxValues: %v", err)
	}
	// Implicit tables count: [a.b.c] makes three tables.
	if _, err := DecodeWithLimits([]byte("[a.b.c]"), Limits{MaxValues: 2}); err == nil {
		t.Error("[a.b.c] passed a limit of two values")
	}
	if _, err := ParseDocumentWithLimits([]byte("a = 1\n"), Limits{MaxBytes: 3}); err == nil {
		t.Error("ParseDocumentWithLimits ignored MaxBytes")
	}
	// The limits of a Document also hold for its edits.
	doc, err := ParseDocumentWithLimits([]byte("a = 1\n"), Limits{MaxValues: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Set("b", 2); err != nil {
		t.Errorf("second value: %v", err)
	}
	if err := doc.Set("c", 3); !errors.Is(err, ErrUnsupportedEdit) || string(doc.Bytes()) != "a = 1\nb = 2\n" {
		t.Errorf("third value: %v, %q", err, doc.Bytes())
	}
	// Default limit: just over DefaultMaxValues two-byte values.
	big := "a=[" + strings.Repeat("0,", DefaultMaxValues) + "]"
	if _, err := Decode([]byte(big)); err == nil || !strings.Contains(err.Error(), "more than 1048576 values") {
		t.Errorf("default MaxValues: %v", err)
	}
}

// Dotted keys count toward the nesting depth, so inline tables cannot
// multiply MaxDepth by the length of their keys.
func TestDottedDepth(t *testing.T) {
	key := strings.TrimSuffix(strings.Repeat("a.", MaxDepth), ".")
	if _, err := Decode([]byte(key + " = 1")); err != nil {
		t.Errorf("%d-part key: %v", MaxDepth, err)
	}
	if _, err := Decode([]byte(key + " = [1]")); err != nil {
		t.Errorf("%d-part key holding an array: %v", MaxDepth, err)
	}
	if _, err := Decode([]byte(key + " = [[1]]")); err == nil || !strings.Contains(err.Error(), "nested more than 500") {
		t.Errorf("%d-part key holding [[1]]: %v", MaxDepth, err)
	}
	if _, err := Decode([]byte("x = {" + key + " = {b.c = 1}}")); err == nil || !strings.Contains(err.Error(), "nested more than 500") {
		t.Errorf("dotted keys inside nested inline tables: %v", err)
	}
	if _, err := Decode([]byte("x = {a.b = {c.d = [{e.f = 1}]}}")); err != nil {
		t.Error(err)
	}
}

func retained(f func() any) (bytes uint64) {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	keep := f()
	runtime.GC()
	runtime.ReadMemStats(&b)
	runtime.KeepAlive(keep)
	if b.HeapAlloc < a.HeapAlloc {
		return 0
	}
	return b.HeapAlloc - a.HeapAlloc
}

// The node size is what multiplies hostile input, so it is pinned, and
// the worst shapes known are held to a retained-heap budget. The budgets
// are about 1.5 times what was measured.
func TestMemoryBudget(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 && unsafe.Sizeof(Value{}) != 112 {
		t.Errorf("Value is %d bytes, want 112", unsafe.Sizeof(Value{}))
	}
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("budgets are for 64-bit platforms")
	}
	var hdr, stm strings.Builder
	for i := 0; hdr.Len() < 1<<20; i++ {
		fmt.Fprintf(&hdr, "[k%d%s]\n", i, strings.Repeat(".a", 499))
	}
	fmt.Fprintf(&stm, "[k%s]\n", strings.Repeat(".a", 499))
	for i := 0; stm.Len() < 1<<20; i++ {
		fmt.Fprintf(&stm, "k%d=1\n", i)
	}
	var keys strings.Builder
	for i := 0; keys.Len() < 1<<20; i++ {
		fmt.Fprintf(&keys, "k%d=1\n", i)
	}
	lim := Limits{MaxValues: 1 << 30}
	cases := []struct {
		name, doc string
		doc2      bool
		budget    float64 // retained heap bytes per input byte
	}{
		{"long dotted headers", hdr.String(), false, 130},
		{"long dotted headers, Document", hdr.String(), true, 145},
		{"array of 0,", "a=[" + strings.Repeat("0,", 1<<19) + "]", false, 95},
		{"deep header then short statements, Document", stm.String(), true, 50},
		{"one table of short statements", keys.String(), false, 35},
	}
	for _, c := range cases {
		data := []byte(c.doc)
		got := retained(func() any {
			if c.doc2 {
				d, err := ParseDocumentWithLimits(data, lim)
				if err != nil {
					t.Fatal(err)
				}
				return d
			}
			v, err := DecodeWithLimits(data, lim)
			if err != nil {
				t.Fatal(err)
			}
			return v
		})
		per := float64(got) / float64(len(data))
		t.Logf("%s: %d bytes in, %.1f MiB retained, %.1f bytes per input byte", c.name, len(data), float64(got)/(1<<20), per)
		if per > c.budget {
			t.Errorf("%s: %.1f retained bytes per input byte, budget %.0f", c.name, per, c.budget)
		}
	}
}

// Large tables switch from a linear scan to an index; both sides of the
// switch and deletion from an indexed table must agree with a plain map.
func TestTableIndex(t *testing.T) {
	tbl, ref := NewTable(), map[string]int64{}
	var order []string
	for i := 0; i < 40; i++ {
		k := fmt.Sprint("k", i)
		tbl.Set(k, NewInt(int64(i)))
		ref[k] = int64(i)
		order = append(order, k)
		if i%3 == 2 {
			d := order[len(order)/2]
			if !tbl.Delete(d) || tbl.Delete(d) {
				t.Fatalf("Delete(%s) misreported", d)
			}
			delete(ref, d)
			order = append(order[:len(order)/2], order[len(order)/2+1:]...)
		}
		tbl.Set("k0", NewInt(-1))
		ref["k0"] = -1
		if i == 0 {
			continue
		}
		if got := strings.Join(tbl.Keys(), " "); got != strings.Join(order, " ") {
			t.Fatalf("after %d: keys %s, want %s", i, got, strings.Join(order, " "))
		}
		for k, want := range ref {
			if c := tbl.Get(k); c == nil || c.Int != want {
				t.Fatalf("after %d: Get(%s) = %v, want %d", i, k, c, want)
			}
		}
		if tbl.Len() != len(ref) || tbl.Get("absent") != nil || !tbl.Clone().Equal(tbl) {
			t.Fatalf("after %d: Len %d, want %d", i, tbl.Len(), len(ref))
		}
	}
}

func TestEditFormatting(t *testing.T) {
	const crlf = "a = 1\r\n[t] # hdr\r\nx = 1 # c\r\n"
	const nested = "[a]\n  x = 1\n\n  [a.b]\n    y = 2\n"
	const notes = "# top\n\n[t] # c\n# more\nx = 1\n# tail\n"
	const quoted = "\"a.b\" = 1\n'c d' = 2\n"
	const tricky = "x = \"a # not\" # yes\ny=[1, # one\n 2]# two\n"
	cases := []struct {
		doc, key string
		val      any // nil deletes
		want     string
	}{
		// CRLF files keep CRLF, including on new lines and new tables.
		{crlf, "t.y", 2, "a = 1\r\n[t] # hdr\r\nx = 1 # c\r\ny = 2\r\n"},
		{crlf, "t.x", 2, "a = 1\r\n[t] # hdr\r\nx = 2 # c\r\n"},
		{crlf, "t.x", nil, "a = 1\r\n[t] # hdr\r\n"},
		{crlf, "b", true, "a = 1\r\nb = true\r\n[t] # hdr\r\nx = 1 # c\r\n"},
		{crlf, "n.k", "v", crlf + "\r\n[n]\r\nk = \"v\"\r\n"},
		{crlf, "t", nil, "a = 1\r\n"},
		{strings.TrimSuffix(crlf, "\r\n"), "t.y", 2, crlf + "y = 2\r\n"},
		// A CRLF inside a multi-line string does not make an LF file CRLF.
		{"s = \"\"\"\nmulti\r\n\"\"\"\nb = 1\n", "c", 1, "s = \"\"\"\nmulti\r\n\"\"\"\nb = 1\nc = 1\n"},
		// No trailing newline, keys at the end of the file.
		{"a = 1", "b", 2, "a = 1\nb = 2\n"},
		{"a = 1", "a", 2, "a = 2"},
		{"a = 1", "a", nil, ""},
		{"a = 1 # c", "a", 2, "a = 2 # c"},
		{"a = 1 # c", "t.k", 2, "a = 1 # c\n\n[t]\nk = 2\n"},
		{"s = \"\"\"\nmulti\n\"\"\"", "c", 1, "s = \"\"\"\nmulti\n\"\"\"\nc = 1\n"},
		{"s = \"\"\"\nmulti\n\"\"\"", "s", nil, ""},
		// A header followed by a comment, with and without a newline.
		{"[t]", "t.x", 1, "[t]\nx = 1\n"},
		{"[t] # c", "t.x", 1, "[t] # c\nx = 1\n"},
		{"[t] # c\n# more\n\n[u]\n", "t.x", 1, "[t] # c\nx = 1\n# more\n\n[u]\n"},
		{notes, "t.y", 1, "# top\n\n[t] # c\n# more\nx = 1\ny = 1\n# tail\n"},
		{notes, "t.x", nil, "# top\n\n[t] # c\n# more\n# tail\n"},
		{notes, "t", nil, "# top\n\n# tail\n"},
		// Quoted keys.
		{quoted, `"a.b"`, 5, "\"a.b\" = 5\n'c d' = 2\n"},
		{quoted, `"c d"`, 5, "\"a.b\" = 1\n'c d' = 5\n"},
		{quoted, `'a.b'`, nil, "'c d' = 2\n"},
		{quoted, `"new\nline"`, "x\ny", quoted + "\"new\\nline\" = \"x\\ny\"\n"},
		{quoted, `"q\"uote".'it"s'`, 5, quoted + "\n[\"q\\\"uote\"]\n\"it\\\"s\" = 5\n"},
		{quoted, `""."".x`, 5, quoted + "\n[\"\".\"\"]\nx = 5\n"},
		// '#' inside a string, comments inside and after a replaced value.
		{tricky, "x", "b", "x = \"b\" # yes\ny=[1, # one\n 2]# two\n"},
		{tricky, "y", []int{3}, "x = \"a # not\" # yes\ny=[3]# two\n"},
		{tricky, "y", nil, "x = \"a # not\" # yes\n"},
		// Indentation of the neighbouring statement is copied.
		{nested, "a.z", 3, "[a]\n  x = 1\n  z = 3\n\n  [a.b]\n    y = 2\n"},
		{nested, "a.b.z", 3, nested + "    z = 3\n"},
		{nested, "a.b", nil, "[a]\n  x = 1\n\n"},
		{nested, "a.x", nil, "[a]\n\n  [a.b]\n    y = 2\n"},
		// Dotted keys and arrays of tables.
		{"a.b.c = 1\na.d = 2\n", "a.b.c", nil, "a.d = 2\n"},
		{"a.b.c = 1\na.d = 2\n", "a.b.e", 1, "a.b.c = 1\na.d = 2\na.b.e = 1\n"},
		{"[[r]]\nx=1\n[[r]]\nx=2\n[t]\n", "r", nil, "[t]\n"},
		{"[x.y]\nk = 1\n", "x.w.z", 1, "[x.y]\nk = 1\n\n[x.w]\nz = 1\n"},
	}
	for _, c := range cases {
		doc, err := ParseDocument([]byte(c.doc))
		if err != nil {
			t.Fatalf("%q: %v", c.doc, err)
		}
		before := doc.Root().Clone()
		verb := "Delete"
		if c.val == nil {
			err = doc.Delete(c.key)
		} else {
			verb, err = "Set", doc.Set(c.key, c.val)
		}
		if err != nil || string(doc.Bytes()) != c.want {
			t.Errorf("%s(%s) on %q:\n got %q, %v\nwant %q", verb, c.key, c.doc, doc.Bytes(), err, c.want)
			continue
		}
		// The text decodes to the tree the Document reports, and nothing
		// but the edited key differs from the tree before the edit.
		after, err := Decode(doc.Bytes())
		if err != nil || !after.Equal(doc.Root()) {
			t.Errorf("%s(%s) on %q: Root does not match the text (%v)", verb, c.key, c.doc, err)
		}
		path, _ := parsePath(c.key)
		for _, k := range before.Keys() {
			if k != path[0] && !before.Get(k).Equal(after.Get(k)) {
				t.Errorf("%s(%s) on %q changed the unrelated key %q", verb, c.key, c.doc, k)
			}
		}
	}
	// Refused edits leave the bytes alone.
	for _, c := range []struct{ doc, key string }{
		{"a.b.c = 1\n", "a"}, {"[[r]]\nx=1\n", "r.x"}, {"t = {a = 1}\n", "t.b"}, {"[t]\nx = 1\n", "t"},
	} {
		doc, _ := ParseDocument([]byte(c.doc))
		if err := doc.Set(c.key, 1); !errors.Is(err, ErrUnsupportedEdit) || string(doc.Bytes()) != c.doc {
			t.Errorf("Set(%s) on %q: %v, %q", c.key, c.doc, err, doc.Bytes())
		}
	}
}

type inner struct {
	ID   int
	Name string `toml:"name"`
}

type Outer struct {
	inner
	*Extra
	Name  string `toml:"name"` // shadows inner.Name
	Stamp time.Time
}

type Extra struct{ Note string }

func TestUnmarshalStrict(t *testing.T) {
	bad := []struct {
		doc  string
		dst  any
		want string
	}{
		{"V = 128", new(struct{ V int8 }), "128 overflows Go type int8 (V)"},
		{"V = -129", new(struct{ V int8 }), "overflows"},
		{"V = 32768", new(struct{ V int16 }), "overflows"},
		{"V = 0x8000_0000", new(struct{ V int32 }), "0x8000_0000 overflows Go type int32"},
		{"V = 256", new(struct{ V uint8 }), "overflows"},
		{"V = -1", new(struct{ V uint }), "-1 overflows Go type uint"},
		{"V = -1", new(struct{ V uint64 }), "overflows"},
		{"V = 65536", new(struct{ V *uint16 }), "overflows"},
		{"V = [1, 300]", new(struct{ V []uint8 }), "300 overflows Go type uint8 (V[1])"},
		{"[V]\nk = 70000", new(struct{ V map[string]int16 }), "overflows Go type int16 (V.k)"},
		{"V = 1.0", new(struct{ V int }), "cannot store float V into Go type int"},
		{"V = 1e3", new(struct{ V uint8 }), "cannot store float"},
		{"V = 9007199254740993", new(struct{ V float64 }), "not exactly representable in Go type float64"},
		{"V = 16777217", new(struct{ V float32 }), "not exactly representable in Go type float32"},
		{"V = 1e39", new(struct{ V float32 }), "1e39 overflows Go type float32"},
		{"V = 1979-05-27T07:32:00", new(struct{ V time.Time }), "cannot store datetime-local V into Go type time.Time"},
		{"V = 1979-05-27", new(struct{ V time.Time }), "cannot store date-local"},
		{"V = 07:32:00", new(struct{ V time.Time }), "cannot store time-local"},
		{"V = 1979-05-27", new(struct{ V string }), "cannot store date-local"},
		{"V = \"1979-05-27\"", new(struct{ V Datetime }), "cannot store string"},
		{"V = 1", new(struct{ V fmt.Stringer }), "cannot store integer V into Go type fmt.Stringer"},
		{"V = [1, 2]", new(struct{ V [3]int }), "array V has 2 elements, Go type [3]int needs 3"},
		{"V = 1", new(struct{ V bool }), "cannot store integer"},
		{"V = \"1\"", new(struct{ V int }), "cannot store string"},
		{"ID = 300", new(struct{ inner8 }), "300 overflows Go type int8 (ID)"},
	}
	for _, c := range bad {
		err := Unmarshal([]byte(c.doc), c.dst)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "line 1, column 5") && !strings.Contains(c.doc, "\n") && !strings.Contains(c.doc, "[1") && !strings.HasPrefix(c.doc, "ID") {
			t.Errorf("%q into %T: got %v, want an error containing %q", c.doc, c.dst, err, c.want)
		}
	}

	var ok struct {
		I8   int8
		U8   uint8
		U64  uint64
		F32  float32
		F64  float64
		FI   float64
		Any  any
		P    **int
		Tree *Value
		Raw  Value
		Skip int `toml:"-"`
		Dash int `toml:"-,"`
		Arr  [2]int16
		When Datetime
	}
	ok.Skip = 7
	doc := "I8 = -128\nU8 = 255\nU64 = 9223372036854775807\nF32 = 3.5\nF64 = 1e300\nFI = 9007199254740992\n" +
		"Any = [1, 2.5, {k = 1979-05-27}]\nP = 5\nTree = {a = [1]}\nRaw = 0x10\nSkip = 1\n\"-\" = 9\nArr = [-32768, 32767]\nWhen = 07:32:00.5\n"
	if err := Unmarshal([]byte(doc), &ok); err != nil {
		t.Fatal(err)
	}
	anyWant := fmt.Sprint([]any{int64(1), 2.5, map[string]any{"k": Datetime{Kind: LocalDate, Year: 1979, Month: 5, Day: 27}}})
	if ok.I8 != -128 || ok.U8 != 255 || ok.U64 != math.MaxInt64 || ok.F32 != 3.5 || ok.F64 != 1e300 || ok.FI != 1<<53 ||
		fmt.Sprint(ok.Any) != anyWant || **ok.P != 5 || ok.Tree.Lookup("a").Elems[0].Int != 1 || ok.Raw.Raw != "0x10" || ok.Raw.Int != 16 ||
		ok.Skip != 7 || ok.Dash != 9 || ok.Arr != [2]int16{-32768, 32767} ||
		ok.When != (Datetime{Kind: LocalTime, Hour: 7, Minute: 32, Nanosecond: 500000000}) {
		t.Errorf("got %+v (Any %v, want %v)", ok, ok.Any, anyWant)
	}
}

type inner8 struct{ ID int8 }

func TestEmbeddedStructs(t *testing.T) {
	var o Outer
	doc := "ID = 7\nname = \"outer\"\nStamp = 1979-05-27T07:32:00Z\n"
	if err := Unmarshal([]byte(doc), &o); err != nil {
		t.Fatal(err)
	}
	if o.ID != 7 || o.Name != "outer" || o.Extra != nil || o.Stamp.Unix() != 296638320 {
		t.Errorf("got %+v", o)
	}
	// An embedded pointer is allocated only when one of its keys is present.
	if err := Unmarshal([]byte("Note = \"n\""), &o); err != nil || o.Extra == nil || o.Note != "n" || o.ID != 7 {
		t.Errorf("got %+v, %v", o, err)
	}
	o.inner.Name = "hidden"
	out, err := Marshal(o)
	want := "ID = 7\nNote = \"n\"\nname = \"outer\"\nStamp = 1979-05-27T07:32:00Z\n"
	if err != nil || string(out) != want {
		t.Errorf("Marshal:\n got %q, %v\nwant %q", out, err, want)
	}
	// time.Time embedded in a struct is a value, not a table to flatten.
	type stamped struct{ time.Time }
	var s stamped
	if err := Unmarshal([]byte("Time = 1979-05-27T07:32:00Z"), &s); err != nil || s.Unix() != 296638320 {
		t.Errorf("embedded time.Time: %v, %v", s, err)
	}
}

func TestMarshalStrict(t *testing.T) {
	type tags struct {
		A int               `toml:"a,omitempty"`
		S []int             `toml:"s,omitempty"`
		M map[string]int    `toml:"m,omitempty"`
		P *int              `toml:"p,omitempty"`
		T string            `toml:",omitempty"`
		K int               `toml:"-"`
		D int               `toml:"-,"`
		E []int             `toml:"e"`
		N map[string]string `toml:"n"`
	}
	out, err := Marshal(tags{S: []int{}, M: map[string]int{}, K: 1, D: 2})
	if want := "- = 2\ne = []\n"; err != nil || string(out) != want {
		t.Errorf("empty values: got %q, %v, want %q", out, err, want)
	}
	five := 5
	out, err = Marshal(tags{A: 1, S: []int{2}, M: map[string]int{"k": 3}, P: &five, T: "t"})
	if want := "a = 1\ns = [2]\np = 5\nT = \"t\"\n- = 0\ne = []\n\n[m]\nk = 3\n"; err != nil || string(out) != want {
		t.Errorf("full values: got %q, %v, want %q", out, err, want)
	}
	for name, v := range map[string]any{
		"uint64 above int64":    struct{ V uint64 }{math.MaxUint64},
		"offset with seconds":   struct{ V time.Time }{time.Date(2020, 1, 1, 0, 0, 0, 0, time.FixedZone("", 3601))},
		"year 10000":            struct{ V time.Time }{time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
		"negative year":         struct{ V time.Time }{time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)},
		"nil in a slice":        struct{ V []*int }{[]*int{nil}},
		"channel":               struct{ V chan int }{},
		"Datetime without kind": struct{ V Datetime }{},
		"Datetime 30 February":  struct{ V Datetime }{Datetime{Kind: LocalDate, Year: 2024, Month: 2, Day: 30}},
		"non-string map key":    struct{ V map[int]int }{map[int]int{1: 1}},
	} {
		if out, err := Marshal(v); err == nil {
			t.Errorf("%s: Marshal wrote %q", name, out)
		}
	}
}
