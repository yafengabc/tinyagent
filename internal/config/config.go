package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Provider is an OpenAI-compatible endpoint.
type Provider struct {
	Name          string            `json:"-"`
	BaseURL       string            `json:"base_url"`
	ModelsURL     string            `json:"models_url,omitempty"`
	Model         string            `json:"model"`
	APIKey        string            `json:"api_key,omitempty"`
	APIKeyEnv     string            `json:"api_key_env,omitempty"`
	ContextWindow int               `json:"context_window,omitempty"`
	MaxTokens     int               `json:"max_tokens,omitempty"`
	Temperature   float64           `json:"temperature,omitempty"`
	ToolMode      string            `json:"tool_mode,omitempty"`
	StreamUsage   *bool             `json:"stream_usage,omitempty"`
	TimeoutSec    int               `json:"timeout_sec,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Body          map[string]any    `json:"body,omitempty"`
}

type MCPServer struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Auto    bool              `json:"auto,omitempty"`
}

type Web struct {
	Enabled    bool   `json:"enabled"`
	Provider   string `json:"provider,omitempty"` // auto | tavily | duckduckgo | claw | metaso
	APIKey     string `json:"api_key,omitempty"`
	MetasoKey  string `json:"metaso_key,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

type Config struct {
	Default    string               `json:"default"`
	Providers  map[string]*Provider `json:"providers"`
	MCPServers map[string]MCPServer `json:"mcp_servers,omitempty"`
	Web        Web                  `json:"web,omitempty"`
	Approval   string               `json:"approval"`
	CacheMode  string               `json:"cache_mode"`
	MaxTurns   int                  `json:"max_turns"`
	Theme      string               `json:"theme"`
	Path       string               `json:"-"`
}

func Default() *Config {
	return &Config{
		Default: "opencode-go",
		Providers: map[string]*Provider{
			"opencode-go": {
				BaseURL:       "https://opencode.ai/inference/go/openai/v1",
				ModelsURL:     "https://opencode.ai/inference/go/v1/models",
				Model:         "deepseek-v4.1-flash",
				APIKeyEnv:     "OPENCODE_API_KEY",
				ContextWindow: 131072,
				MaxTokens:     8192,
				Temperature:   0.1,
				Headers: map[string]string{
					"User-Agent": "TinyAgent/0.1",
				},
			},
			"local": {
				BaseURL:       "http://127.0.0.1:11434/v1",
				Model:         "minicpm5-q4km",
				ContextWindow: 32768,
				MaxTokens:     2048,
				Temperature:   0.1,
				ToolMode:      "auto",
			},
		},
		Approval:  "edits",
		CacheMode: "shared",
		MaxTurns:  64,
		Theme:     "light",
		Web:       Web{MaxResults: 5, TimeoutSec: 20},
	}
}

func LastWorkspace() string {
	data, err := os.ReadFile(filepath.Join(Home(), "last_workspace"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func SetLastWorkspace(dir string) error {
	if err := os.MkdirAll(Home(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(Home(), "last_workspace"), []byte(dir), 0o644)
}

func Home() string {
	if h := os.Getenv("TA_HOME"); h != "" {
		return h
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".tinyagent"
	}
	return filepath.Join(h, ".tinyagent")
}

func Load() (*Config, error) {
	c := Default()
	path := filepath.Join(Home(), "config.json")
	if data, err := os.ReadFile(path); err == nil {
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		if err := json.Unmarshal(data, c); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		c.Path = path
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if c.Providers == nil || len(c.Providers) == 0 {
		return nil, fmt.Errorf("config has no providers")
	}
	def := Default()
	for name, p := range c.Providers {
		if p == nil {
			delete(c.Providers, name)
			continue
		}
		p.Name = name
		if d := def.Providers[name]; d != nil {
			if p.BaseURL == "" {
				p.BaseURL = d.BaseURL
			}
			if p.ModelsURL == "" {
				p.ModelsURL = d.ModelsURL
			}
			if p.APIKeyEnv == "" && p.APIKey == "" {
				p.APIKeyEnv = d.APIKeyEnv
			}
			if p.ContextWindow == 0 {
				p.ContextWindow = d.ContextWindow
			}
			if p.MaxTokens == 0 {
				p.MaxTokens = d.MaxTokens
			}
			if p.Temperature == 0 {
				p.Temperature = d.Temperature
			}
			if p.ToolMode == "" {
				p.ToolMode = d.ToolMode
			}
			if p.StreamUsage == nil {
				p.StreamUsage = d.StreamUsage
			}
			if p.TimeoutSec == 0 {
				p.TimeoutSec = d.TimeoutSec
			}
			if len(d.Headers) > 0 {
				if p.Headers == nil {
					p.Headers = map[string]string{}
				}
				for k, v := range d.Headers {
					if _, ok := p.Headers[k]; !ok {
						p.Headers[k] = v
					}
				}
			}
		}
	}
	c.applyEnv()
	if c.Providers[c.Default] == nil {
		for name := range c.Providers {
			c.Default = name
			break
		}
	}
	return c, nil
}

func (c *Config) applyEnv() {
	if v := os.Getenv("TA_PROVIDER"); v != "" {
		c.Default = v
	}
	if v := os.Getenv("TA_APPROVAL"); v != "" {
		c.Approval = v
	}
	if v := os.Getenv("TA_WEB"); v == "1" || v == "true" {
		c.Web.Enabled = true
	}
	if v := os.Getenv("TA_WEB_PROVIDER"); v != "" {
		c.Web.Provider = v
	}
	if v := os.Getenv("TA_WEB_KEY"); v != "" {
		c.Web.APIKey = v
	}
	if v := os.Getenv("TA_METASO_KEY"); v != "" {
		c.Web.MetasoKey = v
	}
	p := c.Current()
	if p == nil {
		return
	}
	if v := os.Getenv("TA_MODEL"); v != "" {
		p.Model = v
	}
	if v := os.Getenv("TA_CONTEXT"); v != "" {
		if n := ParseContext(v); n > 0 {
			p.ContextWindow = n
		}
	}
}

func ParseContext(s string) int {
	s = strings.ToLower(strings.TrimSpace(s))
	mult := 1
	switch {
	case strings.HasSuffix(s, "k"):
		mult = 1024
		s = strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult = 1024 * 1024
		s = strings.TrimSuffix(s, "m")
	}
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err == nil && n > 0 {
		return n * mult
	}
	return 0
}

func (c *Config) Current() *Provider {
	if p := c.Providers[c.Default]; p != nil {
		return p
	}
	for _, p := range c.Providers {
		return p
	}
	return nil
}

func (c *Config) Provider(name string) (*Provider, error) {
	if name == "" {
		name = c.Default
	}
	p := c.Providers[name]
	if p == nil {
		return nil, fmt.Errorf("unknown provider %q", name)
	}
	return p, nil
}

func (c *Config) Save() error {
	if c.Path == "" {
		c.Path = filepath.Join(Home(), "config.json")
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(c.Path, append(data, '\n'), 0o600)
}

func (p *Provider) ResolveKey() string {
	if p.APIKey != "" {
		if strings.HasPrefix(p.APIKey, "env:") {
			return os.Getenv(strings.TrimPrefix(p.APIKey, "env:"))
		}
		return os.ExpandEnv(p.APIKey)
	}
	if p.APIKeyEnv != "" {
		return os.Getenv(p.APIKeyEnv)
	}
	return ""
}

func (p *Provider) ChatURL() string {
	u := strings.TrimRight(p.BaseURL, "/")
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	return u + "/chat/completions"
}

func (p *Provider) ModelsEndpoint() string {
	if p.ModelsURL != "" {
		return p.ModelsURL
	}
	u := strings.TrimRight(p.BaseURL, "/")
	for _, suffix := range []string{"/chat/completions", "/completions", "/responses"} {
		if strings.HasSuffix(u, suffix) {
			return strings.TrimSuffix(u, suffix) + "/models"
		}
	}
	return u + "/models"
}

func (p *Provider) EffectiveContext() int {
	if p.ContextWindow > 0 {
		return p.ContextWindow
	}
	return 131072
}

func (p *Provider) EffectiveMaxTokens() int {
	if p.MaxTokens > 0 {
		return p.MaxTokens
	}
	return 8192
}

func (p *Provider) EffectiveTemperature() float64 {
	if p.Temperature > 0 {
		return p.Temperature
	}
	return 0.1
}

func (p *Provider) EffectiveTimeout() int {
	if p.TimeoutSec > 0 {
		return p.TimeoutSec
	}
	return 300
}

func (p *Provider) StreamUsageEnabled() bool {
	if p.StreamUsage != nil {
		return *p.StreamUsage
	}
	return !p.IsLocal()
}

func (p *Provider) IsLocal() bool {
	u, err := url.Parse(p.BaseURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || h == "0.0.0.0" || strings.HasSuffix(h, ".local")
}

func (p *Provider) HeadersFor(sessionID string) map[string]string {
	out := map[string]string{
		"Content-Type": "application/json",
		"User-Agent":   "TinyAgent/0.1",
	}
	if k := p.ResolveKey(); k != "" {
		out["Authorization"] = "Bearer " + k
	}
	for k, v := range p.Headers {
		if k != "" {
			out[k] = os.ExpandEnv(v)
		}
	}
	if sessionID != "" {
		out["x-opencode-session"] = sessionID
	}
	return out
}
