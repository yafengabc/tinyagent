package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLuaReadOnlyToolBridge(t *testing.T) {
	env := testEnv(t)
	if err := os.WriteFile(filepath.Join(env.WS.Root, "a.txt"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := New(CapsFor(65536), "full")
	tool := r.Get("lua")

	out, err := tool.Run(context.Background(), map[string]any{"script": `
local s = tools.read("a.txt")
print(s)
local g = tools.grep_lines("hello", "**/*.txt", 5)
print("hits="..#g)
for _, x in ipairs(g) do print(x) end
local gl = tools.glob("**/*.txt", 5)
print("files="..#gl)
print(tools.raw("a.txt"))
print(tools.bash("echo hi"))
`}, env)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hello", "world", "a.txt", "hits=1", "files=1", "hi"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}

	// Read-only scripts must not be executed during Preview.
	pv, err := tool.Preview(context.Background(), map[string]any{"script": `print(tools.read("a.txt"))`}, env)
	if err != nil {
		t.Fatal(err)
	}
	if pv != "" {
		t.Fatalf("read-only preview should be empty, got %q", pv)
	}

	if _, err := tool.Run(context.Background(), map[string]any{"script": `tools.bash("rm -rf .")`}, env); err == nil {
		t.Fatal("expected write bash to be rejected")
	}
}

func TestLuaStagedWriteAndJail(t *testing.T) {
	env := testEnv(t)
	r := New(CapsFor(65536), "full")
	tool := r.Get("lua")
	args := map[string]any{"script": `fs.write("out.txt", "hello\n"); print("staged")`}
	preview, err := tool.Preview(context.Background(), args, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview, "+hello") || !strings.Contains(preview, "staged") {
		t.Fatalf("preview = %s", preview)
	}
	if _, err := os.Stat(filepath.Join(env.WS.Root, "out.txt")); !os.IsNotExist(err) {
		t.Fatal("preview must not write")
	}
	if _, err := tool.Run(context.Background(), args, env); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(env.WS.Root, "out.txt"))
	if err != nil || string(data) != "hello\n" {
		t.Fatalf("got %q, %v", data, err)
	}
	if _, err := tool.Run(context.Background(), map[string]any{"script": `fs.write("../escape.txt", "x")`}, env); err == nil {
		t.Fatal("expected jail error")
	}
}
