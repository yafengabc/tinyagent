package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yafengabc/tinyagent/internal/llm"
	"github.com/yafengabc/tinyagent/internal/safe"
)

func TestExtractSummaryFacts(t *testing.T) {
	msgs := []llm.Message{
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "write", Arguments: `{"path":"a.go","content":"x"}`}}}},
		{Role: "tool", Content: "ok: wrote a.go"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "bash", Arguments: `{"command":"go test ./..."}`}}}},
		{Role: "tool", Content: "[exit 1]\n--- FAIL: TestA"},
	}
	f := extractSummaryFacts(msgs)
	if len(f.Files) != 1 || f.Files[0] != "a.go" {
		t.Fatalf("files=%+v", f)
	}
	if len(f.Commands) != 1 || f.Commands[0] != "go test ./..." {
		t.Fatalf("commands=%+v", f.Commands)
	}
	if len(f.Errors) == 0 || !strings.Contains(f.Errors[0], "FAIL") {
		t.Fatalf("errors=%+v", f.Errors)
	}
	out := formatSummary(f)
	if !strings.Contains(out, "a.go") || !strings.Contains(out, "go test ./...") {
		t.Fatalf("summary=%s", out)
	}
}

func TestSpillOutput(t *testing.T) {
	dir := t.TempDir()
	ws, err := safe.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("line\n", 1000)
	out := spillOutput(ws, "bash", big, 100)
	if !strings.Contains(out, "full: .agent/tmp/") {
		t.Fatalf("out=%s", out)
	}
	matches, _ := filepath.Glob(filepath.Join(ws.TmpDir, "*bash.txt"))
	if len(matches) == 0 {
		t.Fatal("spill file missing")
	}
	data, _ := os.ReadFile(matches[0])
	if len(data) != len(big) {
		t.Fatalf("spill size=%d want %d", len(data), len(big))
	}
}
