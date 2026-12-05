package main

import (
	"go/format"
	"os"
	"path/filepath"
	"testing"
)

// The committed tool table must be what the generator makes from the spec, so
// an API change cannot ship without its MCP tool.
func TestCommittedToolsMatchSpec(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tools_gen.go")
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	os.Args = []string{"mcp-gen", "../../api/openapi.yaml", out}
	main()

	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got, err := format.Source(raw)
	if err != nil {
		t.Fatalf("generated code does not parse: %v", err)
	}
	want, err := os.ReadFile("../../internal/mcptools/tools_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("internal/mcptools/tools_gen.go is stale: run `make mcp-tools`")
	}
}
