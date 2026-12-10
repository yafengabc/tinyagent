package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yafengabc/tinyagent/internal/config"
)

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ToolDef struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

type FunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type Usage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (u *Usage) Cached() int {
	if u == nil {
		return 0
	}
	return u.PromptTokensDetails.CachedTokens
}

func (u *Usage) Reasoning() int {
	if u == nil {
		return 0
	}
	return u.CompletionTokensDetails.ReasoningTokens
}

type Timings struct {
	PromptN            int     `json:"prompt_n"`
	PredictedN         int     `json:"predicted_n"`
	PromptPerSecond    float64 `json:"prompt_per_second"`
	PredictedPerSecond float64 `json:"predicted_per_second"`
}

type Result struct {
	Content      string
	Reasoning    string
	ToolCalls    []ToolCall
	Usage        *Usage
	Timings      *Timings
	TTFT         time.Duration
	Elapsed      time.Duration
	FinishReason string
}

type Client struct {
	Provider  *config.Provider
	SessionID string
	HTTP      *http.Client
}

func NewClient(p *config.Provider, sessionID string) *Client {
	return &Client{
		Provider:  p,
		SessionID: sessionID,
		HTTP:      &http.Client{Timeout: time.Duration(p.EffectiveTimeout()) * time.Second},
	}
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			Reasoning string `json:"reasoning_content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage   *Usage   `json:"usage"`
	Timings *Timings `json:"timings"`
}

func (c *Client) body(msgs []Message, tools []ToolDef, stream bool, maxTokens int) ([]byte, error) {
	p := c.Provider
	body := map[string]any{
		"model":       p.Model,
		"messages":    msgs,
		"stream":      stream,
		"temperature": p.EffectiveTemperature(),
	}
	if maxTokens <= 0 {
		maxTokens = p.EffectiveMaxTokens()
	}
	if maxTokens > 0 {
		body["max_tokens"] = maxTokens
	}
	if len(tools) > 0 {
		body["tools"] = tools
		body["tool_choice"] = "auto"
	}
	if stream && p.StreamUsageEnabled() {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	for k, v := range p.Body {
		if k != "" {
			body[k] = v
		}
	}
	return json.Marshal(body)
}

func (c *Client) do(ctx context.Context, payload []byte, stream bool) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Provider.ChatURL(), bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		for k, v := range c.Provider.HeadersFor(c.SessionID) {
			req.Header.Set(k, v)
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			if attempt == 0 && ctx.Err() == nil {
				if !sleep(ctx, 1200*time.Millisecond) {
					return nil, ctx.Err()
				}
				continue
			}
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		resp.Body.Close()
		lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		if attempt == 0 && retryable(resp.StatusCode) && ctx.Err() == nil {
			if !sleep(ctx, 1200*time.Millisecond) {
				return nil, ctx.Err()
			}
			continue
		}
		return nil, lastErr
	}
	return nil, lastErr
}

func retryable(code int) bool {
	switch code {
	case 408, 409, 425, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Stream sends one chat completion request and streams text deltas.
func (c *Client) Stream(ctx context.Context, msgs []Message, tools []ToolDef, onDelta, onReasoning func(string)) (*Result, error) {
	payload, err := c.body(msgs, tools, true, 0)
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	resp, err := c.do(ctx, payload, true)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	res := &Result{}
	var content strings.Builder
	type slot struct {
		idx  int
		call *ToolCall
	}
	byIdx := map[int]*ToolCall{}
	var order []*slot

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(line[5:])
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var ch streamChunk
		if json.Unmarshal([]byte(payload), &ch) != nil {
			continue
		}
		if ch.Usage != nil {
			res.Usage = ch.Usage
		}
		if ch.Timings != nil {
			res.Timings = ch.Timings
		}
		for _, choice := range ch.Choices {
			if choice.FinishReason != "" {
				res.FinishReason = choice.FinishReason
			}
			if choice.Delta.Reasoning != "" {
				if res.TTFT == 0 {
					res.TTFT = time.Since(t0)
				}
				res.Reasoning += choice.Delta.Reasoning
				if onReasoning != nil {
					onReasoning(choice.Delta.Reasoning)
				}
			}
			if choice.Delta.Content != "" {
				if res.TTFT == 0 {
					res.TTFT = time.Since(t0)
				}
				content.WriteString(choice.Delta.Content)
				if onDelta != nil {
					onDelta(choice.Delta.Content)
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				if res.TTFT == 0 {
					res.TTFT = time.Since(t0)
				}
				call := byIdx[tc.Index]
				if call == nil {
					call = &ToolCall{Type: "function"}
					byIdx[tc.Index] = call
					order = append(order, &slot{idx: tc.Index, call: call})
				}
				if tc.ID != "" {
					call.ID = tc.ID
				}
				if tc.Type != "" {
					call.Type = tc.Type
				}
				if tc.Function.Name != "" {
					call.Function.Name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					call.Function.Arguments += tc.Function.Arguments
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read stream: %w", err)
	}
	sort.Slice(order, func(i, j int) bool { return order[i].idx < order[j].idx })
	for _, s := range order {
		res.ToolCalls = append(res.ToolCalls, *s.call)
	}
	res.Content = content.String()
	res.Elapsed = time.Since(t0)
	return res, nil
}

// Complete sends a non-streaming request without tools, for summaries/titles.
func (c *Client) Complete(ctx context.Context, msgs []Message, maxTokens int) (string, *Usage, error) {
	payload, err := c.body(msgs, nil, false, maxTokens)
	if err != nil {
		return "", nil, err
	}
	resp, err := c.do(ctx, payload, false)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *Usage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", nil, err
	}
	if len(out.Choices) == 0 {
		return "", out.Usage, fmt.Errorf("response has no choices")
	}
	return out.Choices[0].Message.Content, out.Usage, nil
}

// ListModels returns the provider's model catalogue.
func (c *Client) ListModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Provider.ModelsEndpoint(), nil)
	if err != nil {
		return nil, err
	}
	for k, v := range c.Provider.HeadersFor(c.SessionID) {
		if k != "Content-Type" {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Data, nil
}
