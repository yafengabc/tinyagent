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

func TestApprovalAndPreview(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			chunk := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "c1", "type": "function",
				"function": map[string]any{"name": "write", "arguments": `{"path":"x.txt","content":"abc\n"}`},
			}}}}}}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", b)
		} else {
			chunk := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}}}}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := &config.Config{
		Default:   "test",
		Providers: map[string]*config.Provider{"test": {BaseURL: srv.URL, Model: "test", MaxTokens: 100}},
		Approval:  "all",
		MaxTurns:  4,
	}
	s, err := New(Options{Config: cfg, ProviderName: "test", Workspace: dir, Approval: "all", ContextWindow: 65536})
	if err != nil {
		t.Fatal(err)
	}
	s.Submit("write")
	preview, approved := false, false
	for ev := range s.Events() {
		switch ev.Type {
		case EvPreview:
			preview = true
		case EvApproval:
			approved = true
			s.Approve(ev.ID, "yes")
		case EvTurnEnd:
			goto done
		}
	}
done:
	if !preview || !approved {
		t.Fatalf("preview=%v approved=%v", preview, approved)
	}
	data, err := os.ReadFile(filepath.Join(dir, "x.txt"))
	if err != nil || string(data) != "abc\n" {
		t.Fatalf("file=%q err=%v", data, err)
	}
}
