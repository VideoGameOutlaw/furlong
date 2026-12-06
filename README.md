# furlong

furlong is a TOML 1.0 decoder, encoder and comment-preserving editor for Go that uses only the standard library and is checked against Python's `tomllib` on tens of thousands of generated documents.

**[Open the live demo](https://videogameoutlaw.github.io/furlong/)**: the decoder compiled to WebAssembly, showing TOML as tagged JSON while you type.

![The demo page showing a TOML document with a highlighted error and its tagged JSON](docs/demo.png)

> Built by Claude Fable 5.2, published as an experiment.

## Features

- **Typed tree.** `Decode` returns a tree of `*Value` nodes. Offset datetimes, local datetimes, local dates and local times stay four separate kinds, and integers, floats and datetimes keep their source spelling in `Raw` (`0xDEAD_BEEF`, `1e6`, `1979-05-27 07:32:00z`).
- **Positions.** Every value carries its line and column, and every syntax or semantic error is a `*ParseError` with line, column (in characters, not bytes) and byte offset.
- **Struct unmarshalling without silent loss.** `Unmarshal` fills structs, maps, slices, arrays, pointers and `any`, with `toml:"name"`, `omitempty` and `-` tags and flattened embedded structs. An integer that overflows the Go type, a negative integer for an unsigned type, a float for an integer field, an integer a float type cannot hold exactly, a float beyond `float32` and a local datetime for `time.Time` are errors that name the key and its position.
- **Deterministic encoder.** `Encode` and `Marshal` always produce the same bytes for the same input, reuse `Raw` spellings while they still match the value, and round-trip: `Decode(Encode(x))` equals `x`.
- **Format-preserving edits.** `ParseDocument` gives a `Document` whose `Set` and `Delete` splice the original bytes, so comments, alignment, key order and everything else outside the touched statement stay byte for byte.
- **Bounded on hostile input.** Nesting and dotted keys are limited to 500 levels, so a megabyte of `[` is an error, not a stack overflow. Input size and the number of values are limited too (16 MiB and 1,048,576 by default, set with `DecodeWithLimits` and `ParseDocumentWithLimits`), and a tree node is 112 bytes.
- **toml-test tagged JSON.** `Value.TaggedJSON` and the `cmd/furlong` filter speak the format used by the toml-test suite.
- No dependencies outside the Go standard library.

## Differential results

The oracle is `tomllib` from CPython 3.14.3. Test generators write random documents; both decoders read each one, and their answers are compared through the same tagged JSON. Floats are compared bit for bit. Numbers below are from one local run with `FURLONG_DIFF_N=20000` (Go 1.27.3, macOS x86-64); the default `go test` uses 3,000 of each and takes about ten seconds.

| Check | Documents | Result |
| --- | --- | --- |
| Random valid documents (13.3 MB): accepted by both with equal values | 20,000 | 20,000 agree |
| Encoder round trip: `Decode(Encode(x)) == x`, and tomllib reads the encoder output back to the original value | 20,000 | 20,000 agree |
| Near-miss documents: rejected by both | 20,269 | 13,320 |
| Near-miss documents: accepted by both with equal values | | 6,854 |
| Near-miss documents: known, documented divergence | | 95 |
| Near-miss documents: unexplained disagreement | | 0 |

The 95 divergences are two deliberate differences, pinned by `TestDocumentedDivergences`: 84 documents hold an integer outside 64 bits (tomllib has unbounded integers, furlong rejects them) and 11 hold year `0000` (Python's `datetime` cannot represent it, RFC 3339 and furlong allow it).

The near-miss set is 269 hand-written cases (leading zeros, misplaced underscores, bad escapes, surrogates, control characters, bare carriage returns, quote runs in multi-line strings, redefined tables, inline-table extension, array-of-tables conflicts, out-of-range dates) plus random documents that either end in one of those cases or are mutated by deleting, inserting or replacing bytes and by duplicating, swapping or dropping lines. Many mutants stay valid, which is why a third are accepted by both.

The oracle found one real bug during development: `"\UE000000A"` overflowed a signed 32-bit rune and slipped past the Unicode range check. That case is now in the hand-written list.

Other measurements from the same machine: a 30-second native fuzz run on four workers executed 229,046 inputs without a failure; statement coverage of the package under `go test` is 96.2%; 764 random `Set` and `Delete` edits on generated documents were applied and each verified against the same change made on the tree.

Memory, measured as heap still in use after decoding about 1 MiB of each shape (`TestMemoryBudget` holds these to a budget of roughly 1.5 times the measurement):

| Input | Heap per input byte |
| --- | --- |
| Headers of 500 one-letter parts, `[k0.a.a.a...]` (the worst shape found) | 85 bytes |
| The same through `ParseDocument` | 95 bytes |
| One array of `0,` repeated | 61 bytes |
| One table of short `k123=1` lines, or many `[t123]` headers | 22 bytes |
| A 500-part header followed by short `k123=1` lines, through `ParseDocument` | 33 bytes |

Before this was fixed the first row was about 250 bytes (255 MiB of heap for 1 MiB of input): a node was more than 200 bytes and every table allocated a map. At the default limit of 1,048,576 values the worst document found (2.0 MiB of such headers) keeps 170 MiB. Decoding time grew in proportion to size from 1 MiB to 4 MiB for every shape tried (many keys, tables, sub-tables, arrays of tables, dotted keys, inline tables), at roughly 60 to 100 ms per MiB on this loaded machine.

## Usage

```go
import "github.com/VideoGameOutlaw/furlong"

// Typed tree.
root, err := furlong.Decode(data)
if err != nil {
    var pe *furlong.ParseError
    if errors.As(err, &pe) {
        fmt.Println(pe.Line, pe.Col, pe.Msg)
    }
}
port := root.Lookup("server", "port") // *Value: Kind, Int, Raw, Line, Col

// Untrusted input: tighter limits than the defaults.
root, err = furlong.DecodeWithLimits(data, furlong.Limits{MaxBytes: 1 << 20, MaxValues: 50_000})

// Structs.
var cfg struct {
    Title  string
    Server struct {
        Port    uint16    `toml:"port"`
        Started time.Time `toml:"started"`
    } `toml:"server"`
}
err = furlong.Unmarshal(data, &cfg)
out, err := furlong.Marshal(cfg)

// Edit a file without disturbing it.
doc, err := furlong.ParseDocument(data)
err = doc.Set("server.port", 9090)
err = doc.Delete(`owner."full name"`)
os.WriteFile(path, doc.Bytes(), 0o644)
```

Command-line filter (TOML on stdin, tagged JSON on stdout, exit status 1 on invalid input):

```sh
go run ./cmd/furlong < config.toml
```

## How it works

**Decoder.** One recursive-descent pass over the bytes, after an up-front UTF-8 check. Errors are raised with a panic carrying a `*ParseError` and recovered at the entry point. The interesting part of TOML is not the syntax but the rules about which table may be defined or extended where. furlong keeps one flag per table: *implicit* (created as a parent of some `[a.b.c]` header), *explicit* (has its own header), *dotted* (created by a dotted key) or *frozen* (an inline table). Each header and each inline table starts a new numbered section, and a dotted table remembers the section that created it. A header may promote an implicit table to explicit once; a dotted key may walk through a new table, a dotted table of its own section, or an implicit table (which then becomes dotted); everything else is a redefinition error. Arrays made by `[[header]]` are flagged so that static arrays cannot be appended to. Positions are filled in afterwards in a single pass over the source rather than tracked per token.

**Memory.** TOML lets two bytes of input make one value (`a.` in a header creates a table, `0,` in an array an integer), so the size of a tree node decides how far hostile input is multiplied. A `Value` is 112 bytes: datetimes are packed into 16 bytes of small integers, line and column are 32-bit, and a table keeps its children in one slice of key and pointer pairs that is searched linearly up to eight keys and gets a map index only beyond that, so the long chains of one-child tables that dotted headers produce allocate no map at all. The decoder counts every value it creates, implicit tables included, and stops with an error at `Limits.MaxValues`; that count, not the input size, is what bounds memory. Parts of a dotted key count as nesting levels, so inline tables cannot multiply the depth limit by the key length.

**Scalars.** A number or datetime is scanned as one token and then validated by hand-written grammars (`parseNumber`, `parseDatetime`) that follow the TOML ABNF: underscores only between digits, no leading zeros, prefixed bases without a sign, calendar-correct dates. The same two functions let the encoder decide whether a kept `Raw` spelling still matches its value.

**Encoder.** For each table: plain values first in insertion order, then sub-tables as `[a.b]` sections and non-empty arrays of tables as `[[a.b]]`; tables that hold only sub-tables get no header. Arrays and tables nested in arrays are written inline. Strings are always single-line basic strings. `Marshal` first converts Go values to the tree by reflection (map keys sorted), then runs the same encoder.

**Editing.** While parsing for a `Document`, the decoder records the byte span of every top-level `key = value` statement and of every header section. A statement stores its own key and the index of its section, not its full path, so a long header followed by many short statements stays cheap. `Set` replaces the value span of an existing statement, or inserts a line after the last statement of the table that owns the key (copying its indentation and the line ending of the line before it), or appends a new `[table]`. `Delete` cuts whole statements and sections. No edit is trusted: the candidate text is parsed again and must decode to the old tree with exactly the requested change, otherwise the document is left untouched and `ErrUnsupportedEdit` is returned.

**Differential test.** `gen_test.go` builds documents that are valid by construction (it tracks used keys per table, but not values), choosing randomly among every string form and escape, line-ending backslashes, CRLF, all integer bases, special floats, the four datetime kinds, dotted keys, inline tables, arrays of tables and implicit parents. `TestGeneratorCoverage` fails if any of 26 such features stops appearing. `testdata/oracle.py` is a 70-line tomllib wrapper that prints tagged JSON.

## Run and test

```sh
go test ./...                                        # unit tests + tomllib differential (skipped without python3 >= 3.11)
FURLONG_DIFF_N=20000 go test -run Differential -v .  # the larger run quoted above
go test -run '^$' -fuzz FuzzDecode -fuzztime 20s .   # native fuzzing
sh web/build.sh                                      # demo into web/dist (needs only Go)
```

Set `FURLONG_REQUIRE_ORACLE=1` to fail instead of skip when Python is missing, and `FURLONG_PYTHON` to choose the interpreter. CI runs vet, the tests with the differential at its default size (against Python 3.14, which the workflow installs), a 20-second fuzz run and the demo build on ubuntu-latest and macos-15, each with Go 1.23 (the version in `go.mod`) and the latest stable Go. `web/build.sh` takes `wasm_exec.js` from `lib/wasm` of the Go root, or from `misc/wasm` on Go 1.23.

## Limitations

- **TOML 1.0 only.** Nothing from TOML 1.1: no `\e` or `\xHH`, no newlines or trailing commas in inline tables, seconds are required.
- **One oracle.** Agreement with tomllib is evidence, not proof; where both share a reading of the spec, the tests cannot see it. The official toml-test suite has not been run against furlong.
- **Deliberate differences from tomllib:** integers outside the signed 64-bit range are errors; year `0000` is accepted.
- **Choices shared with tomllib** that other decoders make differently: a leading byte order mark is rejected; a seconds value of `60` is rejected although RFC 3339 allows leap seconds; CRLF inside multi-line strings is decoded as LF; dotted keys may add to a table that so far exists only as the implicit parent of a header.
- **Fractional seconds** beyond nanoseconds are truncated in `Datetime` (the spelling survives in `Raw`), and the differential only compares to microseconds because tomllib truncates there.
- **Memory.** A tree is still much larger than its text: up to 85 bytes of heap per input byte for the worst shape found, and up to 170 MiB for a document that stays just inside the default limits. Callers reading untrusted input should pass smaller `Limits`. The limits reject large but legitimate files too: more than 16 MiB or 1,048,576 values needs `DecodeWithLimits`, and nothing over 2 GiB can be decoded. `MaxDepth` is a constant, not an option. `Line` and `Col` are `int32` and the `Datetime` fields are `int8`, `int16` and `int32`, which costs conversions in calling code.
- **Go versions.** `go.mod` declares Go 1.23 and the code uses no language feature or standard library API newer than that (checked against the `api/go1.24.txt` to `go1.27.txt` lists of the toolchain), but only Go 1.27.3 has actually compiled and run it. The CI matrix that tests 1.23 has not run yet.
- **Editing is small on purpose.** Only `Set` and `Delete`. Keys inside inline tables or inside arrays of tables are refused. New values are always written inline on one line. There is no API to read or write comments. Deleting a statement also removes a comment on the same line and leaves comments above it. A new key in a file whose root table has no keys yet is inserted at the very top, above any leading comment. Deleting a table removes the comments between its statements and keeps the ones after its last statement. Every edit clones the tree and parses the whole document again, so one edit costs time in proportion to the document (measured: 32 ms on 256 KiB, 135 ms on 1 MiB) and many edits to a large file are slow.
- **Encoder.** No multi-line strings, no comments, and no layout options. Plain values are written before sub-tables, so a decode and encode can reorder keys (never values). There are no `Marshaler`/`TextUnmarshaler` hooks. A `time.Time` with a year outside 0 to 9999 or a UTC offset that is not whole minutes is an error.
- **Unmarshal.** Unknown keys are ignored and there is no strict mode. A TOML integer may be stored into a Go float only when the float holds it exactly (up to 2^53, or 2^24 for `float32`); a float stored into `float32` is rounded to the nearest `float32`. When an embedded struct and the outer struct have a field for the same key, `Marshal` writes the outer one but `Unmarshal` fills both, and two embedded structs with the same key are not treated as ambiguous: the first is written.
- No streaming decoder, and no benchmarks: speed was not a goal and has not been compared with other libraries.
- The WebAssembly demo is a 2.9 MB download because it carries the Go runtime.
- Fuzzing so far is short runs only (tens of seconds). The fuzz corpus holds small documents, so the size and value limits are covered by unit tests, not by fuzzing.

## License

MIT. See [LICENSE](LICENSE).
