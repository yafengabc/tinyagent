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
)

func TestNoProgressDetection(t *testing.T) {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
			"index": 0, "id": "c1", "type": "function",
			"function": map[string]any{"name": "bash", "arguments": `{"cmd":"echo hi"}`},
		}}}}}}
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
	s.Submit("loop")
	var errText string
	for ev := range s.Events() {
		if ev.Type == EvError {
			errText = ev.Text
		}
		if ev.Type == EvTurnEnd {
			break
		}
	}
	if !strings.Contains(errText, "重复") && !strings.Contains(errText, "无进展") {
		t.Fatalf("err=%q requests=%d", errText, n)
	}
	if n > 5 {
		t.Fatalf("too many requests: %d", n)
	}
}
