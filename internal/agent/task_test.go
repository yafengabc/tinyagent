package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yafengabc/tinyagent/internal/config"
)

func TestAcceptanceCommandNormalization(t *testing.T) {
	if got := acceptanceCommand("go test ./... 全部通过（含 e2e）"); got != "go test ./..." {
		t.Fatalf("got %q", got)
	}
	if got := acceptanceCommand("go vet ./... 无输出"); got != "go vet ./..." {
		t.Fatalf("got %q", got)
	}
	if looksLikeCommand("MCP stdio 完成 initialize + tools/list") {
		t.Fatal("description should not look like a command")
	}
	if !looksLikeCommand("go build ./...") {
		t.Fatal("go command should look like a command")
	}
}

func TestMaxRunDuration(t *testing.T) {
	t.Setenv("TA_MAX_HOURS", "")
	if got := maxRunDuration(); got != 8*time.Hour {
		t.Fatalf("default = %v", got)
	}
	t.Setenv("TA_MAX_HOURS", "12")
	if got := maxRunDuration(); got != 12*time.Hour {
		t.Fatalf("hours = %v", got)
	}
	t.Setenv("TA_MAX_HOURS", "90m")
	if got := maxRunDuration(); got != 90*time.Minute {
		t.Fatalf("duration = %v", got)
	}
}

func TestPlannerRetriesWhenEmpty(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"content":""}}],"usage":{"prompt_tokens":10,"completion_tokens":0}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"goal\":\"g\",\"acceptance\":[\"go build ./...\"],\"todos\":[{\"title\":\"a\"},{\"title\":\"b\"}]}"}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`)
	}))
	defer srv.Close()

	cfg := &config.Config{
		Default:   "test",
		Providers: map[string]*config.Provider{"test": {BaseURL: srv.URL, Model: "test", MaxTokens: 1000}},
		Approval:  "yolo",
	}
	s, err := New(Options{Config: cfg, ProviderName: "test", Workspace: t.TempDir(), Approval: "yolo", ContextWindow: 65536, Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.ensurePlan(context.Background(), "review"); err != nil {
		t.Fatal(err)
	}
	task := s.Store().State.Task
	if task == nil || len(task.Todos) != 2 {
		t.Fatalf("task=%+v", task)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("planner calls=%d, want 2", got)
	}
}

func TestVerifyWindowsHint(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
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
	ok, out := s.runVerify(context.Background(), "ls -1")
	if ok {
		t.Fatalf("expected ls -1 to fail on PowerShell: %s", out)
	}
	if !strings.Contains(out, "PowerShell") {
		t.Fatalf("missing PowerShell hint: %s", out)
	}
}

func TestApplyPlanPreservesDone(t *testing.T) {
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

	todos := func(titles ...string) []any {
		var out []any
		for _, title := range titles {
			out = append(out, map[string]any{"title": title})
		}
		return out
	}
	s.applyPlan(map[string]any{"goal": "g", "todos": todos("a", "b")})
	s.markTodo(map[string]any{"id": "T1", "result": "ok"})

	// Splitting the remaining work must keep the completed TODO.
	s.applyPlan(map[string]any{"goal": "g", "todos": todos("a", "b1", "b2")})
	task := s.Store().State.Task
	if task == nil || len(task.Todos) != 3 {
		t.Fatalf("task=%+v", task)
	}
	if task.Todos[0].Title != "a" || task.Todos[0].Status != "done" {
		t.Fatalf("completed todo lost: %+v", task.Todos)
	}
	if task.Todos[1].Title != "b1" || task.Todos[2].Title != "b2" {
		t.Fatalf("remaining todos=%+v", task.Todos)
	}
}

func TestTodoLabelCompatibility(t *testing.T) {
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

	s.applyPlan(map[string]any{"goal": "g", "todos": []any{
		map[string]any{"title": "T3a 修复 IT"},
		map[string]any{"title": "T3b 修复 LDM"},
	}})
	task := s.Store().State.Task
	if len(task.Todos) != 2 || task.Todos[0].Title != "修复 IT" || task.Todos[0].ID != "T1" {
		t.Fatalf("todos=%+v", task.Todos)
	}

	// Older states kept the label in the title; todo_done must still match it.
	task.Todos[0].Title = "T3a 修复 IT"
	s.markTodo(map[string]any{"id": "T3a", "result": "ok"})
	if task.Todos[0].Status != "done" {
		t.Fatalf("label fallback failed: %+v", task.Todos[0])
	}

	// Exact IDs keep working.
	s.markTodo(map[string]any{"id": "T2", "result": "ok"})
	if task.Todos[1].Status != "done" {
		t.Fatalf("exact ID failed: %+v", task.Todos[1])
	}
}
