package main

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	terset "github.com/stackdeckhq/terset-go"
)

// A real client calls the tool through the protocol.
func TestInventory(t *testing.T) {
	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server, err := newServer().Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	for warehouse, want := range map[string][]Item{"east": stock["east"], "west": stock["west"], "unknown": {}} {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{
			Name: "inventory", Arguments: map[string]any{"warehouse": warehouse},
		})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError || result.StructuredContent != nil || len(result.Content) != 1 {
			t.Fatalf("%s: want one text block and no structured content, got %+v", warehouse, result)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		expected, err := terset.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		rules, err := terset.RulesFor(expected)
		if err != nil {
			t.Fatal(err)
		}
		if rules != "" {
			var ok bool
			if text, ok = strings.CutPrefix(text, rules+"\n"); !ok {
				t.Fatalf("%s: the rules are missing from %q", warehouse, text)
			}
		}
		got := []Item{}
		if err := terset.Unmarshal(text, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", warehouse, got, want)
		}
	}
}
