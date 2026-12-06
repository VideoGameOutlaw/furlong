//go:build js && wasm

// Command furlong-wasm exposes the decoder to a web page as the global
// function furlongDecode(text), which returns either
// {ok: true, json} or {ok: false, line, col, offset, message}.
package main

import (
	"errors"
	"syscall/js"

	"github.com/VideoGameOutlaw/furlong"
)

func decode(_ js.Value, args []js.Value) any {
	if len(args) != 1 || args[0].Type() != js.TypeString {
		return map[string]any{"ok": false, "line": 1, "col": 1, "offset": 0, "message": "furlongDecode needs one string"}
	}
	v, err := furlong.Decode([]byte(args[0].String()))
	if err == nil {
		return map[string]any{"ok": true, "json": string(v.TaggedJSON("  "))}
	}
	out := map[string]any{"ok": false, "line": 1, "col": 1, "offset": 0, "message": err.Error()}
	var pe *furlong.ParseError
	if errors.As(err, &pe) {
		out["line"], out["col"], out["offset"], out["message"] = pe.Line, pe.Col, pe.Offset, pe.Msg
	}
	return out
}

func main() {
	js.Global().Set("furlongDecode", js.FuncOf(decode))
	if ready := js.Global().Get("furlongReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {}
}
