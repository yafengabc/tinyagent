package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yafengabc/tinyagent/internal/config"
)

func TestSessionToolLoopAndUsage(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			chunk := map[string]any{
				"choices": []any{map[string]any{
					"delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0, "id": "c1", "type": "function",
							"function": map[string]any{
								"name":      "write",
								"arguments": `{"path":"hello.txt","content":"hi\n"}`,
							},
						}},
					},
				}},
			}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", b)
		} else {
			chunk := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}}}}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fmt.Fprintf(w, "data: %s\n\n", `{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25,"prompt_tokens_details":{"cached_tokens":10}}}`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	stream := true
	cfg := &config.Config{
		Default: "test",
		Providers: map[string]*config.Provider{
			"test": {BaseURL: srv.URL, Model: "test", MaxTokens: 100, StreamUsage: &stream},
		},
		Approval: "yolo",
		MaxTurns: 4,
	}
	s, err := New(Options{Config: cfg, ProviderName: "test", Workspace: dir, Approval: "yolo", ContextWindow: 65536})
	if err != nil {
		t.Fatal(err)
	}
	s.Submit("write hello")
	var final string
	for ev := range s.Events() {
		if ev.Type == EvDone {
			final = ev.Text
		}
		if ev.Type == EvTurnEnd {
			break
		}
	}
	if final != "ok" {
		t.Fatalf("final = %q", final)
	}
	data, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hi\n" {
		t.Fatalf("file = %q", data)
	}
	snap := s.Snapshot()
	if snap.Usage.Input != 40 || snap.Usage.Output != 10 || snap.Usage.Requests != 2 {
		t.Fatalf("usage = %+v", snap.Usage)
	}
	if snap.Usage.Cached != 20 {
		t.Fatalf("cached = %d", snap.Usage.Cached)
	}

	// A fresh process with --continue must recover history and usage.
	s2, err := New(Options{Config: cfg, ProviderName: "test", Workspace: dir, Continue: true, Approval: "yolo", ContextWindow: 65536})
	if err != nil {
		t.Fatal(err)
	}
	snap2 := s2.Snapshot()
	if snap2.Usage.Input != 40 || snap2.Usage.Requests != 2 {
		t.Fatalf("continued usage = %+v", snap2.Usage)
	}
	if len(s2.History()) == 0 {
		t.Fatal("continued session has no in-memory history")
	}
	if s2.Store().Meta.Messages != len(s2.History()) {
		t.Fatalf("meta message count=%d history=%d", s2.Store().Meta.Messages, len(s2.History()))
	}
}
