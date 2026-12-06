"use strict";

const examples = {
  "Tour of the types": `# Every TOML type, with its spelling kept.
title = "furlong"
escaped = "tab\\there, \\u00e9, \\U0001F600"
literal = 'C:\\Users\\nobody'
folded = """
The quick brown \\
    fox."""

[numbers]
hex = 0xDEAD_BEEF
octal = 0o755
binary = 0b1101_0110
big = 9_223_372_036_854_775_807
planck = 6.626e-34
special = [inf, -inf, nan, -0.0]

[dates]
offset = 1979-05-27T07:32:00.25-08:00
local = 1979-05-27 07:32:00
day = 1979-05-27
clock = 07:32:00.999999

[[servers]]
name = "alpha"
limits = { cpu = 2, mem.max = "4G" }

[[servers]]
name = "beta"
ports = [
  8000, # primary
  8001,
]
`,
  "Dotted keys and nested tables": `a.b.c = 1
a.b.d = 2
"quoted key".'literal' = true

[x.y.z]
deep = "tables can skip their parents"

[x]
defined = "later"
`,
  "Error: table defined twice": `[server]
host = "localhost"

[client]
retries = 3

[server]
port = 8080
`,
  "Error: extending an inline table": `point = { x = 1, y = 2 }
point.z = 3
`,
  "Error: leading zero": `[build]
jobs = 08
`,
  "Error: bad escape": `greeting = "hello"
path = "C:\\qux"
`,
  "Error: invalid date": `released = 2023-02-29
`,
};

const src = document.getElementById("src");
const back = document.getElementById("back");
const out = document.getElementById("out");
const statusBox = document.getElementById("status");
const picker = document.getElementById("example");
let ready = false;

function paint(err) {
  const lines = src.value.split("\n");
  back.textContent = "";
  lines.forEach((text, i) => {
    const row = document.createElement("div");
    row.className = "row";
    if (err && err.line === i + 1) {
      row.classList.add("err");
      const chars = Array.from(text.replace(/\r$/, ""));
      const col = Math.min(err.col - 1, chars.length);
      const mark = document.createElement("span");
      mark.className = "at";
      mark.textContent = chars[col] === undefined ? " " : chars[col];
      row.append(chars.slice(0, col).join(""), mark, chars.slice(col + 1).join(""));
    } else {
      row.textContent = text === "" ? " " : text;
    }
    back.append(row);
  });
  back.scrollTop = src.scrollTop;
  back.scrollLeft = src.scrollLeft;
}

function update() {
  if (!ready) {
    paint(null);
    return;
  }
  const res = window.furlongDecode(src.value);
  if (res.ok) {
    out.textContent = res.json;
    out.classList.remove("stale");
    statusBox.classList.remove("bad");
    statusBox.textContent = "Valid TOML 1.0";
    paint(null);
  } else {
    out.classList.add("stale");
    statusBox.classList.add("bad");
    statusBox.textContent = `Line ${res.line}, column ${res.col}: ${res.message}`;
    paint(res);
  }
}

for (const name of Object.keys(examples)) {
  picker.append(new Option(name, name));
}
picker.addEventListener("change", () => {
  src.value = examples[picker.value];
  src.scrollTop = 0;
  update();
});
src.addEventListener("input", update);
src.addEventListener("scroll", () => {
  back.scrollTop = src.scrollTop;
  back.scrollLeft = src.scrollLeft;
});
src.value = examples[picker.value];
paint(null);

async function boot() {
  const go = new Go();
  window.furlongReady = () => {
    ready = true;
    update();
  };
  let result;
  try {
    result = await WebAssembly.instantiateStreaming(fetch("furlong.wasm"), go.importObject);
  } catch (e) {
    // Servers without the application/wasm type: fall back to a buffer.
    const bytes = await (await fetch("furlong.wasm")).arrayBuffer();
    result = await WebAssembly.instantiate(bytes, go.importObject);
  }
  go.run(result.instance);
}

boot().catch((e) => {
  statusBox.classList.add("bad");
  statusBox.textContent = "The WebAssembly decoder could not be loaded: " + e.message;
});
