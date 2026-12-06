package furlong

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sample = `# This is a TOML document.
title = "TOML Example"

[owner]
name = "Tom Preston-Werner"
dob = 1979-05-27T07:32:00-08:00 # First class dates

[database]
server = "192.168.1.1"
ports = [ 8000, 8001, 8002 ]
connection_max = 5_000
enabled = true
mask = 0xDEAD_beef
ratio = 6.626e-34

[servers.alpha]
ip = "10.0.0.1"

[[fruit]]
name = "apple"
physical.color = "red"

[[fruit]]
name = "banana"
when = [1979-05-27, 07:32:00.25, 1979-05-27t07:32:00, 1979-05-27 07:32:00.999999999z]
`

func mustDecode(t *testing.T, s string) *Value {
	t.Helper()
	v, err := Decode([]byte(s))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return v
}

func TestDecodeKnownValues(t *testing.T) {
	v := mustDecode(t, sample)
	if got := v.Lookup("owner", "name").Str; got != "Tom Preston-Werner" {
		t.Errorf("owner.name = %q", got)
	}
	dob := v.Lookup("owner", "dob")
	want := Datetime{Kind: OffsetDateTime, Year: 1979, Month: 5, Day: 27, Hour: 7, Minute: 32, Offset: -480}
	if dob.Kind != OffsetDateTime || dob.Time != want || dob.Line != 6 || dob.Col != 7 {
		t.Errorf("owner.dob = %+v at %d:%d", dob.Time, dob.Line, dob.Col)
	}
	if !dob.Time.Time().Equal(time.Date(1979, 5, 27, 15, 32, 0, 0, time.UTC)) {
		t.Errorf("dob instant = %v", dob.Time.Time())
	}
	max := v.Lookup("database", "connection_max")
	if max.Int != 5000 || max.Raw != "5_000" {
		t.Errorf("connection_max = %d (%q)", max.Int, max.Raw)
	}
	mask := v.Lookup("database", "mask")
	if mask.Int != 0xDEADBEEF || mask.Raw != "0xDEAD_beef" {
		t.Errorf("mask = %d (%q)", mask.Int, mask.Raw)
	}
	if r := v.Lookup("database", "ratio"); r.Float != 6.626e-34 || r.Raw != "6.626e-34" {
		t.Errorf("ratio = %v (%q)", r.Float, r.Raw)
	}
	if p := v.Lookup("database", "ports"); len(p.Elems) != 3 || p.Elems[2].Int != 8002 {
		t.Errorf("ports = %v", p.Elems)
	}
	fruit := v.Get("fruit")
	if len(fruit.Elems) != 2 || fruit.Elems[0].Lookup("physical", "color").Str != "red" {
		t.Fatalf("fruit = %s", v.TaggedJSON(""))
	}
	when := fruit.Elems[1].Get("when").Elems
	kinds := []Kind{LocalDate, LocalTime, LocalDateTime, OffsetDateTime}
	texts := []string{"1979-05-27", "07:32:00.25", "1979-05-27T07:32:00", "1979-05-27T07:32:00.999999999Z"}
	for i, w := range when {
		if w.Kind != kinds[i] || w.Time.String() != texts[i] {
			t.Errorf("when[%d] = %s %q, want %s %q", i, w.Kind, w.Time.String(), kinds[i], texts[i])
		}
	}
	if when[3].Raw != "1979-05-27 07:32:00.999999999z" {
		t.Errorf("datetime spelling lost: %q", when[3].Raw)
	}
	if got := strings.Join(v.Keys(), ","); got != "title,owner,database,servers,fruit" {
		t.Errorf("key order = %s", got)
	}
}

func TestStrings(t *testing.T) {
	cases := map[string]string{
		`"a\tb\u00e9\U0001F600\\\""`:                      "a\tb\u00e9\U0001F600\\\"",
		`'C:\Users\n'`:                                    `C:\Users\n`,
		"\"\"\"\nRoses\r\nViolets\"\"\"":                  "Roses\nViolets",
		"\"\"\"The quick \\\n\n   brown \\  \n fox\"\"\"": "The quick brown fox",
		`"""Here are two: "". Three: ""\"."""`:            `Here are two: "". Three: """.`,
		`""""quoted""""`:                                  `"quoted"`,
		"'''\nI [dw]on't need \\d{2}\n'''":                "I [dw]on't need \\d{2}\n",
		"''''That,' she said, 'is still pointless.''''":   "'That,' she said, 'is still pointless.'",
	}
	for src, want := range cases {
		if got := mustDecode(t, "s = "+src).Get("s").Str; got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestNumbers(t *testing.T) {
	v := mustDecode(t, "a = -0\nb = 0o755\nc = 0b1101\nd = -0.0\ne = -inf\nf = nan\ng = 1e400\nh = 9_223_372_036_854_775_807\ni = 5e-324")
	ints := map[string]int64{"a": 0, "b": 493, "c": 13, "h": math.MaxInt64}
	for k, want := range ints {
		if got := v.Get(k); got.Kind != Integer || got.Int != want {
			t.Errorf("%s = %v", k, got.Int)
		}
	}
	if d := v.Get("d").Float; d != 0 || !math.Signbit(d) {
		t.Errorf("d = %v", d)
	}
	if !math.IsInf(v.Get("e").Float, -1) || !math.IsNaN(v.Get("f").Float) || !math.IsInf(v.Get("g").Float, 1) {
		t.Error("special floats are wrong")
	}
	if v.Get("i").Float != math.SmallestNonzeroFloat64 {
		t.Errorf("i = %v", v.Get("i").Float)
	}
}

func TestErrorPositions(t *testing.T) {
	cases := []struct {
		doc       string
		line, col int
		msg       string
	}{
		{"a = 1\nb = 0123\n", 2, 5, "leading zeros"},
		{"a = \"x\\q\"", 1, 7, "invalid escape"},
		{"[t]\nx = 1\n[t]\n", 3, 1, "defined twice"},
		{"a = {b = 1}\na.c = 2", 2, 1, "inline table"},
		{"é = 1", 1, 1, "expected a key"},
		{"s = \"日本語\x01\"", 1, 9, "control character U+0001"},
		{"a = [1, 2\nb = 3", 2, 1, "expected ',' or ']'"},
		{"a = 1 b = 2", 1, 7, "expected a newline"},
		{"a = 1979-02-30", 1, 5, "out of range"},
		{"a = 9223372036854775808", 1, 5, "64 bits"},
		{"x = 1\nx = 2", 2, 1, "defined twice"},
		{"a = \"\xff\"", 1, 6, "invalid UTF-8"},
		{"a = '''\n\n", 1, 5, "unterminated"},
		{"\r\n\r\na = ", 3, 5, "expected a value"},
	}
	for _, c := range cases {
		_, err := Decode([]byte(c.doc))
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Errorf("%q: no ParseError (%v)", c.doc, err)
			continue
		}
		if pe.Line != c.line || pe.Col != c.col || !strings.Contains(pe.Msg, c.msg) {
			t.Errorf("%q: got %d:%d %q, want %d:%d %q", c.doc, pe.Line, pe.Col, pe.Msg, c.line, c.col, c.msg)
		}
	}
}

type config struct {
	Title string
	Owner struct {
		Name string    `toml:"name"`
		DOB  time.Time `toml:"dob"`
	} `toml:"owner"`
	Database struct {
		Ports   []uint16
		Max     int32 `toml:"connection_max"`
		Enabled bool
		Ratio   float64
		Skipped string `toml:"-"`
	}
	Servers map[string]struct{ IP string }
	Fruit   []struct {
		Name string
		When []Datetime `toml:"when"`
	}
	Missing *int
	Any     any `toml:"servers"`
}

func TestUnmarshal(t *testing.T) {
	var c config
	if err := Unmarshal([]byte(sample), &c); err != nil {
		t.Fatal(err)
	}
	if c.Title != "TOML Example" || c.Owner.Name != "Tom Preston-Werner" || c.Owner.DOB.Unix() != 296667120 {
		t.Errorf("owner = %+v", c.Owner)
	}
	if !reflect.DeepEqual(c.Database.Ports, []uint16{8000, 8001, 8002}) || c.Database.Max != 5000 ||
		!c.Database.Enabled || c.Database.Ratio != 6.626e-34 {
		t.Errorf("database = %+v", c.Database)
	}
	if c.Servers["alpha"].IP != "10.0.0.1" || len(c.Fruit) != 2 || c.Fruit[1].Name != "banana" {
		t.Errorf("servers = %+v fruit = %+v", c.Servers, c.Fruit)
	}
	if w := c.Fruit[1].When; len(w) != 4 || w[1].Kind != LocalTime || w[1].Nanosecond != 250000000 {
		t.Errorf("when = %+v", w)
	}
	if c.Missing != nil {
		t.Error("absent key allocated a pointer")
	}
	if !reflect.DeepEqual(c.Any, map[string]any{"alpha": map[string]any{"ip": "10.0.0.1"}}) {
		t.Errorf("any = %#v", c.Any)
	}
	var small struct{ N int8 }
	err := Unmarshal([]byte("n = 300"), &small)
	if err == nil || !strings.Contains(err.Error(), "line 1, column 5") || !strings.Contains(err.Error(), "overflows") {
		t.Errorf("overflow error = %v", err)
	}
	var wrong struct{ Title int }
	err = Unmarshal([]byte("\ntitle = 'x'"), &wrong)
	if err == nil || !strings.Contains(err.Error(), "line 2, column 9: cannot store string title into Go type int") {
		t.Errorf("mismatch error = %v", err)
	}
	var local struct{ T time.Time }
	if err := Unmarshal([]byte("t = 1979-05-27"), &local); err == nil {
		t.Error("a local date was stored into time.Time")
	}
}

func TestMarshal(t *testing.T) {
	type inner struct {
		Port int               `toml:"port"`
		Tags []string          `toml:"tags,omitempty"`
		Env  map[string]string `toml:"env"`
	}
	in := struct {
		Name    string  `toml:"name"`
		Pi      float64 `toml:"pi"`
		Whole   float64 `toml:"whole"`
		Hidden  string  `toml:"-"`
		When    time.Time
		Day     Datetime
		Server  inner          `toml:"server"`
		Peers   []inner        `toml:"peers"`
		Matrix  [][]int        `toml:"matrix"`
		Nothing *int           `toml:"nothing"`
		Odd     map[string]any `toml:"odd keys"`
	}{
		Name: "fur\"long\n", Pi: 3.25, Whole: 2, Hidden: "x",
		When:   time.Date(2024, 2, 29, 12, 0, 0, 5000, time.FixedZone("", -5*3600)),
		Day:    Datetime{Kind: LocalDate, Year: 2024, Month: 2, Day: 29},
		Server: inner{Port: 8080, Env: map[string]string{"b": "2", "a": "1"}},
		Peers:  []inner{{Port: 1, Tags: []string{"x"}}, {Port: 2}},
		Matrix: [][]int{{1, 2}, {}},
		Odd:    map[string]any{"": 1, "a.b": []any{1, "two", map[string]any{"k": true}}},
	}
	want := `name = "fur\"long\n"
pi = 3.25
whole = 2.0
When = 2024-02-29T12:00:00.000005-05:00
Day = 2024-02-29
matrix = [[1, 2], []]

[server]
port = 8080

[server.env]
a = "1"
b = "2"

[[peers]]
port = 1
tags = ["x"]

[[peers]]
port = 2

["odd keys"]
"" = 1
"a.b" = [1, "two", {k = true}]
`
	got, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("Marshal:\n%s\nwant:\n%s", got, want)
	}
	again, _ := Marshal(in)
	if string(again) != string(got) {
		t.Error("Marshal is not deterministic")
	}
	if _, err := Marshal(map[string]any{"c": make(chan int)}); err == nil {
		t.Error("a channel was encoded")
	}
	if _, err := Marshal(map[string]any{"s": "\xff"}); err == nil {
		t.Error("invalid UTF-8 was encoded")
	}
}

func TestEncodeKeepsSpelling(t *testing.T) {
	v := mustDecode(t, "a = 0xDEAD_BEEF\nb = 1e6\nc = 1979-05-27 07:32:00z\nd = +1_000")
	out, _ := Encode(v)
	if want := "a = 0xDEAD_BEEF\nb = 1e6\nc = 1979-05-27 07:32:00z\nd = +1_000\n"; string(out) != want {
		t.Errorf("got %q", out)
	}
	// A spelling that no longer matches the value is dropped.
	v.Get("a").Int = 7
	v.Get("b").Float = 0.5
	v.Get("c").Time.Hour = 8
	out, _ = Encode(v)
	if want := "a = 7\nb = 0.5\nc = 1979-05-27T08:32:00Z\nd = +1_000\n"; string(out) != want {
		t.Errorf("got %q", out)
	}
}

const editSrc = `# Service configuration.   (keep me)
name    =   "demo"      # trailing comment
ports   = [
    8000,   # primary
    8001,
]
limits.cpu = 0x10

[server]   # the server
  host = 'localhost'
  port = 8080

# Peers follow.
[server.tls]
  cert = """
multi
line"""

[[peer]]
id = 1
`

func TestEditPreservesBytes(t *testing.T) {
	steps := []struct {
		op, key string
		val     any
		old     string // text that must be replaced or removed
		new     string
	}{
		{"set", "server.port", 9090, "port = 8080", "port = 9090"},
		{"set", "name", "prod", `"demo"`, `"prod"`},
		{"set", "ports", []int{1, 2}, "[\n    8000,   # primary\n    8001,\n]", "[1, 2]"},
		{"set", "server.timeout", 2.5, "  port = 9090\n", "  port = 9090\n  timeout = 2.5\n"},
		{"set", "limits.mem", 64, "limits.cpu = 0x10\n", "limits.cpu = 0x10\nlimits.mem = 64\n"},
		{"set", "server.tls.key", "k", "line\"\"\"\n", "line\"\"\"\n  key = \"k\"\n"},
		{"set", "log.level", "info", "id = 1\n", "id = 1\n\n[log]\nlevel = \"info\"\n"},
		{"set", "version", 3, "limits.mem = 64\n", "limits.mem = 64\nversion = 3\n"},
		{"delete", "server.host", nil, "  host = 'localhost'\n", ""},
		{"delete", "limits.cpu", nil, "limits.cpu = 0x10\n", ""},
		{"delete", "server.tls", nil, "[server.tls]\n  cert = \"\"\"\nmulti\nline\"\"\"\n  key = \"k\"\n", ""},
		{"delete", "peer", nil, "[[peer]]\nid = 1\n", ""},
	}
	doc, err := ParseDocument([]byte(editSrc))
	if err != nil {
		t.Fatal(err)
	}
	text := editSrc
	for _, s := range steps {
		if strings.Count(text, s.old) != 1 {
			t.Fatalf("%s %s: test is wrong, %q occurs %d times", s.op, s.key, s.old, strings.Count(text, s.old))
		}
		text = strings.Replace(text, s.old, s.new, 1)
		if s.op == "set" {
			err = doc.Set(s.key, s.val)
		} else {
			err = doc.Delete(s.key)
		}
		if err != nil {
			t.Fatalf("%s %s: %v", s.op, s.key, err)
		}
		if got := string(doc.Bytes()); got != text {
			t.Fatalf("%s %s:\n%s\nwant:\n%s", s.op, s.key, got, text)
		}
	}
	if !strings.Contains(text, "# Service configuration.   (keep me)") || !strings.Contains(text, "# Peers follow.") {
		t.Error("comments were lost")
	}
	if doc.Root().Lookup("server", "port").Int != 9090 || doc.Root().Get("peer") != nil {
		t.Error("the tree does not follow the edits")
	}
}

func TestEditRefusals(t *testing.T) {
	src := "a = {b = 1}\n[[p]]\nx = 1\n[t]\ny = 1\n"
	doc, _ := ParseDocument([]byte(src))
	for _, key := range []string{"a.b", "a.c", "p.x", "t.y.z"} {
		if err := doc.Set(key, 2); !errors.Is(err, ErrUnsupportedEdit) {
			t.Errorf("Set %s: %v", key, err)
		}
	}
	if err := doc.Delete("a.b"); !errors.Is(err, ErrUnsupportedEdit) {
		t.Errorf("Delete a.b: %v", err)
	}
	if err := doc.Delete("nope"); !errors.Is(err, ErrNoKey) {
		t.Errorf("Delete nope: %v", err)
	}
	if err := doc.Set("bad key", 1); err == nil {
		t.Error("an invalid key was accepted")
	}
	if string(doc.Bytes()) != src {
		t.Errorf("refused edits changed the text: %q", doc.Bytes())
	}
	// CRLF files keep CRLF, and a missing final newline is handled.
	doc, _ = ParseDocument([]byte("a = 1\r\n[t]\r\nb = 2"))
	if err := doc.Set("t.c", true); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Bytes()); got != "a = 1\r\n[t]\r\nb = 2\r\nc = true\r\n" {
		t.Errorf("got %q", got)
	}
	// A whole table can replace a scalar and the other way round.
	if err := doc.Set("a", map[string]any{"k": []string{"v"}}); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Bytes()); got != "a = {k = [\"v\"]}\r\n[t]\r\nb = 2\r\nc = true\r\n" {
		t.Errorf("got %q", got)
	}
}

// TestEditRandom applies random edits to generated documents and checks
// each accepted edit against the same change made on the tree.
func TestEditRandom(t *testing.T) {
	applied, refused := 0, 0
	for seed := uint64(1); seed <= 300; seed++ {
		src := genValid(seed)
		doc, err := ParseDocument([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range doc.Root().Keys() {
			before := string(doc.Bytes())
			key := encodeKey(k)
			var err error
			if len(k)%2 == 0 {
				err = doc.Set(key+".fresh_key", "v")
				if err == nil && doc.Root().Lookup(k, "fresh_key").Str != "v" {
					t.Fatalf("seed %d: Set %s did not take", seed, key)
				}
			} else {
				err = doc.Delete(key)
				if err == nil && doc.Root().Get(k) != nil {
					t.Fatalf("seed %d: Delete %s did not take", seed, key)
				}
			}
			if err != nil {
				refused++
				if string(doc.Bytes()) != before {
					t.Fatalf("seed %d: refused edit changed the text", seed)
				}
				continue
			}
			applied++
			checkInvariants(t, doc.Bytes())
		}
	}
	t.Logf("%d random edits applied and verified, %d refused", applied, refused)
	if applied < 500 {
		t.Errorf("only %d edits applied", applied)
	}
}
