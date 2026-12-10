package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
)

// Compaction must work without asking the model to write a summary: the
// provider points at an unreachable address, so any model call would fail.
func TestManualCompact(t *testing.T) {
	cfg := &config.Config{
		Default:   "test",
		Providers: map[string]*config.Provider{"test": {BaseURL: "http://127.0.0.1:1", Model: "test"}},
		Approval:  "yolo",
	}
	s, err := New(Options{Config: cfg, ProviderName: "test", Workspace: t.TempDir(), Approval: "yolo", ContextWindow: 65536})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	read := llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
		Type:     "function",
		Function: llm.FunctionCall{Name: "read", Arguments: `{"path":"a.go"}`},
	}}}
	s.mu.Lock()
	s.history = []llm.Message{
		{Role: "user", Content: "first task"},
		read,
		{Role: "tool", Content: "ok"},
		{Role: "assistant", Content: "done"},
		{Role: "user", Content: "second task"},
		{Role: "assistant", Content: "done"},
		{Role: "user", Content: "third task"},
		{Role: "assistant", Content: "done again"},
	}
	s.mu.Unlock()

	before := len(s.History())
	sum, err := s.CompactNow()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sum, "a.go") {
		t.Fatalf("summary=%q", sum)
	}
	h := s.History()
	if len(h) >= before {
		t.Fatalf("history not compacted: before=%d after=%d", before, len(h))
	}
	if !strings.Contains(s.Store().State.Summary, "a.go") {
		t.Fatalf("state summary=%q", s.Store().State.Summary)
	}
	data, err := os.ReadFile(filepath.Join(s.Store().Dir, "summary.md"))
	if err != nil || !strings.Contains(string(data), "a.go") {
		t.Fatalf("summary.md=%q err=%v", data, err)
	}
}
