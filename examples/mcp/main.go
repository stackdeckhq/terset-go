// An MCP server that returns records as Terset text.
//
// Run it from this folder with: go run .
package main

import (
	"context"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	terset "github.com/stackdeckhq/terset-go"
)

type InventoryInput struct {
	Warehouse string `json:"warehouse" jsonschema:"Warehouse name, such as east or west."`
}

type Item struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}

var stock = map[string][]Item{
	"east": {{"A-100", 2}, {"B-220", 5}},
	"west": {{"C-310", 0}},
}

// inventory returns nil for the typed output, so the result has no
// structuredContent and the host gets one copy of the records.
func inventory(_ context.Context, _ *mcp.CallToolRequest, in InventoryInput) (*mcp.CallToolResult, any, error) {
	rows := stock[in.Warehouse]
	if rows == nil {
		rows = []Item{}
	}
	res, err := terset.MarshalWithRules(rows)
	if err != nil {
		return nil, nil, err
	}
	out := res.Text
	if res.Rules != "" {
		out = res.Rules + "\n" + res.Text
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out}}}, nil, nil
}

func newServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "stock", Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "inventory", Description: "List stock levels for a warehouse."}, inventory)
	return server
}

func main() {
	if err := newServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
