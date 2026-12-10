package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/yafengabc/tinyagent/internal/config"
)

func TestAutoTaskLoop(t *testing.T) {
	var mu sync.Mutex
	n := 0
	send := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"goal\":\"demo\",\"acceptance\":[\"echo ok\"],\"todos\":[{\"title\":\"step one\",\"verify\":\"\"},{\"title\":\"step two\",\"verify\":\"\"}]}"}}],"usage":{"prompt_tokens":5,"completion_tokens":5}}`)
			return
		}
		mu.Lock()
		n++
		cur := n
		mu.Unlock()
		switch cur {
		case 1:
			send(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "t1", "type": "function",
				"function": map[string]any{"name": "todo_done", "arguments": `{"id":"T1","result":"ok"}`},
			}}}}}})
		case 3:
			send(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "t2", "type": "function",
				"function": map[string]any{"name": "todo_done", "arguments": `{"id":"T2","result":"ok"}`},
			}}}}}})
		default:
			send(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": fmt.Sprintf("done %d", cur)}}}})
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		Default:   "test",
		Providers: map[string]*config.Provider{"test": {BaseURL: srv.URL, Model: "test", MaxTokens: 100}},
		Approval:  "yolo",
		MaxTurns:  4,
	}
	s, err := New(Options{Config: cfg, ProviderName: "test", Workspace: t.TempDir(), Approval: "yolo", ContextWindow: 65536, Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Submit("do a long task")
	var final string
	for ev := range s.Events() {
		if ev.Type == EvDone {
			final = ev.Text
		}
		if ev.Type == EvTurnEnd {
			break
		}
	}
	if final != "done 4" {
		t.Fatalf("final=%q requests=%d", final, n)
	}
	task := s.Store().State.Task
	if task == nil || len(task.Todos) != 2 {
		t.Fatalf("task=%+v", task)
	}
	for _, todo := range task.Todos {
		if todo.Status != "done" {
			t.Fatalf("todo=%+v", todo)
		}
	}
}
