package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/yafengabc/tinyagent/internal/config"
)

func TestMCPClientListAndCall(t *testing.T) {
	m := NewManager(map[string]config.MCPServer{
		"fake": {
			Command: os.Args[0],
			Args:    []string{"-test.run=TestMCPHelperProcess", "--"},
			Env:     map[string]string{"GO_WANT_MCP_HELPER": "1"},
		},
	}, t.TempDir())
	defer m.Close()

	tools, err := m.List(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 || tools[0].Name != "echo" {
		t.Fatalf("tools=%+v", tools)
	}
	out, err := m.Call(context.Background(), "fake", "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if out != "echo: hi" {
		t.Fatalf("out=%q", out)
	}
	if _, err := m.Call(context.Background(), "fake", "fail", nil); err == nil {
		t.Fatal("expected tool error")
	}
}

func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_HELPER") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		if req.Method == "notifications/initialized" {
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}}
		case "tools/list":
			result = map[string]any{"tools": []any{
				map[string]any{"name": "echo", "description": "echo text", "inputSchema": map[string]any{"type": "object"}},
				map[string]any{"name": "fail", "description": "fail", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			if req.Params.Name == "fail" {
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "boom"}}, "isError": true}
			} else {
				result = map[string]any{"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("echo: %v", req.Params.Arguments["text"])}}}
			}
		default:
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "unknown"}})
			continue
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	os.Exit(0)
}
