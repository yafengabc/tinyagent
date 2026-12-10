package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yafengabc/tinyagent/internal/safe"
	"github.com/yafengabc/tinyagent/internal/store"
)

func testEnv(t *testing.T) *Env {
	t.Helper()
	dir := t.TempDir()
	ws, err := safe.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	mem := store.NewMemory(dir)
	if err := mem.Ensure(); err != nil {
		t.Fatal(err)
	}
	return &Env{WS: ws, Memory: mem, Caps: CapsFor(65536)}
}

func TestEditUniqueAndCRLF(t *testing.T) {
	env := testEnv(t)
	p := filepath.Join(env.WS.Root, "a.txt")
	if err := os.WriteFile(p, []byte("one\r\ntwo\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := New(CapsFor(65536), "core")
	tool := r.Get("edit")
	if _, err := tool.Run(context.Background(), map[string]any{"path": "a.txt", "old": "one", "new": "ONE"}, env); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	if string(data) != "ONE\r\ntwo\r\n" {
		t.Fatalf("CRLF not preserved: %q", data)
	}
	// duplicate without all must fail
	if err := os.WriteFile(p, []byte("x\nx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Run(context.Background(), map[string]any{"path": "a.txt", "old": "x", "new": "y"}, env); err == nil {
		t.Fatal("expected duplicate match error")
	}
	if _, err := tool.Run(context.Background(), map[string]any{"path": "a.txt", "old": "x", "new": "y", "all": true}, env); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(p)
	if string(data) != "y\ny\n" {
		t.Fatalf("got %q", data)
	}
}

func TestWriteAppend(t *testing.T) {
	env := testEnv(t)
	r := New(CapsFor(65536), "core")
	tool := r.Get("write")
	if _, err := tool.Run(context.Background(), map[string]any{"path": "a.txt", "content": "one\n"}, env); err != nil {
		t.Fatal(err)
	}
	if _, err := tool.Run(context.Background(), map[string]any{"path": "a.txt", "content": "two\n", "append": true}, env); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(env.WS.Root, "a.txt"))
	if err != nil || string(data) != "one\ntwo\n" {
		t.Fatalf("data=%q err=%v", data, err)
	}
}

func TestBashCommandAlias(t *testing.T) {
	env := testEnv(t)
	r := New(CapsFor(65536), "core")
	out, err := r.Get("bash").Run(context.Background(), map[string]any{"command": "echo hello"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[exit 0]") || !strings.Contains(out, "hello") {
		t.Fatalf("out=%s", out)
	}
}

func TestWebToolsRegistration(t *testing.T) {
	r := New(CapsFor(65536), "core")
	if r.Get("web_search") != nil {
		t.Fatal("web tools should be off by default")
	}
	r.EnableWeb()
	if r.Get("web_search") == nil || r.Get("web_fetch") == nil {
		t.Fatal("web tools not registered")
	}
}

func TestBashScriptingTip(t *testing.T) {
	env := testEnv(t)
	r := New(CapsFor(65536), "core")
	out, err := r.Get("bash").Run(context.Background(), map[string]any{"command": "python --version"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "tools.grep") {
		t.Fatalf("missing PTC tip: %s", out)
	}
	plain, err := r.Get("bash").Run(context.Background(), map[string]any{"command": "echo hi"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "tools.grep") {
		t.Fatalf("unexpected tip for a single command: %s", plain)
	}
}

func TestCapsTiers(t *testing.T) {
	if CapsFor(65536).ReadLines >= CapsFor(1048576).ReadLines {
		t.Fatal("caps should grow with context")
	}
	if CapsFor(1048576).GrepMax < 300 {
		t.Fatalf("large caps: %+v", CapsFor(1048576))
	}
}

func TestGlobAndRead(t *testing.T) {
	env := testEnv(t)
	os.MkdirAll(filepath.Join(env.WS.Root, "src"), 0o755)
	os.WriteFile(filepath.Join(env.WS.Root, "src", "main.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(env.WS.Root, "src", "main_test.go"), []byte("package main\n"), 0o644)
	r := New(CapsFor(65536), "core")
	out, err := r.Get("glob").Run(context.Background(), map[string]any{"pattern": "**/*.go"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "src/main.go") || !strings.Contains(out, "src/main_test.go") {
		t.Fatalf("got %s", out)
	}
	out, err = r.Get("read").Run(context.Background(), map[string]any{"path": "src/main.go"}, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "1| package main") {
		t.Fatalf("got %s", out)
	}
}
