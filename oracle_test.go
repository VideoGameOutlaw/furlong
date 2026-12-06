package furlong

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type verdict struct {
	OK bool   `json:"ok"`
	V  any    `json:"v"`
	E  string `json:"e"`
}

// askOracle decodes every document with Python's tomllib. The test is
// skipped when python3 has no tomllib, unless FURLONG_REQUIRE_ORACLE is set.
func askOracle(t *testing.T, docs []string) []verdict {
	t.Helper()
	py := os.Getenv("FURLONG_PYTHON")
	if py == "" {
		py = "python3"
	}
	if err := exec.Command(py, "-c", "import tomllib").Run(); err != nil {
		if os.Getenv("FURLONG_REQUIRE_ORACLE") != "" {
			t.Fatalf("%s with tomllib is required: %v", py, err)
		}
		t.Skipf("%s with tomllib (Python 3.11+) not available", py)
	}
	var in bytes.Buffer
	for _, d := range docs {
		in.WriteString(base64.StdEncoding.EncodeToString([]byte(d)) + "\n")
	}
	cmd := exec.Command(py, "testdata/oracle.py")
	cmd.Stdin = &in
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("oracle failed: %v", err)
	}
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	if len(lines) != len(docs) {
		t.Fatalf("oracle answered %d of %d documents", len(lines), len(docs))
	}
	res := make([]verdict, len(docs))
	for i, l := range lines {
		if err := json.Unmarshal(l, &res[i]); err != nil {
			t.Fatalf("oracle line %d: %v", i, err)
		}
	}
	return res
}

var longFrac = regexp.MustCompile(`\.(\d{6})\d+`)

// normTime cuts fractional seconds to tomllib's microsecond precision.
func normTime(s string) string {
	s = longFrac.ReplaceAllString(s, ".$1")
	if i := strings.IndexByte(s, '.'); i >= 0 {
		j := i + 1
		for j < len(s) && isDigit(s[j]) {
			j++
		}
		frac := strings.TrimRight(s[i:j], "0")
		if frac == "." {
			frac = ""
		}
		s = s[:i] + frac + s[j:]
	}
	return s
}

// sameTagged compares two tagged JSON values and returns "" or a
// description of the first difference. Floats are compared by bits.
func sameTagged(a, b any, path string) string {
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok != bok || reflect.TypeOf(a) != reflect.TypeOf(b) {
		return path + ": different shapes"
	}
	if al, ok := a.([]any); ok {
		bl := b.([]any)
		if len(al) != len(bl) {
			return fmt.Sprintf("%s: array length %d != %d", path, len(al), len(bl))
		}
		for i := range al {
			if d := sameTagged(al[i], bl[i], fmt.Sprintf("%s[%d]", path, i)); d != "" {
				return d
			}
		}
		return ""
	}
	if !aok {
		return path + ": unexpected JSON value"
	}
	at, aIsLeaf := am["type"].(string)
	bt, bIsLeaf := bm["type"].(string)
	if aIsLeaf != bIsLeaf {
		return path + ": scalar against table"
	}
	if aIsLeaf {
		av, bv := am["value"].(string), bm["value"].(string)
		switch {
		case at != bt:
		case at == "float":
			x, _ := strconv.ParseFloat(av, 64)
			y, _ := strconv.ParseFloat(bv, 64)
			if math.Float64bits(x) == math.Float64bits(y) || math.IsNaN(x) && math.IsNaN(y) {
				return ""
			}
		case strings.HasPrefix(at, "date") || strings.HasPrefix(at, "time"):
			if normTime(av) == normTime(bv) {
				return ""
			}
		case av == bv:
			return ""
		}
		return fmt.Sprintf("%s: %s %q != %s %q", path, at, av, bt, bv)
	}
	if len(am) != len(bm) {
		return fmt.Sprintf("%s: %d keys != %d keys", path, len(am), len(bm))
	}
	for k, av := range am {
		bv, ok := bm[k]
		if !ok {
			return fmt.Sprintf("%s: key %q missing", path, k)
		}
		if d := sameTagged(av, bv, path+"."+k); d != "" {
			return d
		}
	}
	return ""
}

func taggedAny(t *testing.T, v *Value) any {
	var x any
	if err := json.Unmarshal(v.TaggedJSON(""), &x); err != nil {
		t.Fatalf("TaggedJSON is not valid JSON: %v", err)
	}
	return x
}

func diffCount() int {
	if n, err := strconv.Atoi(os.Getenv("FURLONG_DIFF_N")); err == nil && n > 0 {
		return n
	}
	return 3000
}

func TestDifferentialValid(t *testing.T) {
	n := diffCount()
	docs := make([]string, n)
	for i := range docs {
		docs[i] = genValid(uint64(i) + 1)
	}
	want := askOracle(t, docs)
	encoded := make([]string, n)
	bytesTotal := 0
	for i, doc := range docs {
		bytesTotal += len(doc)
		v, err := Decode([]byte(doc))
		if err != nil || !want[i].OK {
			t.Fatalf("seed %d: furlong err=%v, tomllib ok=%v (%s)\n%q", i+1, err, want[i].OK, want[i].E, doc)
		}
		if d := sameTagged(taggedAny(t, v), want[i].V, ""); d != "" {
			t.Fatalf("seed %d: value differs at %s\n%q", i+1, d, doc)
		}
		enc, err := Encode(v)
		if err != nil {
			t.Fatalf("seed %d: Encode: %v", i+1, err)
		}
		back, err := Decode(enc)
		if err != nil || !back.Equal(v) {
			t.Fatalf("seed %d: decode(encode(x)) != x (err=%v)\n%q\n%q", i+1, err, doc, enc)
		}
		encoded[i] = string(enc)
	}
	// The oracle must read furlong's output back to the same value.
	again := askOracle(t, encoded)
	for i := range again {
		if !again[i].OK {
			t.Fatalf("seed %d: tomllib rejects encoder output: %s\n%q", i+1, again[i].E, encoded[i])
		}
		if d := sameTagged(again[i].V, want[i].V, ""); d != "" {
			t.Fatalf("seed %d: encoder output differs at %s\n%q", i+1, d, encoded[i])
		}
	}
	t.Logf("valid: %d documents (%d bytes) decoded identically by furlong and tomllib; %d encoder round-trips confirmed by both", n, bytesTotal, n)
}

const mutChars = "\"'\\[]{}=.,#\n\r\t _-+0123456789eExXoObBtTzZ:\x00\x7f"

func mutate(r *rand.Rand, doc string) string {
	b := []byte(doc)
	for k := 1 + r.IntN(2); k > 0; k-- {
		op := r.IntN(7)
		if len(b) == 0 {
			op = 1
		}
		pos := 0
		if len(b) > 0 {
			pos = r.IntN(len(b))
		}
		c := mutChars[r.IntN(len(mutChars))]
		switch op {
		case 0:
			b = append(b[:pos:pos], b[pos+1:]...)
		case 1:
			b = append(b[:pos:pos], append([]byte{c}, b[pos:]...)...)
		case 2:
			b[pos] = c
		case 3:
			b = b[:pos]
		default:
			lines := strings.SplitAfter(string(b), "\n")
			i := r.IntN(len(lines))
			j := r.IntN(len(lines))
			switch op {
			case 4:
				lines = append(lines[:i:i], append([]string{lines[j]}, lines[i:]...)...)
			case 5:
				lines[i], lines[j] = lines[j], lines[i]
			case 6:
				lines = append(lines[:i:i], lines[i+1:]...)
			}
			b = []byte(strings.Join(lines, ""))
		}
	}
	return string(b)
}

// genNearMiss returns hand-written near-misses first, then near-misses
// placed after a valid document, then random mutations of valid documents.
func genNearMiss(i int) string {
	if i < len(nearMisses) {
		return nearMisses[i]
	}
	r := rand.New(rand.NewPCG(uint64(i), 0xbad))
	doc := genValid(uint64(i) + 1_000_000)
	if r.IntN(3) == 0 {
		miss := nearMisses[r.IntN(len(nearMisses))]
		if doc != "" && !strings.HasSuffix(doc, "\n") {
			doc += "\n"
		}
		return doc + miss + "\n"
	}
	return mutate(r, doc)
}

func TestDifferentialInvalid(t *testing.T) {
	n := diffCount() + len(nearMisses)
	docs := make([]string, n)
	for i := range docs {
		docs[i] = genNearMiss(i)
	}
	want := askOracle(t, docs)
	var bothReject, bothAccept, intRange, yearZero int
	for i, doc := range docs {
		v, err := Decode([]byte(doc))
		switch {
		case err != nil && !want[i].OK:
			bothReject++
		case err == nil && want[i].OK:
			if d := sameTagged(taggedAny(t, v), want[i].V, ""); d != "" {
				t.Errorf("doc %d: value differs at %s\n%q", i, d, doc)
			}
			bothAccept++
		case err != nil && err.(*ParseError).Msg == errIntRange:
			intRange++ // tomllib has unbounded integers; TOML only requires 64 bits
		case err == nil && strings.Contains(doc, "0000-"):
			yearZero++ // Python's datetime cannot hold year 0; RFC 3339 allows it
		default:
			t.Errorf("doc %d: furlong err=%v, tomllib ok=%v (%s)\n%q", i, err, want[i].OK, want[i].E, doc)
		}
	}
	t.Logf("near-miss: %d documents (%d hand-written); both reject %d, both accept with equal value %d; "+
		"documented divergences: integer beyond 64 bits %d, year 0000 %d",
		n, len(nearMisses), bothReject, bothAccept, intRange, yearZero)
	if bothReject < n/4 || bothAccept < n/20 {
		t.Errorf("generator is lopsided: %d rejects, %d accepts of %d", bothReject, bothAccept, n)
	}
}

// TestDocumentedDivergences pins the places where furlong knowingly
// differs from tomllib, so the README list stays true.
func TestDocumentedDivergences(t *testing.T) {
	docs := []string{"a = 9223372036854775808", "a = 0000-01-01"}
	want := askOracle(t, docs)
	if _, err := Decode([]byte(docs[0])); err == nil || !want[0].OK {
		t.Errorf("64-bit overflow: furlong err=%v, tomllib ok=%v", err, want[0].OK)
	}
	if _, err := Decode([]byte(docs[1])); err != nil || want[1].OK {
		t.Errorf("year zero: furlong err=%v, tomllib ok=%v", err, want[1].OK)
	}
}
