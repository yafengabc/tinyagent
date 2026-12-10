package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
)

// A reasoning model that spends the whole max_tokens budget on reasoning
// returns an empty content and no tool calls. This used to be treated as a
// finished turn, so the auto loop re-prompted the same TODO forever.
func TestEmptyModelReplyStops(t *testing.T) {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := map[string]any{"choices": []any{map[string]any{
			"delta":         map[string]any{"reasoning_content": "thinking..."},
			"finish_reason": "length",
		}}}
		b, _ := json.Marshal(chunk)
		fmt.Fprintf(w, "data: %s\n\n", b)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg := &config.Config{
		Default:   "test",
		Providers: map[string]*config.Provider{"test": {BaseURL: srv.URL, Model: "test", MaxTokens: 100}},
		Approval:  "yolo",
		MaxTurns:  10,
	}
	s, err := New(Options{Config: cfg, ProviderName: "test", Workspace: t.TempDir(), Approval: "yolo", ContextWindow: 65536})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	s.Submit("do something")
	var errText string
	for ev := range s.Events() {
		if ev.Type == EvError {
			errText = ev.Text
		}
		if ev.Type == EvTurnEnd {
			break
		}
	}
	if !strings.Contains(errText, "空响应") {
		t.Fatalf("err=%q requests=%d", errText, n)
	}
	if n > 3 {
		t.Fatalf("too many requests: %d", n)
	}
}

func TestSanitizeHistory(t *testing.T) {
	in := []llm.Message{
		{Role: "user", Content: "a"},
		{Role: "assistant"},
		{Role: "user", Content: "a"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1"}}},
		{Role: "user", Content: "b"},
	}
	out := sanitizeHistory(in)
	if len(out) != 3 {
		t.Fatalf("len=%d %+v", len(out), out)
	}
	if out[0].Content != "a" || len(out[1].ToolCalls) != 1 || out[2].Content != "b" {
		t.Fatalf("out=%+v", out)
	}
}
