package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yafengabc/tinyagent/internal/mcp"
)

func registerMCP(add func(*Tool)) {
	add(&Tool{
		Name: "mcp_tools",
		Desc: "列出已配置的 MCP server 工具。server 为空时列出全部；full=true 时附带参数 schema。",
		Params: obj(map[string]any{
			"server": prop("string", "MCP server 名称，默认全部"),
			"full":   prop("boolean", "是否显示 inputSchema，默认 false"),
		}),
		Run: runMCPTools,
	})
	add(&Tool{
		Name: "mcp_call",
		Desc: "调用 MCP server 的工具；args 是工具参数对象。",
		Params: obj(map[string]any{
			"server": prop("string", "MCP server 名称"),
			"tool":   prop("string", "工具名，例如 dasm_info"),
			"args":   map[string]any{"type": "object", "additionalProperties": true, "description": "工具参数"},
		}, "server", "tool"),
		Run: runMCPCall,
	})
}

func runMCPTools(ctx context.Context, args map[string]any, env *Env) (string, error) {
	if env.MCP == nil {
		return "", fmt.Errorf("ERR: no MCP servers configured")
	}
	server := toStr(args["server"])
	full := toBool(args["full"], false)
	if server != "" {
		tools, err := env.MCP.List(ctx, server)
		if err != nil {
			return "", err
		}
		return formatMCPTools(server, tools, full), nil
	}
	all, err := env.MCP.ListAll(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, name := range env.MCP.Servers() {
		b.WriteString(formatMCPTools(name, all[name], full))
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String()), nil
}

func formatMCPTools(server string, tools []mcp.ToolInfo, full bool) string {
	var b strings.Builder
	b.WriteString("[mcp] " + server + "\n")
	for _, t := range tools {
		b.WriteString("- " + t.Name)
		if t.Description != "" {
			b.WriteString(": " + clipText(t.Description, 160))
		}
		b.WriteString("\n")
		if full && len(t.InputSchema) > 0 {
			b.WriteString("  schema: " + clipText(string(t.InputSchema), 600) + "\n")
		}
	}
	return b.String()
}

func clipText(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func runMCPCall(ctx context.Context, args map[string]any, env *Env) (string, error) {
	if env.MCP == nil {
		return "", fmt.Errorf("ERR: no MCP servers configured")
	}
	server := strings.TrimSpace(toStr(args["server"]))
	tool := strings.TrimSpace(toStr(args["tool"]))
	if server == "" || tool == "" {
		return "", fmt.Errorf("ERR: server and tool are required")
	}
	callArgs := map[string]any{}
	switch v := args["args"].(type) {
	case map[string]any:
		callArgs = v
	case string:
		if strings.TrimSpace(v) != "" {
			if err := json.Unmarshal([]byte(v), &callArgs); err != nil {
				return "", fmt.Errorf("ERR: args must be a JSON object: %w", err)
			}
		}
	}
	out, err := env.MCP.Call(ctx, server, tool, callArgs)
	if err != nil {
		return "", err
	}
	return out, nil
}
