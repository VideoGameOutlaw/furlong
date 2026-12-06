package furlong

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

// checkInvariants holds for every input, valid or not.
func checkInvariants(t *testing.T, data []byte) {
	v, err := Decode(data)
	doc, derr := ParseDocument(data)
	if (err == nil) != (derr == nil) {
		t.Fatalf("Decode err=%v but ParseDocument err=%v", err, derr)
	}
	if err != nil {
		pe, ok := err.(*ParseError)
		if !ok || pe.Line < 1 || pe.Col < 1 || pe.Offset < 0 || pe.Offset > len(data) || pe.Msg == "" {
			t.Fatalf("bad error %#v for %q", err, data)
		}
		return
	}
	if !bytes.Equal(doc.Bytes(), data) || !doc.Root().Equal(v) {
		t.Fatalf("Document does not mirror its input: %q", data)
	}
	if !json.Valid(v.TaggedJSON("")) || !json.Valid(v.TaggedJSON("  ")) {
		t.Fatalf("TaggedJSON is not valid JSON for %q", data)
	}
	enc, err := Encode(v)
	if err != nil {
		t.Fatalf("Encode: %v for %q", err, data)
	}
	back, err := Decode(enc)
	if err != nil || !back.Equal(v) {
		t.Fatalf("decode(encode(x)) != x (err=%v)\nin:  %q\nout: %q", err, data, enc)
	}
	if again, _ := Encode(back); !bytes.Equal(again, enc) {
		t.Fatalf("Encode is not a fixed point:\n%q\n%q", enc, again)
	}
}

func FuzzDecode(f *testing.F) {
	for _, s := range nearMisses {
		f.Add([]byte(s))
	}
	for i := uint64(1); i <= 40; i++ {
		f.Add([]byte(genValid(i)))
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkInvariants(t, data) })
}

// TestMutationSmoke runs the fuzz invariants over a fixed set of mutated
// documents, so plain "go test" exercises them without the fuzz engine.
func TestMutationSmoke(t *testing.T) {
	for i := 0; i < 4000; i++ {
		checkInvariants(t, []byte(genNearMiss(i)))
	}
}

func TestHostileNesting(t *testing.T) {
	const n = 1_000_000
	cases := map[string]string{
		"arrays":        "a = " + strings.Repeat("[", n),
		"inline tables": "a = " + strings.Repeat("{a = ", n),
		"mixed":         "a = " + strings.Repeat("[{a = ", n/2),
		"dotted key":    strings.Repeat("a.", n) + "a = 1",
		"header":        "[" + strings.Repeat("a.", n) + "a]",
		"closed arrays": "a = " + strings.Repeat("[", n) + strings.Repeat("]", n),
	}
	for name, doc := range cases {
		start := time.Now()
		_, err := Decode([]byte(doc))
		pe, ok := err.(*ParseError)
		if !ok || !strings.Contains(pe.Msg, "500") {
			t.Errorf("%s: want a depth-limit error, got %v", name, err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: took %v", name, d)
		}
	}
	// The limit itself is usable: 500 levels decode, encode and tag.
	deep := "a = " + strings.Repeat("[", MaxDepth) + "1" + strings.Repeat("]", MaxDepth)
	v, err := Decode([]byte(deep))
	if err != nil {
		t.Fatalf("depth %d: %v", MaxDepth, err)
	}
	leaf := v.Get("a")
	for i := 0; i < MaxDepth; i++ {
		leaf = leaf.Elems[0]
	}
	if leaf.Int != 1 {
		t.Errorf("leaf = %v", leaf.Int)
	}
	checkInvariants(t, []byte(deep))
	// Many long keys stay linear: 2000 headers of 400 parts each.
	var b strings.Builder
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 2000; i++ {
		b.WriteString("[" + strings.Repeat("k.", 399) + "t" + string(rune('a'+r.IntN(26))) + "]\n")
	}
	if _, err := Decode([]byte(b.String())); err == nil {
		t.Error("duplicate deep headers were accepted")
	}
}

// TestGeneratorCoverage guards the differential test against a generator
// that silently stops producing a feature.
func TestGeneratorCoverage(t *testing.T) {
	count := map[string]int{}
	var walk func(v *Value)
	walk = func(v *Value) {
		switch v.Kind {
		case Table:
			if v.flags&flagFrozen != 0 {
				count["inline table"]++
			}
			if v.flags&flagDotted != 0 {
				count["dotted-key table"]++
			}
			if v.flags&flagImplicit != 0 {
				count["implicit super-table"]++
			}
			for _, e := range v.entries() {
				walk(e.val)
			}
		case Array:
			if v.flags&flagAoT != 0 {
				count["array of tables"]++
			} else {
				count["array"]++
			}
			for _, e := range v.Elems {
				walk(e)
			}
		case Integer:
			switch {
			case strings.HasPrefix(v.Raw, "0x"):
				count["hex integer"]++
			case strings.HasPrefix(v.Raw, "0o"):
				count["octal integer"]++
			case strings.HasPrefix(v.Raw, "0b"):
				count["binary integer"]++
			default:
				count["decimal integer"]++
			}
		case Float:
			if strings.HasSuffix(v.Raw, "inf") || strings.HasSuffix(v.Raw, "nan") {
				count["inf or nan"]++
			} else {
				count["finite float"]++
			}
		case OffsetDateTime:
			if strings.ContainsAny(v.Raw[19:], "+-") {
				count["datetime with numeric offset"]++
			}
			count[v.Kind.String()]++
		default:
			count[v.Kind.String()]++
		}
		if v.Kind >= OffsetDateTime && v.Kind <= LocalTime && strings.Contains(v.Raw, ".") {
			count["fractional seconds"]++
		}
	}
	text := map[string]string{"multi-line basic string": `"""`, "multi-line literal string": `'''`,
		"line-ending backslash": "\\\n", "\\u escape": `\u`, "\\U escape": `\U`, "CRLF": "\r\n", "comment": "#"}
	for seed := uint64(1); seed <= 500; seed++ {
		doc := genValid(seed)
		walk(mustDecode(t, doc))
		for name, needle := range text {
			count[name] += strings.Count(doc, needle)
		}
	}
	want := []string{"inline table", "dotted-key table", "implicit super-table", "array of tables", "array", "hex integer",
		"octal integer", "binary integer", "decimal integer", "inf or nan", "finite float", "datetime",
		"datetime with numeric offset", "datetime-local", "date-local", "time-local", "fractional seconds", "string", "bool",
		"multi-line basic string", "multi-line literal string", "line-ending backslash", "\\u escape", "\\U escape", "CRLF", "comment"}
	var report []string
	for _, name := range want {
		if count[name] < 50 {
			t.Errorf("only %d × %s in 500 documents", count[name], name)
		}
		report = append(report, name+" "+strconv.Itoa(count[name]))
	}
	t.Log("features in 500 documents: " + strings.Join(report, ", "))
}
