// Command furlong reads TOML on standard input and writes toml-test style
// tagged JSON on standard output. It exits with status 1 on invalid input.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/VideoGameOutlaw/furlong"
)

func main() {
	// One byte past the limit is enough for Decode to report the size error.
	data, err := io.ReadAll(io.LimitReader(os.Stdin, furlong.DefaultMaxBytes+1))
	if err == nil {
		var v *furlong.Value
		if v, err = furlong.Decode(data); err == nil {
			os.Stdout.Write(append(v.TaggedJSON("  "), '\n'))
			return
		}
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
