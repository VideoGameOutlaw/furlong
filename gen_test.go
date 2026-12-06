package furlong

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

// gen writes random valid TOML. It tracks which keys exist in each table
// so that the output is valid by construction; the expected values come
// from the oracle, not from the generator.
type gen struct {
	r  *rand.Rand
	b  strings.Builder
	nl string
}

type gtable struct {
	used   map[string]bool
	dotted map[string]*gtable // tables made by dotted keys in this section
}

func newGT() *gtable { return &gtable{used: map[string]bool{}, dotted: map[string]*gtable{}} }

func (g *gen) n(n int) int             { return g.r.IntN(n) }
func (g *gen) p(prob float64) bool     { return g.r.Float64() < prob }
func (g *gen) pick(s ...string) string { return s[g.n(len(s))] }

func (g *gen) ws() string { return g.pick("", "", " ", " ", "\t", "  ") }

var oddKeys = []string{"", " ", "a b", "a.b", "ключ", "日本", "😀", `"q"`, "tab\there", "'", "true", "inf",
	"123", "1e3", "-", "_", "a-b_c", "0x10", "1979-05-27", "back\\slash", "nl\nkey", "\u007f", "#", "[x]", "a=b"}

func (g *gen) word() string {
	n := 1 + g.n(6)
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + g.n(26))
	}
	return string(b)
}

// freshKey returns a decoded key that is not yet used in t.
func (g *gen) freshKey(t *gtable) string {
	k := g.word()
	if g.p(0.2) {
		k = oddKeys[g.n(len(oddKeys))]
	}
	for t.used[k] {
		k += g.word()
	}
	t.used[k] = true
	return k
}

func bareOK(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		if !isBare(k[i]) {
			return false
		}
	}
	return true
}

func (g *gen) renderKey(k string) string {
	if bareOK(k) && g.p(0.8) {
		return k
	}
	if g.p(0.4) && !strings.ContainsAny(k, "'\n\r\u007f\b\f") && !hasCtl(k) {
		return "'" + k + "'"
	}
	return g.basic(k)
}

func hasCtl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 && s[i] != '\t' || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func (g *gen) renderPath(path []string) string {
	parts := make([]string, len(path))
	for i, k := range path {
		parts[i] = g.renderKey(k)
	}
	sep := "."
	if g.p(0.15) {
		sep = g.ws() + "." + g.ws()
	}
	return strings.Join(parts, sep)
}

func (g *gen) hex(r rune, n int) string {
	s := fmt.Sprintf("%0*x", n, r)
	if g.p(0.5) {
		s = strings.ToUpper(s)
	}
	return s
}

// escapeRune renders one rune inside a basic string.
func (g *gen) escapeRune(r rune) string {
	short := map[rune]string{'\b': `\b`, '\t': `\t`, '\n': `\n`, '\f': `\f`, '\r': `\r`, '"': `\"`, '\\': `\\`}
	if s, ok := short[r]; ok && g.p(0.8) {
		return s
	}
	if r <= 0xFFFF && g.p(0.7) {
		return `\u` + g.hex(r, 4)
	}
	return `\U` + g.hex(r, 8)
}

func (g *gen) basic(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		must := r == '"' || r == '\\' || r < 0x20 && r != '\t' || r == 0x7f
		if must || g.p(0.08) {
			b.WriteString(g.escapeRune(r))
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func (g *gen) rawNL() string {
	if g.p(0.15) {
		return "\r\n"
	}
	return "\n"
}

func (g *gen) mlBasic(s string) string {
	var b strings.Builder
	b.WriteString(`"""`)
	if strings.HasPrefix(s, "\n") || g.p(0.4) {
		b.WriteString(g.rawNL())
	}
	quotes := 0
	for _, r := range s {
		if r != ' ' && r != '\t' && r != '\n' && g.p(0.1) {
			// Line-ending backslash: everything up to r is trimmed.
			b.WriteString(`\` + g.ws() + g.rawNL())
			for k := g.n(3); k > 0; k-- {
				b.WriteString(g.pick(" ", "\t", "\n", "\r\n", "   "))
			}
			quotes = 0
		}
		raw := false
		switch {
		case r == '\n':
			raw = g.p(0.8)
		case r == '"':
			raw = quotes < 2 && g.p(0.7)
		case r == '\\' || r < 0x20 && r != '\t' || r == 0x7f:
		default:
			raw = !g.p(0.05)
		}
		switch {
		case raw && r == '\n':
			b.WriteString(g.rawNL())
		case raw:
			b.WriteRune(r)
		default:
			b.WriteString(g.escapeRune(r))
		}
		quotes++
		if !raw || r != '"' {
			quotes = 0
		}
	}
	if g.p(0.1) {
		b.WriteString(`\` + g.rawNL() + g.ws())
	}
	b.WriteString(`"""`)
	return b.String()
}

var strPool = []string{"a", "b", "z", "Q", "0", " ", " ", "\t", `"`, `"`, "'", "'", `\`, "\n", "\n", "é", "日", "😀", "\u007f",
	"\u0000", "\r", "\b", "\f", "\u001f", "#", "=", "[", "]", "{", ",", "\u00a0", "\u2028", "\ufeff", "\U0010ffff", "\\n", "''", `""`}

func (g *gen) content() string {
	var b strings.Builder
	for k := g.n(10); k > 0; k-- {
		b.WriteString(strPool[g.n(len(strPool))])
	}
	return b.String()
}

func (g *gen) str() string {
	s := g.content()
	style := g.n(4)
	switch {
	case style == 1 && !hasCtl(s) && !strings.Contains(s, "'"):
		return "'" + s + "'"
	case style == 2:
		return g.mlBasic(s)
	case style == 3 && !hasCtl(strings.ReplaceAll(s, "\n", "")) && !strings.Contains(s, "'''"):
		lead := ""
		if strings.HasPrefix(s, "\n") || g.p(0.4) {
			lead = g.rawNL()
		}
		if g.p(0.2) {
			s = strings.ReplaceAll(s, "\n", "\r\n")
		}
		return "'''" + lead + s + "'''"
	}
	return g.basic(s)
}

// underscores inserts single underscores between digits.
func (g *gen) underscores(digits string) string {
	var b strings.Builder
	for i := 0; i < len(digits); i++ {
		if i > 0 && g.p(0.15) {
			b.WriteByte('_')
		}
		b.WriteByte(digits[i])
	}
	return b.String()
}

func (g *gen) digits(n int, lead bool) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + g.n(10))
	}
	if !lead && n > 1 && b[0] == '0' {
		b[0] = '7'
	}
	return string(b)
}

func (g *gen) integer() string {
	if g.p(0.1) {
		return g.pick("0", "+0", "-0", "9223372036854775807", "-9223372036854775808", "0x7fffffffffffffff",
			"0o777777777777777777777", "0b0", "0x0", "0o0", "+9_223_372_036_854_775_807")
	}
	switch g.n(6) {
	case 0:
		d := "0123456789abcdefABCDEF"
		n := 1 + g.n(15)
		b := make([]byte, n)
		for i := range b {
			b[i] = d[g.n(len(d))]
		}
		return "0x" + g.underscores(string(b))
	case 1:
		n := 1 + g.n(20)
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('0' + g.n(8))
		}
		return "0o" + g.underscores(string(b))
	case 2:
		n := 1 + g.n(63)
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('0' + g.n(2))
		}
		return "0b" + g.underscores(string(b))
	}
	sign := g.pick("", "", "+", "-")
	n := 1 + g.n(18)
	return sign + g.underscores(g.digits(n, false))
}

func (g *gen) float() string {
	if g.p(0.15) {
		return g.pick("inf", "+inf", "-inf", "nan", "+nan", "-nan", "0.0", "-0.0", "+0.0", "0e0", "-0e-0", "1e400",
			"-1e400", "5e-324", "1e-400", "2.2250738585072014e-308", "1.7976931348623157e308", "9007199254740993.0",
			"0.1", "3.14159", "6.626e-34", "1E6", "224_617.445_991_228")
	}
	sign := g.pick("", "", "+", "-")
	n := 1 + g.n(6)
	s := sign + g.underscores(g.digits(n, false))
	form := g.n(3)
	if form != 1 {
		m := 1 + g.n(8)
		s += "." + g.underscores(g.digits(m, true))
	}
	if form != 0 {
		e := g.pick("e", "E")
		es := g.pick("", "+", "-")
		m := 1 + g.n(3)
		s += e + es + g.underscores(g.digits(m, true))
	}
	return s
}

func (g *gen) datetime() string {
	year := 1 + g.n(9999)
	month := 1 + g.n(12)
	day := 1 + g.n(daysIn(year, month))
	if g.p(0.1) {
		year, month, day = g.pick2(2024, 2000, 1600, 4), 2, 29
	}
	date := fmt.Sprintf("%04d-%02d-%02d", year, month, day)
	h, mi, s := g.n(24), g.n(60), g.n(60)
	tm := fmt.Sprintf("%02d:%02d:%02d", h, mi, s)
	if g.p(0.5) {
		n := 1 + g.n(12)
		tm += "." + g.digits(n, true)
	}
	switch g.n(4) {
	case 0:
		return date
	case 1:
		return tm
	}
	sep := g.pick("T", "T", "t", " ")
	if g.n(2) == 0 {
		return date + sep + tm
	}
	if g.p(0.4) {
		return date + sep + tm + g.pick("Z", "z")
	}
	sign := g.pick("+", "-")
	oh, om := g.n(24), g.n(60)
	if g.p(0.2) {
		oh, om = 0, 0
	}
	return date + sep + tm + fmt.Sprintf("%s%02d:%02d", sign, oh, om)
}

func (g *gen) pick2(v ...int) int { return v[g.n(len(v))] }

func (g *gen) comment() string {
	return "#" + g.pick("", " note", " é 日 😀", "\ttab # more", ` "quoted" = [1]`, " \u00a0\ufeff")
}

// trivia is whitespace, newlines and comments allowed inside arrays.
func (g *gen) trivia() string {
	if g.p(0.75) {
		return g.ws()
	}
	s := g.ws()
	if g.p(0.4) {
		s += g.comment()
	}
	return s + g.nl + g.ws()
}

func (g *gen) value(depth int) string {
	k := g.n(14)
	if depth >= 3 && k >= 12 {
		k = g.n(12)
	}
	switch {
	case k < 3:
		return g.str()
	case k < 5:
		return g.integer()
	case k < 7:
		return g.float()
	case k < 8:
		return g.pick("true", "false")
	case k < 10:
		return g.datetime()
	case k < 12 && depth < 3 || k == 12:
		var b strings.Builder
		b.WriteString("[" + g.trivia())
		n := g.n(4)
		for i := 0; i < n; i++ {
			b.WriteString(g.value(depth+1) + g.trivia())
			if i < n-1 || g.p(0.3) {
				b.WriteString("," + g.trivia())
			}
		}
		return b.String() + "]"
	case k == 13:
		t := newGT()
		var parts []string
		for n := g.n(4); n > 0; n-- {
			key := g.dottedKey(t)
			parts = append(parts, g.ws()+key+g.ws()+"="+g.ws()+g.value(depth+1)+g.ws())
		}
		return "{" + g.ws() + strings.Join(parts, ",") + "}"
	}
	return g.integer()
}

// dottedKey picks a new, possibly dotted key in t and renders it.
func (g *gen) dottedKey(t *gtable) string {
	var path []string
	for g.p(0.25) && len(path) < 3 {
		var name string
		if len(t.dotted) > 0 && g.p(0.5) {
			for name = range t.dotted {
				break
			}
			// Map order is random: take the smallest name for determinism.
			for k := range t.dotted {
				if k < name {
					name = k
				}
			}
		} else {
			name = g.freshKey(t)
			t.dotted[name] = newGT()
		}
		path = append(path, name)
		t = t.dotted[name]
	}
	path = append(path, g.freshKey(t))
	return g.renderPath(path)
}

func (g *gen) line(s string) {
	g.b.WriteString(g.ws() + s + g.ws())
	if g.p(0.15) {
		g.b.WriteString(g.comment())
	}
	g.b.WriteString(g.nl)
	if g.p(0.1) {
		g.b.WriteString(g.pick("", g.comment(), "  ") + g.nl)
	}
}

func (g *gen) body(t *gtable, max int) {
	for n := g.n(max + 1); n > 0; n-- {
		key := g.dottedKey(t)
		g.line(key + g.ws() + "=" + g.ws() + g.value(0))
	}
}

func (g *gen) sections(path []string, t *gtable, depth int) {
	g.body(t, 4)
	// A table made by dotted keys may still get sub-tables by header.
	for name, d := range t.dotted {
		if len(t.dotted) == 1 && g.p(0.3) {
			sub := append(append([]string(nil), path...), name, g.freshKey(d))
			g.line("[" + g.renderPath(sub) + "]")
			g.body(newGT(), 2)
		}
	}
	if depth >= 3 {
		return
	}
	for n := g.n(4 - depth); n > 0; n-- {
		sub := append(append([]string(nil), path...), g.freshKey(t))
		switch k := g.n(10); {
		case k < 5:
			g.line("[" + g.ws() + g.renderPath(sub) + g.ws() + "]")
			g.sections(sub, newGT(), depth+1)
		case k < 8:
			for m := 1 + g.n(3); m > 0; m-- {
				g.line("[[" + g.ws() + g.renderPath(sub) + g.ws() + "]]")
				g.sections(sub, newGT(), depth+1)
			}
		default:
			// Child first, so the parent starts out implicit; then
			// sometimes define the parent afterwards.
			child := newGT()
			deep := append(append([]string(nil), sub...), g.freshKey(child))
			g.line("[" + g.renderPath(deep) + "]")
			g.sections(deep, newGT(), depth+2)
			if g.p(0.5) {
				g.line("[" + g.renderPath(sub) + "]")
				g.body(child, 3)
			}
		}
	}
}

// genValid returns one random valid document.
func genValid(seed uint64) string {
	g := &gen{r: rand.New(rand.NewPCG(seed, 0x5eed)), nl: "\n"}
	if g.p(0.15) {
		g.nl = "\r\n"
	}
	if g.p(0.2) {
		g.b.WriteString(g.comment() + g.nl)
	}
	g.sections(nil, newGT(), 0)
	s := g.b.String()
	if g.p(0.2) {
		s = strings.TrimSuffix(s, g.nl)
	}
	return s
}

// nearMisses are hand-written documents on both sides of the validity
// line. All keys start with "q_" so they never clash with generated keys.
var nearMisses = []string{
	"q_a = 0123", "q_a = 00", "q_a = +01", "q_a = -00.5", "q_a = 1__2", "q_a = _1", "q_a = 1_", "q_a = 0x_1", "q_a = 0x1_",
	"q_a = +0x1", "q_a = 0X1F", "q_a = 0O7", "q_a = 0B1", "q_a = 0o8", "q_a = 0b2", "q_a = 0xG", "q_a = 0x", "q_a = 1.", "q_a = .5",
	"q_a = 1.e3", "q_a = 1e", "q_a = 1e+", "q_a = 1._5", "q_a = 1_.5", "q_a = 1.5_", "q_a = 1e_5", "q_a = 1e5_", "q_a = 1.2.3",
	"q_a = 1e2e3", "q_a = Inf", "q_a = NaN", "q_a = +-1", "q_a = --1", "q_a = infinity", "q_a = 0e", "q_a = 1e05", "q_a = 0_0",
	"q_a = 1e0_0", "q_a = +inf", "q_a = +nan", "q_a = 0.0e-0", "q_a = 0x00_1f", "q_a = -0", "q_a = 1_0.0_1e1_0",
	`q_a = "\q"`, `q_a = "\x41"`, `q_a = "\e"`, `q_a = "\u12"`, `q_a = "\u12g4"`, `q_a = "\U0001F60"`, `q_a = "\uD800"`,
	`q_a = "\uDFFF"`, `q_a = "\U00110000"`, `q_a = "\U0010FFFF"`, `q_a = "퟿"`, `q_a = "\ "`, `q_a = "a\`,
	"q_a = \"a\nb\"", "q_a = 'a\nb'", "q_a = \"a\x00\"", "q_a = \"a\x1f\"", "q_a = \"a\x7f\"", "q_a = 'a\x01'", "q_a = 'a\x7f'",
	"q_a = \"a\tb\"", "q_a = 'a\tb'", "q_a = \"unterminated", "q_a = 'unterminated", `q_a = """a`, "q_a = '''a''",
	`q_a = """a""""`, `q_a = """a"""""`, `q_a = """a""""""`, "q_a = '''a''''", "q_a = '''a'''''", "q_a = '''a''''''",
	`q_a = """""""`, `q_a = """"""""`, `q_a = """a\"""`, "q_a = \"\"\"a\\ b\"\"\"", "q_a = \"\"\"a\\ \t\n  b\"\"\"",
	"q_a = \"\"\"a\\\r\n\r\n b\"\"\"", "q_a = \"\"\"a\rb\"\"\"", "q_a = '''a\rb'''", "q_a = \"\"\"a\x0bb\"\"\"",
	"q_a = '''a\x00b'''", "q_a = \"\"\"\\\n\"\"\"", "q_a = \"\"\"\\", "q_a = \"\"\"a\\q\"\"\"", "q_a = '''\\q'''",
	"# c\x00", "# c\x7f", "# c\rq_a = 1", "# c\tok", "q_a = 1 # c\x1f", "q_a = 1\rq_b = 2", "q_a = 1\r\nq_b = 2", "\rq_a = 1",
	"\ufeffq_a = 1", "q_a = 1\x0c", "q_a\x00 = 1", "\x00",
	"q_a = {b = 1,}", "q_a = {b = 1\n}", "q_a = {\nb = 1}", "q_a = {b = 1, c = [\n1,\n]}", "q_a = {,}", "q_a = {b = 1 c = 2}",
	"q_a = {b = 1, b = 2}", "q_a = {b.c = 1, b.d = 2}", "q_a = {b = {c = 1}, b.d = 2}", "q_a = {b.c = 1, b = 2}",
	"q_a = {b.c = 1, b.c.d = 2}", "q_a = {}", "q_a = {  }", "q_a = {b = 1", "q_a = {b}", "q_a = {b =}", "q_a = { = 1}",
	"q_a = {b = 1}\nq_a.c = 2", "q_a = {b = 1}\n[q_a]", "q_a = {b = 1}\n[q_a.c]", "q_a = {b = {}}\n[q_a.b.c]", "q_a = {b = 1}\n[[q_a]]",
	"q_a = [{b = 1}]\n[[q_a]]", "q_a = [{b = 1}]\n[q_a.c]", "q_a = []\n[[q_a]]", "q_a = [1, 2,]", "q_a = [1,, 2]", "q_a = [,]",
	"q_a = [1 2]", "q_a = [1", "q_a = [1, 'a', 2.0, [], {}]", "q_a = [\n# c\n1 # d\n, # e\n]", "q_a = [[[[[]]]]]", "q_a = []]",
	"[q_a]\n[q_a]", "[q_a]\nb = 1\n[q_a]\nc = 2", "[q_a.b]\n[q_a]", "[q_a.b]\n[q_a]\n[q_a.b]", "[q_a]\n[q_a.b]\n[q_a]",
	"[q_a]\nb = 1\n[q_a.b]", "[q_a]\nb.c = 1\n[q_a.b]", "[q_a]\nb.c = 1\n[q_a.b.d]", "[q_a]\nb.c = 1\n[q_a.b.c]",
	"[q_a.b.c]\nz = 9\n[q_a]\nb.c.t = 1", "[q_a.b.c.d]\nz = 9\n[q_a]\nb.c.t = 1", "[q_a.b.c]\n[q_a]\nb.x.y = 1\n[q_a.b]\nx.z = 2",
	"[q_a.b.c]\n[q_a]\nb.x = 1\n[q_a.b]", "[q_a.b.c]\n[q_a]\nb.x = 1\n[q_a.b.d]", "q_a.b = 1\nq_a.c = 2", "q_a.b = 1\nq_a.b = 2",
	"q_a.b = 1\nq_a.b.c = 2", "q_a.b.c = 1\nq_a.b = 2", "q_a = 1\nq_a.b = 2", "q_a.b = 1\n[q_a]", "q_a.b = 1\n[q_a.c]",
	"q_a.b = 1\n[q_a.b]", "[[q_a]]\n[[q_a]]\n[q_a.b]\n[[q_a]]\n[q_a.b]", "[[q_a]]\n[q_a]", "[q_a]\n[[q_a]]", "[q_a.b]\n[[q_a]]",
	"[[q_a]]\nb = 1\n[[q_a.b]]", "[[q_a]]\n[[q_a.b]]\n[[q_a.b]]\n[q_a.b.c]\n[[q_a]]\n[q_a.b]", "[[q_a.b]]\n[q_a]\n[q_a.b.c]",
	"[[q_a.b]]\n[[q_a]]", "[[q_a]]\n[q_a.b]\n[q_a.b]", "[[q_a]]\nb.c = 1\n[q_a.b]", "[[q_a]]\nb.c = 1\n[[q_a.b]]", "[[q_a]", "[q_a]]",
	"[[q_a] ]", "[ [q_a]]", "[[ q_a ]]", "[ q_a . b ]", "[]", "[[]]", "[q_a.]", "[.q_a]", "[q_a..b]", "[q_a", "[q_a]b = 1", "[q_a] b = 1",
	"[q_a] # c", "[\"q_a\".'b']", "[q_a.\"\"]", "[q_a\n]", "q_a = 1 q_b = 2", "q_a = 1, q_b = 2", "q_a", "q_a =", "= 1", "q_a == 1",
	"q_a = = 1", "q_a. = 1", ".q_a = 1", "q_a..b = 1", "q_a . b = 1", "\"\" = 1", "'' = 1", "\"\"\"q_a\"\"\" = 1", "q_a\n= 1",
	"q_a =\n1", "q a = 1", "q_ä = 1", "q_a: 1", "q_a = true1", "q_a = True", "q_a = FALSE", "q_a = truefalse", "q_a = tru",
	"1 = 1", "1.5 = 1", "-1 = 1", "q_a.1e3 = 1", "true = false", "q_a = 1979-05-27", "q_a = 1979-5-27", "q_a = 1979-05-27T",
	"q_a = 1979-13-01", "q_a = 1979-00-10", "q_a = 1979-02-29", "q_a = 2024-02-29", "q_a = 1900-02-29", "q_a = 2000-02-29",
	"q_a = 1979-04-31", "q_a = 1979-05-00", "q_a = 1979-05-27T24:00:00", "q_a = 1979-05-27T23:60:00", "q_a = 1979-05-27T23:59:61",
	"q_a = 1979-05-27T07:32", "q_a = 07:32", "q_a = 7:32:00", "q_a = 07:32:00.", "q_a = 07:32:00.123456789012", "q_a = 07:32:00Z",
	"q_a = 07:32:00+01:00", "q_a = 1979-05-27T07:32:00+1:00", "q_a = 1979-05-27T07:32:00+0100", "q_a = 1979-05-27T07:32:00+24:00",
	"q_a = 1979-05-27T07:32:00-23:59", "q_a = 1979-05-27T07:32:00+00:60", "q_a = 1979-05-27 07:32:00Z", "q_a = 1979-05-27  07:32:00",
	"q_a = 1979-05-27 # c", "q_a = 1979-05-27 07", "q_a = 1979-05-27t07:32:00z", "q_a = 1979-05-27T07:32:00ZZ", "q_a = 1979-05-27Z",
	"q_a = 1979-05-27T07:32:00.5-00:00", "q_a = 19790-05-27", "q_a = 979-05-27", "q_a = 1979-05-27_07:32:00", "q_a = 1979_05_27",
	"q_a = 1979-05-27T07:32:00,5Z", "q_a = 9999-12-31T23:59:59.999999Z", "q_a = 0001-01-01", "q_a = [1979-05-27 07:32:00, 07:32:00]",
}

// More near-misses, found while testing or taken from reviewing the code.
func init() {
	nearMisses = append(nearMisses, `q_a = "\UE000000A"`, `q_a = "\UFFFFFFFF"`, `q_a = "\U80000041"`, `q_a = "\U0000D800"`,
		"q_a = 99999999999999999999", "q_a = -9223372036854775809", "q_a = 0xFFFFFFFFFFFFFFFF", "q_a = 0000-01-01",
		"q_a = 1e99999", "q_a = 0."+strings.Repeat("0", 400)+"1", "q_a = "+strings.Repeat("9", 400)+".0")
}
