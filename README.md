# Terset for Go

The official Go module for [Terset](https://terset.dev), a compact text format for JSON records in LLM prompts. Same data, fewer input tokens.

- **Zero dependencies.** Standard library only. Go 1.22 and up.
- **Same bytes as the other packages.** The tests run the shared conformance suites and compare the output with the JavaScript, Python and Rust packages.
- **Exact data.** Decoding gives back the same JSON, including key order.

## Install

```sh
go get github.com/stackdeckhq/terset-go
```

## Quick start

```go
package main

import (
	"fmt"
	"log"

	terset "github.com/stackdeckhq/terset-go"
)

type User struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

func main() {
	users := []User{{"u1", "Ada", "admin"}, {"u2", "Ben", "ops"}, {"u3", "Chen", ""}}
	res, err := terset.MarshalWithRules(users)
	if err != nil {
		log.Fatal(err)
	}
	// Send the question, the fitted rules and the data in one user message.
	fmt.Println("Which users have no role?\n\n" + res.Rules + "\n" + res.Text)

	var back []User
	if err := terset.Unmarshal(res.Text, &back); err != nil {
		log.Fatal(err)
	}
}
```

## Encode and decode

| Function | Use |
| --- | --- |
| `Marshal`, `MarshalWithRules`, `Unmarshal` | Go structs, slices and maps, with `json` tags |
| `EncodeJSON`, `EncodeJSONWithRules`, `DecodeJSON` | JSON bytes (rejects integer literals outside the IEEE 754 safe range) |
| `ParseJSON`, `Encode`, `Decode` | A `Value`, which keeps object key order and IEEE 754 binary64 numbers |
| `EncodeWith` | A given format, or the readable profile |
| `RulesFor` | Only the reading rules that this text needs |
| `EncodeWithRules` | The text and its rules in one pass |
| `StaticRules` | One rule set for a cached system prompt |

The root must be an object or an array. Numbers are IEEE 754 binary64, as in JavaScript. `Marshal` returns an error for an integer that binary64 cannot hold exactly, such as `9007199254740993`, and `EncodeJSON` returns an error for raw JSON integer literals (no decimal point or exponent) outside the IEEE 754 safe integer range (`-(2^53 - 1)` to `2^53 - 1`), so large IDs are never silently rounded. Send large IDs as strings, for example with a `json:",string"` tag. `ParseJSON` parses JSON numbers as binary64 directly. `Marshal` and `Unmarshal` also return an error for text that is not valid UTF-8.

`Decode` accepts canonical text only. A wrong row or cell count, or a broken row, returns an error. These checks cover structure only. An edited cell that is still valid, or a cut that leaves valid text (`a: 12` to `a: 1`), decodes without an error. When integrity matters, check the length or add a checksum.

## Let the model write records

`WritePrompt` asks the model for plain rows. `ReadRows` checks them.

```go
columns := []terset.WriteColumn{
	{Path: "id", Type: terset.ColumnString},
	{Path: "qty", Type: terset.ColumnNumber},
}
prompt, err := terset.WritePrompt(columns, nil) // the system message
// ...
rows, err := terset.ReadRows(answer, columns, nil)
```

To read an answer while it streams, use `NewRowScanner`. Its rows are provisional: keep them only after `Next` returns `false` and `Err` returns `nil`.

## Append-only logs

A Terset Log grows at the end and never changes earlier bytes, so prompt caches keep working.

```go
text, err := terset.CreateLog(columns, nil)
text, err = terset.AppendLog(text, records)
recent, err := terset.SliceLog(text, terset.LogSlice{Kind: terset.SliceTail, Count: 20})
```

`AppendLog` checks the whole log each time. For a trusted session, call `ReadLog` once, then write each `FormatLogRow` line plus a newline.

## Errors

Use `errors.As` with `*terset.Error` and its `Kind`, or with `*terset.LogError` and its `Code`.

## MCP server

[examples/mcp](examples/mcp) returns records from a tool built with the official MCP Go SDK. It is a separate module, so its dependencies never reach yours.

## Development

The tests need a checkout of [stackdeckhq/terset](https://github.com/stackdeckhq/terset) next to this folder, or its path:

```sh
TERSET_REPO_DIR=/path/to/terset TERSET_CONFORMANCE_DIR=/path/to/terset/conformance go test -race ./...
```

The comparison with the other packages also needs Node 24, Python 3.10 or later and `rustc`. Without the checkout or a tool, those tests are skipped.

## More

- [Documentation](https://terset.dev/docs)
- [Format specification](https://github.com/stackdeckhq/terset/blob/main/packages/terset/SPEC.md)
- [Go reference](https://pkg.go.dev/github.com/stackdeckhq/terset-go)

MIT licensed. See [LICENSE](LICENSE).
