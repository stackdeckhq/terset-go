# Terset MCP Go Server Example

A minimal MCP stdio server built with the official [MCP Go SDK](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk/mcp) that returns warehouse stock records as Terset text with fitted reading rules in a single pass via `terset.MarshalWithRules`.

## Prerequisites

- **Go 1.25 or newer** (required by `github.com/modelcontextprotocol/go-sdk`; the core `terset-go` module itself requires Go 1.22+).
- This folder is a separate Go module so the MCP SDK dependencies never enter the core zero-dependency library.

## Verify with the included client/server test

From this directory:

```sh
go test -race -v ./...
```

The test connects an in-memory MCP client to `newServer()`, calls the `inventory` tool for `east`, `west`, and `unknown`, confirms the response has one text block with no `structuredContent`, and decodes the Terset payload back into Go structs.

## Build and run

```sh
go build -o terset-mcp-example .
./terset-mcp-example
```

The server speaks MCP over stdin and stdout (`&mcp.StdioTransport{}`).

## Example MCP host config

Point an MCP host at the compiled binary:

```json
{
  "mcpServers": {
    "stock": {
      "command": "/path/to/terset-mcp-example"
    }
  }
}
```

## Example tool call and response

Tool call:

```json
{
  "name": "inventory",
  "arguments": { "warehouse": "east" }
}
```

Single text content block returned to the model (gaps between cells are tabs):

```text
Tables use tab-separated headers and rows.
[2]
sku	qty
A-100	2
B-220	5
```

Returning `nil` for the typed output parameter omits `structuredContent`, so the host does not forward a second JSON copy of the same records to the model.
