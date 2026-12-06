package furlong_test

import (
	"fmt"
	"time"

	"github.com/VideoGameOutlaw/furlong"
)

func ExampleDocument_Set() {
	src := []byte(`# Service settings
[server]
host = "localhost"   # change me
port = 8080

[owner]
"full name" = "Ada"
`)
	doc, err := furlong.ParseDocument(src)
	if err != nil {
		panic(err)
	}
	doc.Set("server.port", 9090)
	doc.Set("server.tls", true)
	doc.Delete(`owner."full name"`)
	fmt.Print(string(doc.Bytes()))
	// Output:
	// # Service settings
	// [server]
	// host = "localhost"   # change me
	// port = 9090
	// tls = true
	//
	// [owner]
}

func ExampleUnmarshal() {
	var cfg struct {
		Title  string
		Server struct {
			Port    uint16    `toml:"port"`
			Started time.Time `toml:"started"`
		} `toml:"server"`
	}
	data := []byte("title = 'demo'\n[server]\nport = 0x1F90\nstarted = 2024-02-29T12:00:00+01:00\n")
	if err := furlong.Unmarshal(data, &cfg); err != nil {
		panic(err)
	}
	fmt.Println(cfg.Title, cfg.Server.Port, cfg.Server.Started.UTC().Format(time.RFC3339))
	out, _ := furlong.Marshal(cfg)
	fmt.Print(string(out))
	// Output:
	// demo 8080 2024-02-29T11:00:00Z
	// Title = "demo"
	//
	// [server]
	// port = 8080
	// started = 2024-02-29T12:00:00+01:00
}

func ExampleDecode() {
	_, err := furlong.Decode([]byte("[a]\nx = 1\n[a]\n"))
	fmt.Println(err)
	root, _ := furlong.Decode([]byte("mask = 0xDEAD_BEEF\nday = 1979-05-27"))
	mask, day := root.Get("mask"), root.Get("day")
	fmt.Println(mask.Kind, mask.Int, mask.Raw, "|", day.Kind, day.Time.Year, day.Line, day.Col)
	// Output:
	// toml: line 3, column 1: table "a" is defined twice
	// integer 3735928559 0xDEAD_BEEF | date-local 1979 2 7
}
