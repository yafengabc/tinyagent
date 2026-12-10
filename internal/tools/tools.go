package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
	"github.com/yafengabc/tinyagent/internal/mcp"
	"github.com/yafengabc/tinyagent/internal/safe"
	"github.com/yafengabc/tinyagent/internal/store"
	"github.com/yafengabc/tinyagent/internal/web"
)

type Caps struct {
	ReadLines    int
	ReadBytes    int
	BashLines    int
	BashBytes    int
	ToolOutBytes int
	GrepMax      int
}

func CapsFor(window int) Caps {
	switch {
	case window <= 65536:
		return Caps{ReadLines: 300, ReadBytes: 16 << 10, BashLines: 200, BashBytes: 16 << 10, ToolOutBytes: 8 << 10, GrepMax: 60}
	case window <= 131072:
		return Caps{ReadLines: 800, ReadBytes: 32 << 10, BashLines: 400, BashBytes: 32 << 10, ToolOutBytes: 16 << 10, GrepMax: 100}
	case window <= 262144:
		return Caps{ReadLines: 1200, ReadBytes: 48 << 10, BashLines: 600, BashBytes: 48 << 10, ToolOutBytes: 24 << 10, GrepMax: 150}
	case window <= 524288:
		return Caps{ReadLines: 1600, ReadBytes: 64 << 10, BashLines: 800, BashBytes: 64 << 10, ToolOutBytes: 32 << 10, GrepMax: 200}
	default:
		return Caps{ReadLines: 2400, ReadBytes: 96 << 10, BashLines: 1000, BashBytes: 96 << 10, ToolOutBytes: 48 << 10, GrepMax: 300}
	}
}

type Env struct {
	WS       *safe.Workspace
	Provider *config.Provider
	Memory   *store.Memory
	MCP      *mcp.Manager
	Web      *web.Client
	Caps     Caps
	Timeout  time.Duration
}

type Tool struct {
	Name    string
	Desc    string
	Params  map[string]any
	Preview func(ctx context.Context, args map[string]any, env *Env) (string, error)
	Run     func(ctx context.Context, args map[string]any, env *Env) (string, error)
	Risky   func(args map[string]any) bool
}

type Registry struct {
	tools map[string]*Tool
	order []string
}

func New(caps Caps, profile string) *Registry {
	r := &Registry{tools: map[string]*Tool{}}
	add := func(t *Tool) {
		r.tools[t.Name] = t
		r.order = append(r.order, t.Name)
	}
	registerFS(add)
	registerGrep(add)
	registerShell(add)
	registerBatch(add)
	registerNote(add)
	registerPlan(add)
	registerDone(add)
	if profile == "full" {
		registerLua(add)
	}
	return r
}

func (r *Registry) EnableMCP() {
	if _, ok := r.tools["mcp_call"]; ok {
		return
	}
	add := func(t *Tool) {
		r.tools[t.Name] = t
		r.order = append(r.order, t.Name)
	}
	registerMCP(add)
}

// EnableWeb adds web_search / web_fetch when web access is configured.
func (r *Registry) EnableWeb() {
	if _, ok := r.tools["web_search"]; ok {
		return
	}
	add := func(t *Tool) {
		r.tools[t.Name] = t
		r.order = append(r.order, t.Name)
	}
	registerWeb(add)
}

func (r *Registry) Get(name string) *Tool {
	return r.tools[name]
}

func (r *Registry) Names() []string {
	out := append([]string(nil), r.order...)
	return out
}

func (r *Registry) Schemas() []llm.ToolDef {
	out := make([]llm.ToolDef, 0, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		out = append(out, llm.ToolDef{
			Type: "function",
			Function: llm.FunctionDef{
				Name:        t.Name,
				Description: t.Desc,
				Parameters:  t.Params,
			},
		})
	}
	return out
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func prop(typ, desc string) map[string]any {
	m := map[string]any{"type": typ}
	if desc != "" {
		m["description"] = desc
	}
	return m
}

func toStr(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case nil:
		return ""
	default:
		return fmt.Sprint(s)
	}
}

func toInt(v any, def int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		var i int
		if _, err := fmt.Sscanf(strings.TrimSpace(n), "%d", &i); err == nil {
			return i
		}
	}
	return def
}

func toBool(v any, def bool) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "true", "1", "yes", "on":
			return true
		case "false", "0", "no", "off":
			return false
		}
	}
	return def
}

func truncateBytes(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf("\n…[truncated, original %d chars]", len(r))
}
