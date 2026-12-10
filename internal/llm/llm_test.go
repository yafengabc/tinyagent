package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yafengabc/tinyagent/internal/config"
)

func TestStreamContentAndUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"你好\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"世界\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":4,\"total_tokens\":14,\"prompt_tokens_details\":{\"cached_tokens\":6}}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p := &config.Provider{BaseURL: srv.URL, Model: "test", MaxTokens: 100}
	c := NewClient(p, "sid")
	var got strings.Builder
	res, err := c.Stream(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, func(s string) { got.WriteString(s) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "你好世界" || res.Content != "你好世界" {
		t.Fatalf("content = %q / %q", got.String(), res.Content)
	}
	if res.Usage == nil || res.Usage.PromptTokens != 10 || res.Usage.Cached() != 6 {
		t.Fatalf("usage = %+v", res.Usage)
	}
}

func TestStreamReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"先想\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"一下\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"答案\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	p := &config.Provider{BaseURL: srv.URL, Model: "test", MaxTokens: 100}
	c := NewClient(p, "sid")
	var reasoning strings.Builder
	res, err := c.Stream(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, nil, func(s string) { reasoning.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Reasoning != "先想一下" || reasoning.String() != "先想一下" {
		t.Fatalf("reasoning=%q callback=%q", res.Reasoning, reasoning.String())
	}
	if res.Content != "答案" {
		t.Fatalf("content=%q", res.Content)
	}
}

func TestStreamToolCallFragments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"function\":{\"name\":\"edit\",\"arguments\":\"{\\\"path\\\":\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"a.txt\\\"}\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p := &config.Provider{BaseURL: srv.URL, Model: "test", MaxTokens: 100}
	c := NewClient(p, "sid")
	res, err := c.Stream(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Function.Name != "edit" {
		t.Fatalf("calls = %+v", res.ToolCalls)
	}
	if res.ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("args = %q", res.ToolCalls[0].Function.Arguments)
	}
}
