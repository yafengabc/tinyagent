package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yafengabc/tinyagent/internal/config"
)

type ToolInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type Manager struct {
	workspace string
	cfg       map[string]config.MCPServer
	mu        sync.Mutex
	clients   map[string]*client
}

func NewManager(cfg map[string]config.MCPServer, workspace string) *Manager {
	return &Manager{workspace: workspace, cfg: cfg, clients: map[string]*client{}}
}

func (m *Manager) Enabled() bool { return len(m.cfg) > 0 }

func (m *Manager) Servers() []string {
	names := make([]string, 0, len(m.cfg))
	for name := range m.cfg {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (m *Manager) client(name string) (*client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.clients[name]; c != nil {
		return c, nil
	}
	cfg, ok := m.cfg[name]
	if !ok {
		return nil, fmt.Errorf("unknown MCP server %q", name)
	}
	c := &client{name: name, cfg: cfg, workspace: m.workspace}
	m.clients[name] = c
	return c, nil
}

func (m *Manager) List(ctx context.Context, server string) ([]ToolInfo, error) {
	c, err := m.client(server)
	if err != nil {
		return nil, err
	}
	return c.list(ctx)
}

func (m *Manager) ListAll(ctx context.Context) (map[string][]ToolInfo, error) {
	out := map[string][]ToolInfo{}
	for _, name := range m.Servers() {
		tools, err := m.List(ctx, name)
		if err != nil {
			out[name] = []ToolInfo{{Name: "ERROR", Description: err.Error()}}
			continue
		}
		out[name] = tools
	}
	return out, nil
}

func (m *Manager) Call(ctx context.Context, server, tool string, args map[string]any) (string, error) {
	c, err := m.client(server)
	if err != nil {
		return "", err
	}
	return c.call(ctx, tool, args)
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.clients {
		c.close()
	}
	m.clients = map[string]*client{}
}

type client struct {
	name      string
	cfg       config.MCPServer
	workspace string

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
	nextID  int
	started bool
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func (c *client) startLocked(ctx context.Context) error {
	if c.started {
		return nil
	}
	command := c.cfg.Command
	if command == "" {
		return fmt.Errorf("MCP server %s: empty command", c.name)
	}
	if !filepath.IsAbs(command) && strings.ContainsAny(command, `/\`) {
		command = filepath.Join(c.workspace, command)
	}
	cmd := exec.Command(command, c.cfg.Args...)
	dir := c.cfg.Cwd
	if dir == "" {
		dir = c.workspace
	} else if !filepath.IsAbs(dir) {
		dir = filepath.Join(c.workspace, dir)
	}
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for k, v := range c.cfg.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stderr = io.Discard
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	c.cmd = cmd
	c.stdin = stdin
	c.scanner = bufio.NewScanner(stdout)
	c.scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	c.started = true

	if _, err := c.requestLocked(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "TinyAgent", "version": "0.1"},
	}); err != nil {
		c.closeLocked()
		return err
	}
	if err := c.notifyLocked("notifications/initialized", map[string]any{}); err != nil {
		c.closeLocked()
		return err
	}
	return nil
}

func (c *client) requestLocked(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := c.startLocked(ctx); err != nil {
		return nil, err
	}
	c.nextID++
	id := c.nextID
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if err := c.writeLocked(msg); err != nil {
		return nil, err
	}
	timer := time.AfterFunc(2*time.Minute, func() {
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	})
	defer timer.Stop()
	for c.scanner.Scan() {
		line := strings.TrimSpace(c.scanner.Text())
		if line == "" {
			continue
		}
		var resp rpcResponse
		if json.Unmarshal([]byte(line), &resp) != nil {
			continue
		}
		if resp.Method != "" {
			continue // notification
		}
		if string(resp.ID) != fmt.Sprintf("%d", id) {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("MCP %s: %s", method, resp.Error.Message)
		}
		return resp.Result, nil
	}
	c.started = false
	if err := c.scanner.Err(); err != nil {
		return nil, fmt.Errorf("MCP %s read: %w", c.name, err)
	}
	return nil, fmt.Errorf("MCP %s: server closed", c.name)
}

func (c *client) notifyLocked(method string, params any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	return c.writeLocked(msg)
}

func (c *client) writeLocked(v any) error {
	if c.stdin == nil {
		return fmt.Errorf("MCP %s: not running", c.name)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := c.stdin.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}

func (c *client) list(ctx context.Context) ([]ToolInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, err := c.requestLocked(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []ToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Tools, nil
}

func (c *client) call(ctx context.Context, tool string, args map[string]any) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, err := c.requestLocked(ctx, "tools/call", map[string]any{
		"name":      tool,
		"arguments": args,
	})
	if err != nil {
		return "", err
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, part := range res.Content {
		if part.Type == "text" {
			b.WriteString(part.Text)
		}
	}
	text := b.String()
	if res.IsError {
		return "", fmt.Errorf("MCP tool %s: %s", tool, text)
	}
	return text, nil
}

func (c *client) closeLocked() {
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_, _ = c.cmd.Process.Wait()
	}
	c.cmd = nil
	c.stdin = nil
	c.scanner = nil
	c.started = false
}

func (c *client) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeLocked()
}
