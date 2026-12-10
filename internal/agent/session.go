package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
	"github.com/yafengabc/tinyagent/internal/mcp"
	"github.com/yafengabc/tinyagent/internal/safe"
	"github.com/yafengabc/tinyagent/internal/store"
	"github.com/yafengabc/tinyagent/internal/tools"
	"github.com/yafengabc/tinyagent/internal/web"
)

type EventType string

const maxAutoRounds = 500

// maxRunDuration is the wall-clock cap for one long-task turn. Override with
// TA_MAX_HOURS (e.g. "8", "12", or "90m").
func maxRunDuration() time.Duration {
	d := 8 * time.Hour
	if v := strings.TrimSpace(os.Getenv("TA_MAX_HOURS")); v != "" {
		if h, err := strconv.ParseFloat(v, 64); err == nil && h > 0 {
			d = time.Duration(h * float64(time.Hour))
		} else if p, err := time.ParseDuration(v); err == nil && p > 0 {
			d = p
		}
	}
	return d
}

const (
	EvUser      EventType = "user"
	EvReasoning EventType = "reasoning"
	EvDelta     EventType = "delta"
	EvToolStart EventType = "tool_start"
	EvPreview   EventType = "preview"
	EvToolEnd   EventType = "tool_end"
	EvApproval  EventType = "approval"
	EvUsage     EventType = "usage"
	EvContext   EventType = "context"
	EvError     EventType = "error"
	EvDone      EventType = "done"
	EvTurnEnd   EventType = "turn_end"
	EvInfo      EventType = "info"
)

type ContextInfo struct {
	Tokens     int
	Window     int
	Percent    float64
	LastInput  int
	LastOutput int
}

type Event struct {
	Type     EventType
	Text     string
	Tool     string
	Args     string
	ID       string
	Preview  string
	Usage    store.UsageTotals
	Context  ContextInfo
	Decision string
}

type ApprovalRequest struct {
	ID      string
	Tool    string
	Args    string
	Preview string
	Reason  string
}

type Options struct {
	Config        *config.Config
	ProviderName  string
	Workspace     string
	Continue      bool
	SessionID     string
	Approval      string
	ContextWindow int
	MaxTurns      int
	Profile       string
	Auto          bool
}

type Session struct {
	cfg        *config.Config
	provider   *config.Provider
	providerID string
	client     *llm.Client
	ws         *safe.Workspace
	store      *store.Store
	mem        *store.Memory
	mcp        *mcp.Manager
	webc       *web.Client
	tools      *tools.Registry
	caps       tools.Caps
	profile    string

	events    chan Event
	approvals chan string

	mu         sync.Mutex
	history    []llm.Message
	usage      store.UsageTotals
	approval   string
	contextWin int
	maxTokens  int
	maxTurns   int
	auto       bool
	tokenRatio float64
	summary    string
	running    bool
	cancel     context.CancelFunc
	closed     bool

	contextInfo ContextInfo
}

func New(opts Options) (*Session, error) {
	cfg := opts.Config
	if cfg == nil {
		var err error
		cfg, err = config.Load()
		if err != nil {
			return nil, err
		}
	}
	providerID := opts.ProviderName
	if providerID == "" {
		providerID = cfg.Default
	}
	prov, err := cfg.Provider(providerID)
	if err != nil {
		return nil, err
	}
	// Each session gets its own provider copy so changing model/settings in
	// one session cannot race with another session reading the shared config.
	provCopy := *prov
	prov = &provCopy
	if opts.SessionID != "" {
		if m, err := store.Lookup(opts.SessionID); err == nil && m.Workspace != "" {
			opts.Workspace = m.Workspace
		}
	}
	if opts.Workspace == "" {
		opts.Workspace = "."
	}
	ws, err := safe.New(opts.Workspace)
	if err != nil {
		return nil, err
	}
	mem := store.NewMemory(ws.Root)
	if err := mem.Ensure(); err != nil {
		return nil, err
	}
	contextWin := opts.ContextWindow
	if contextWin <= 0 {
		contextWin = prov.EffectiveContext()
	}
	maxTokens := prov.EffectiveMaxTokens()
	approval := opts.Approval
	if approval == "" {
		approval = cfg.Approval
	}
	if approval == "" {
		approval = "edits"
	}
	maxTurns := opts.MaxTurns
	if maxTurns <= 0 {
		maxTurns = cfg.MaxTurns
	}
	if maxTurns <= 0 {
		maxTurns = 64
	}
	profile := opts.Profile
	if profile == "" {
		if prov.IsLocal() {
			profile = "core"
		} else {
			profile = "full"
		}
	}
	mcpMgr := mcp.NewManager(cfg.MCPServers, ws.Root)
	reg := tools.New(tools.CapsFor(contextWin), profile)
	if mcpMgr.Enabled() {
		reg.EnableMCP()
	}
	var webc *web.Client
	if cfg.Web.Enabled {
		webc = web.New(web.Config{
			Provider:   cfg.Web.Provider,
			APIKey:     cfg.Web.APIKey,
			MetasoKey:  cfg.Web.MetasoKey,
			Endpoint:   cfg.Web.Endpoint,
			MaxResults: cfg.Web.MaxResults,
			Timeout:    time.Duration(cfg.Web.TimeoutSec) * time.Second,
		})
		reg.EnableWeb()
	}

	var st *store.Store
	var sid string
	if opts.SessionID != "" {
		st, err = store.Open(ws.Root, opts.SessionID)
		if err != nil {
			return nil, fmt.Errorf("open session %s: %w", opts.SessionID, err)
		}
		sid = st.Meta.OpenCodeSID
	} else if opts.Continue {
		st, err = store.Latest(ws.Root)
		if err == nil {
			sid = st.Meta.OpenCodeSID
		}
	}
	if st == nil {
		sid = randomID()
		st, err = store.New(ws.Root, providerID, prov.Model, sid, contextWin)
		if err != nil {
			return nil, err
		}
	}
	if sid == "" {
		sid = randomID()
		st.Meta.OpenCodeSID = sid
	}

	s := &Session{
		cfg:        cfg,
		provider:   prov,
		providerID: providerID,
		client:     llm.NewClient(prov, sid),
		ws:         ws,
		store:      st,
		mem:        mem,
		mcp:        mcpMgr,
		webc:       webc,
		tools:      reg,
		caps:       tools.CapsFor(contextWin),
		profile:    profile,
		events:     make(chan Event, 1024),
		approvals:  make(chan string, 8),
		history:    sanitizeHistory(st.State.Messages),
		usage:      st.State.Usage,
		approval:   approval,
		contextWin: contextWin,
		maxTokens:  maxTokens,
		maxTurns:   maxTurns,
		auto:       opts.Auto || st.State.Auto,
		tokenRatio: st.State.TokenRatio,
		summary:    st.State.Summary,
	}
	if s.tokenRatio <= 0 {
		s.tokenRatio = 1
	}
	if s.auto {
		s.store.State.Auto = true
		if s.maxTurns < 64 {
			s.maxTurns = 64
		}
	}
	est := s.historyTokens()
	s.contextInfo = ContextInfo{Tokens: est, Window: contextWin, Percent: float64(est) * 100 / float64(contextWin)}
	return s, nil
}

func autoName(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	r := []rune(text)
	if len(r) > 28 {
		r = r[:28]
		text = string(r) + "…"
	} else {
		text = string(r)
	}
	if text == "" {
		return "新会话"
	}
	return text
}

func randomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (s *Session) Events() <-chan Event       { return s.events }
func (s *Session) Workspace() *safe.Workspace { return s.ws }
func (s *Session) Store() *store.Store        { return s.store }
func (s *Session) Provider() *config.Provider { return s.provider }
func (s *Session) Memory() *store.Memory      { return s.mem }

func ListSessions(workspace string) ([]store.Meta, error) {
	return store.List(workspace)
}

func ListAllSessions() ([]store.Meta, error) {
	return store.ListAll()
}

func LatestGlobalSession() (store.Meta, error) {
	return store.LatestGlobal()
}

func (s *Session) History() []llm.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]llm.Message(nil), s.history...)
}

func (s *Session) emit(e Event) {
	select {
	case s.events <- e:
	case <-time.After(2 * time.Second):
	}
}

func (s *Session) Submit(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		s.emit(Event{Type: EvError, Text: "上一轮还在运行，请先停止"})
		return
	}
	s.running = true
	s.mu.Unlock()
	go s.runTurn(text)
}

func (s *Session) Cancel() {
	s.mu.Lock()
	c := s.cancel
	s.mu.Unlock()
	if c != nil {
		c()
	}
}

func (s *Session) SetApproval(mode string) {
	s.mu.Lock()
	s.approval = mode
	s.mu.Unlock()
	s.emit(Event{Type: EvInfo, Text: "审批模式: " + mode})
}

// ChangeWorkspace moves the current session to another directory without
// creating a new session. History and usage are preserved.
func (s *Session) ChangeWorkspace(dir string) error {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	if running {
		return fmt.Errorf("当前轮还在运行，先停止或等待结束")
	}
	ws, err := safe.New(dir)
	if err != nil {
		return err
	}
	mem := store.NewMemory(ws.Root)
	if err := mem.Ensure(); err != nil {
		return err
	}
	if err := s.store.MoveTo(ws.Root); err != nil {
		return err
	}
	s.mu.Lock()
	oldMCP := s.mcp
	s.ws = ws
	s.mem = mem
	s.mcp = mcp.NewManager(s.cfg.MCPServers, ws.Root)
	s.mu.Unlock()
	if oldMCP != nil {
		oldMCP.Close()
	}
	s.emit(Event{Type: EvInfo, Text: "工作目录: " + ws.Root})
	return nil
}

// Close releases MCP child processes. The UI/CLI process can exit afterwards.
func (s *Session) Close() {
	s.mu.Lock()
	m := s.mcp
	s.mu.Unlock()
	if m != nil {
		m.Close()
	}
}

func (s *Session) SetSessionName(name string) error {
	s.mu.Lock()
	s.store.Meta.Name = strings.TrimSpace(name)
	running := s.running
	s.mu.Unlock()
	// The running turn will persist the new name on its next save; saving here
	// would race with its task mutations.
	if !running {
		s.save()
	}
	return nil
}

func (s *Session) SetProvider(name string) error {
	p, err := s.cfg.Provider(name)
	if err != nil {
		return err
	}
	// Copy the provider so settings on one session do not mutate the shared
	// config object while other sessions are streaming.
	cp := *p
	p = &cp
	s.mu.Lock()
	s.provider = p
	s.providerID = name
	s.store.Meta.Provider = name
	s.store.State.Provider = name
	s.client = llm.NewClient(p, s.store.Meta.OpenCodeSID)
	if p.EffectiveContext() > 0 {
		s.contextWin = p.EffectiveContext()
		s.caps = tools.CapsFor(s.contextWin)
		if p.IsLocal() {
			s.profile = "core"
		} else {
			s.profile = "full"
		}
		s.tools = tools.New(s.caps, s.profile)
		s.enableOptionalLocked()
	}
	s.mu.Unlock()
	s.save()
	s.emit(Event{Type: EvInfo, Text: "provider: " + name})
	return nil
}

// enableOptionalLocked re-adds MCP/web tools after the registry is rebuilt.
func (s *Session) enableOptionalLocked() {
	if s.mcp != nil && s.mcp.Enabled() {
		s.tools.EnableMCP()
	}
	if s.webc != nil {
		s.tools.EnableWeb()
	}
}

func (s *Session) SetModel(model string) {
	model = strings.TrimSpace(model)
	if model == "" {
		return
	}
	s.mu.Lock()
	s.provider.Model = model
	s.client = llm.NewClient(s.provider, s.store.Meta.OpenCodeSID)
	s.store.State.Model = model
	s.mu.Unlock()
	s.save()
	s.emit(Event{Type: EvInfo, Text: "模型: " + model})
}

func (s *Session) SetContextWindow(n int) {
	if n < 8192 {
		return
	}
	s.mu.Lock()
	s.contextWin = n
	s.caps = tools.CapsFor(n)
	s.tools = tools.New(s.caps, s.profile)
	s.enableOptionalLocked()
	s.store.State.ContextWindow = n
	est := llm.EstimateTokens(s.history) + llm.EstimateToolDefs(s.tools.Schemas())
	s.contextInfo = ContextInfo{Tokens: est, Window: n, Percent: float64(est) * 100 / float64(n)}
	s.mu.Unlock()
	s.save()
	s.emit(Event{Type: EvContext, Context: s.contextInfo})
	s.emit(Event{Type: EvInfo, Text: fmt.Sprintf("上下文窗口: %d", n)})
}

func (s *Session) Approve(id, decision string) {
	select {
	case s.approvals <- decision:
	case <-time.After(2 * time.Second):
	}
}

func (s *Session) Undo() (string, error) {
	return s.ws.UndoLast()
}

func (s *Session) ReadMemory(scope string) string {
	if scope == "global" {
		return s.mem.Read(s.mem.GlobalPath(), 0)
	}
	return s.mem.Read(s.mem.ProjectPath(), 0)
}

func (s *Session) WriteMemory(scope, content string) error {
	var path string
	if scope == "global" {
		path = s.mem.GlobalPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	} else {
		path = s.mem.ProjectPath()
		if _, err := s.ws.Backup(path); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// Reset starts a fresh session in the same workspace, keeping the process/UI alive.
func (s *Session) Reset() error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return fmt.Errorf("当前轮还在运行")
	}
	sid := randomID()
	st, err := store.New(s.ws.Root, s.providerID, s.provider.Model, sid, s.contextWin)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.store = st
	s.client = llm.NewClient(s.provider, sid)
	s.history = nil
	s.usage = store.UsageTotals{}
	s.contextInfo = s.contextFrom(0, 0)
	s.mu.Unlock()
	s.emit(Event{Type: EvInfo, Text: "新会话: " + sid})
	return nil
}

func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{
		Provider:    s.providerID,
		Model:       s.provider.Model,
		Workspace:   s.ws.Root,
		SessionID:   s.store.Meta.ID,
		OpenCodeSID: s.store.Meta.OpenCodeSID,
		Usage:       s.usage,
		Context:     s.contextInfo,
		Approval:    s.approval,
		Auto:        s.auto,
		Running:     s.running,
		Tools:       s.tools.Names(),
	}
}

type Snapshot struct {
	Provider    string
	Model       string
	Workspace   string
	SessionID   string
	OpenCodeSID string
	Usage       store.UsageTotals
	Context     ContextInfo
	Approval    string
	Auto        bool
	Running     bool
	Tools       []string
}

func (s *Session) contextFrom(input, output int) ContextInfo {
	tokens := input + output
	if tokens == 0 {
		tokens = s.usage.Input + s.usage.Output
	}
	pct := 0.0
	if s.contextWin > 0 {
		pct = float64(tokens) * 100 / float64(s.contextWin)
	}
	return ContextInfo{Tokens: tokens, Window: s.contextWin, Percent: pct, LastInput: input, LastOutput: output}
}

func (s *Session) systemPrompt() string {
	base := BuildSystem(s.ws, s.mem)
	auto := s.auto
	task := s.store.State.Task
	if auto {
		base += "\n\n长任务模式：\n" +
			"1. 先用 plan 工具建立 goal、acceptance、todos；每个 todo 只改一个函数或一小段，通常不超过 50 行；大功能必须拆开。\n" +
			"2. 每次只执行一个 TODO，优先用 edit 改少量行，不要整段重写文件；只读探查优先用 lua 的 tools.*；改完先用 verify 命令验证，再调用 todo_done(id, result)。\n" +
			"3. 还有未完成 TODO 时不要调用 done，也不要要求用户确认；系统会自动继续。\n" +
			"4. 大 TODO 需要拆小时，再次调用 plan，只写剩余步骤；已完成的 TODO 会保留。\n" +
			"5. 全部完成后运行验收，再给最终总结。"
	}
	if task != nil {
		base += "\n\n当前任务计划：\n" + taskSummary(task)
	}
	if s.summary != "" {
		base += "\n\n<session_summary>\n" + s.summary + "\n</session_summary>"
	}
	return base
}

func (s *Session) messages() []llm.Message {
	msgs := make([]llm.Message, 0, len(s.history)+1)
	msgs = append(msgs, llm.Message{Role: "system", Content: s.systemPrompt()})
	msgs = append(msgs, s.history...)
	return msgs
}

// sanitizeHistory drops empty assistant replies (all reasoning, no content or
// tool calls) and consecutive duplicate user prompts. Older sessions could
// accumulate thousands of these when a reasoning model hit max_tokens.
func sanitizeHistory(in []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(in))
	for _, m := range in {
		if m.Role == "assistant" && strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0 {
			continue
		}
		if m.Role == "user" && len(out) > 0 {
			last := out[len(out)-1]
			if last.Role == "user" && last.Content == m.Content {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

func (s *Session) save() {
	// Hold s.mu while snapshotting and writing so UI-triggered saves cannot
	// interleave with the turn goroutine's history/task mutations.
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store.State.Messages = s.history
	s.store.State.Usage = s.usage
	s.store.State.Provider = s.providerID
	s.store.State.Model = s.provider.Model
	s.store.State.Approval = s.approval
	s.store.State.ContextWindow = s.contextWin
	s.store.State.Auto = s.auto
	s.store.State.Summary = s.summary
	s.store.State.TokenRatio = s.tokenRatio
	_ = s.store.Save()
}

func (s *Session) addUsage(kind string, res *llm.Result, inputEstimate, outputEstimate int) {
	est := false
	u := res.Usage
	if u == nil && res.Timings != nil {
		u = &llm.Usage{PromptTokens: res.Timings.PromptN, CompletionTokens: res.Timings.PredictedN}
	}
	if u == nil {
		u = &llm.Usage{PromptTokens: inputEstimate, CompletionTokens: outputEstimate, TotalTokens: inputEstimate + outputEstimate}
		est = true
	}
	if !est {
		s.calibrate(inputEstimate, u)
	}
	s.mu.Lock()
	s.usage.Add(u, est)
	s.contextInfo = s.contextFrom(u.PromptTokens, u.CompletionTokens)
	usageCopy := s.usage
	ctxCopy := s.contextInfo
	s.mu.Unlock()
	rec := store.UsageRecord{
		Time:      time.Now().Format(time.RFC3339),
		Kind:      kind,
		Provider:  s.providerID,
		Model:     s.provider.Model,
		Input:     u.PromptTokens,
		Output:    u.CompletionTokens,
		Cached:    u.Cached(),
		Reasoning: u.Reasoning(),
		TTFTms:    res.TTFT.Milliseconds(),
		ElapsedMs: res.Elapsed.Milliseconds(),
		Estimated: est,
	}
	_ = s.store.AppendUsage(rec)
	s.emit(Event{Type: EvUsage, Usage: usageCopy, Context: ctxCopy})
}

func (s *Session) runTurn(text string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancel = cancel
	s.history = append(s.history, llm.Message{Role: "user", Content: text})
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.cancel = nil
		s.running = false
		s.mu.Unlock()
		s.save()
		s.emit(Event{Type: EvTurnEnd})
	}()

	if s.store.Meta.Name == "" {
		s.store.Meta.Name = autoName(text)
	}
	s.emit(Event{Type: EvUser, Text: text})
	s.save()

	s.mu.Lock()
	autoMode := s.auto
	s.mu.Unlock()
	if autoMode {
		if err := s.ensurePlan(ctx, text); err != nil {
			s.emit(Event{Type: EvError, Text: "规划失败: " + err.Error()})
			return
		}
	}

	started := time.Now()
	maxRun := maxRunDuration()
	acceptTries := 0
	lastSig, lastErrSig := "", ""
	repeat, errRepeat := 0, 0
	todoRounds := map[string]int{}
	for round := 0; round < maxAutoRounds; round++ {
		if time.Since(started) > maxRun {
			s.emit(Event{Type: EvError, Text: fmt.Sprintf("长任务超过 %.1f 小时，已暂停并保存状态", maxRun.Hours())})
			return
		}
		var finished, stuck bool
		answer := ""
		emptyResp := 0
		for step := 0; step < s.maxTurns; step++ {
			if err := ctx.Err(); err != nil {
				s.emit(Event{Type: EvError, Text: "已取消"})
				return
			}
			s.mu.Lock()
			msgs := s.messages()
			historyLen := len(s.history)
			s.mu.Unlock()

			if s.requestTokens(msgs) > softLimit(s.contextWin) {
				if sum, err := s.compact(ctx, false, true); err != nil || sum == "" {
					s.trimIfNeeded()
				}
				s.mu.Lock()
				msgs = s.messages()
				historyLen = len(s.history)
				s.mu.Unlock()
			}

			res, err := s.client.Stream(ctx, msgs, s.tools.Schemas(), func(delta string) {
				s.emit(Event{Type: EvDelta, Text: delta})
			}, func(reasoning string) {
				s.emit(Event{Type: EvReasoning, Text: reasoning})
			})
			if err != nil {
				if ctx.Err() != nil {
					s.mu.Lock()
					if len(s.history) > historyLen {
						s.history = s.history[:historyLen]
					}
					s.mu.Unlock()
					s.emit(Event{Type: EvError, Text: "已取消，本轮已回滚"})
				} else {
					s.emit(Event{Type: EvError, Text: err.Error()})
				}
				return
			}
			inputEst := llm.EstimateTokens(msgs) + llm.EstimateToolDefs(s.tools.Schemas())
			outputEst := estimateOutput(res)
			s.addUsage("chat", res, inputEst, outputEst)

			answerText := strings.TrimSpace(res.Content)
			if len(res.ToolCalls) == 0 && answerText == "" {
				emptyResp++
				if emptyResp >= 3 {
					s.emit(Event{Type: EvError, Text: "模型连续 3 次空响应（输出预算可能被推理耗尽），已停止本轮并保存。"})
					return
				}
				hint := "你上一次回复没有正文，也没有工具调用。"
				if fr := strings.ToLower(res.FinishReason); fr == "length" || fr == "max_tokens" {
					hint = "你上一次回复在 max_tokens 处被截断（推理占满了输出预算）。"
				}
				hint += " 请直接给出一个简短的工具调用（不要重复长推理），或给出最终结论。"
				s.mu.Lock()
				if n := len(s.history); n == 0 || s.history[n-1].Role != "user" || s.history[n-1].Content != hint {
					s.history = append(s.history, llm.Message{Role: "user", Content: hint})
				}
				s.mu.Unlock()
				s.save()
				s.emit(Event{Type: EvInfo, Text: hint})
				continue
			}
			emptyResp = 0

			assistant := llm.Message{Role: "assistant", Content: res.Content, ToolCalls: res.ToolCalls}
			s.mu.Lock()
			s.history = append(s.history, assistant)
			s.mu.Unlock()
			s.save()

			if len(res.ToolCalls) == 0 {
				answer = answerText
				finished = true
				break
			}
			doneAnswer := ""
			for i := range res.ToolCalls {
				call := &res.ToolCalls[i]
				if call.ID == "" {
					call.ID = fmt.Sprintf("call_%d_%d", step, i)
				}
				if call.Type == "" {
					call.Type = "function"
				}
				if doneAnswer != "" {
					s.appendToolResult(call.ID, "skipped: task already completed by done")
					continue
				}
				var args map[string]any
				if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil || args == nil {
					out := invalidArgsMessage(call.Function.Name, call.Function.Arguments)
					s.appendToolResult(call.ID, out)
					s.emit(Event{Type: EvToolEnd, Tool: call.Function.Name, Text: out})
					continue
				}
				norm, _ := json.Marshal(args)
				sig := call.Function.Name + "|" + string(norm)
				if sig == lastSig {
					repeat++
				} else {
					lastSig, repeat = sig, 1
				}
				if repeat >= 5 {
					out := fmt.Sprintf("ERR: no progress: same tool call repeated %d times. Stop and replan.", repeat)
					s.appendToolResult(call.ID, out)
					s.emit(Event{Type: EvToolEnd, Tool: call.Function.Name, Text: out})
					for j := i + 1; j < len(res.ToolCalls); j++ {
						id := res.ToolCalls[j].ID
						if id == "" {
							id = fmt.Sprintf("call_%d_%d", step, j)
						}
						s.appendToolResult(id, "skipped: no progress")
					}
					stuck = true
					break
				}
				warnRepeat := repeat >= 3
				if call.Function.Name == "done" {
					doneAnswer = strings.TrimSpace(fmt.Sprint(args["answer"]))
					s.appendToolResult(call.ID, "done")
					continue
				}
				if call.Function.Name == "plan" {
					s.emit(Event{Type: EvToolStart, Tool: "plan", Args: FormatToolArgs("plan", call.Function.Arguments)})
					s.applyPlan(args)
					s.appendToolResult(call.ID, "plan recorded")
					s.emit(Event{Type: EvToolEnd, Tool: "plan", Text: "plan recorded"})
					continue
				}
				if call.Function.Name == "todo_done" {
					s.emit(Event{Type: EvToolStart, Tool: "todo_done", Args: FormatToolArgs("todo_done", call.Function.Arguments)})
					todo := s.markTodo(args)
					out := "todo updated"
					if todo != nil && todo.Verify != "" {
						ok, vout := s.runVerify(ctx, todo.Verify)
						if ok {
							todo.Status = "done"
							out = "todo done; verify passed\n" + vout
						} else {
							todo.Status = "pending"
							if todo.Attempts >= 3 {
								todo.Status = "failed"
							}
							out = fmt.Sprintf("verify failed (attempt %d/3)\n%s", todo.Attempts, vout)
						}
						s.save()
					}
					s.appendToolResult(call.ID, spillOutput(s.ws, call.Function.Name, out, s.caps.ToolOutBytes))
					s.emit(Event{Type: EvToolEnd, Tool: "todo_done", Text: out})
					continue
				}
				tool := s.tools.Get(call.Function.Name)
				if tool == nil {
					out := "ERR: unknown tool " + call.Function.Name
					s.appendToolResult(call.ID, out)
					s.emit(Event{Type: EvToolEnd, Tool: call.Function.Name, Text: out})
					continue
				}
				argText := FormatToolArgs(call.Function.Name, call.Function.Arguments)
				s.emit(Event{Type: EvToolStart, Tool: call.Function.Name, Args: argText})
				preview := ""
				if tool.Preview != nil {
					preview, _ = tool.Preview(ctx, args, s.toolEnv())
				}
				if preview != "" && preview != "(no changes)" {
					s.emit(Event{Type: EvPreview, Tool: call.Function.Name, Preview: preview})
				}
				if s.needsApproval(tool, args, argText) {
					id := randomID()[:8]
					s.emit(Event{Type: EvApproval, ID: id, Tool: call.Function.Name, Args: argText, Preview: preview})
					decision := s.waitApproval(ctx)
					if decision == "" || decision == "no" {
						out := "ERR: user denied this operation"
						s.appendToolResult(call.ID, out)
						s.emit(Event{Type: EvToolEnd, Tool: call.Function.Name, Text: out})
						continue
					}
					if decision == "always" {
						s.SetApproval("yolo")
					}
				}
				tctx, tcancel := context.WithTimeout(ctx, 3*time.Minute)
				out, err := tool.Run(tctx, args, s.toolEnv())
				tcancel()
				if err != nil {
					out = err.Error()
				}
				if warnRepeat {
					out = fmt.Sprintf("WARN: same tool call repeated %d times; if the result did not change, use a different approach.\n%s", repeat, out)
				}
				if isErrorOutput(out) {
					es := firstErrorLine(out)
					if es == lastErrSig {
						errRepeat++
					} else {
						lastErrSig, errRepeat = es, 1
					}
					if errRepeat >= 5 {
						out = fmt.Sprintf("ERR: no progress: same error repeated %d times. Stop and replan.\n%s", errRepeat, es)
						s.appendToolResult(call.ID, spillOutput(s.ws, call.Function.Name, out, s.caps.ToolOutBytes))
						s.emit(Event{Type: EvToolEnd, Tool: call.Function.Name, Text: out})
						for j := i + 1; j < len(res.ToolCalls); j++ {
							id := res.ToolCalls[j].ID
							if id == "" {
								id = fmt.Sprintf("call_%d_%d", step, j)
							}
							s.appendToolResult(id, "skipped: no progress")
						}
						stuck = true
						break
					}
					if errRepeat >= 3 {
						out = fmt.Sprintf("WARN: same error repeated %d times; change the approach.\n%s", errRepeat, out)
					}
				} else {
					lastErrSig, errRepeat = "", 0
				}
				out = spillOutput(s.ws, call.Function.Name, out, s.caps.ToolOutBytes)
				s.appendToolResult(call.ID, out)
				s.emit(Event{Type: EvToolEnd, Tool: call.Function.Name, Text: out})
				if ctx.Err() != nil {
					for j := i + 1; j < len(res.ToolCalls); j++ {
						id := res.ToolCalls[j].ID
						if id == "" {
							id = fmt.Sprintf("call_%d_%d", step, j)
						}
						s.appendToolResult(id, "ERR: canceled")
					}
					return
				}
			}
			s.save()
			if stuck {
				if autoMode {
					if todo := s.nextTodo(); todo != nil {
						todo.Status = "failed"
						s.save()
					}
					prompt := "检测到连续重复调用或相同错误，没有进展。请调用 plan 重新规划当前工作，不要重复刚才的调用。"
					s.mu.Lock()
					s.history = append(s.history, llm.Message{Role: "user", Content: prompt})
					s.mu.Unlock()
					s.save()
					s.emit(Event{Type: EvInfo, Text: "检测到无进展，要求重新规划"})
					continue
				}
				s.emit(Event{Type: EvError, Text: "检测到连续重复调用/相同错误，已停止本轮"})
				return
			}
			if doneAnswer != "" {
				answer = doneAnswer
				finished = true
				break
			}
			if !s.maybeCompact(ctx) {
				s.trimIfNeeded()
			}
		}
		if !finished {
			if autoMode {
				prompt := "本轮达到工具步数上限。请从当前状态继续，不要重复已经完成的步骤。"
				if todo := s.nextTodo(); todo != nil {
					prompt = fmt.Sprintf("本轮达到工具步数上限。请从当前状态继续 TODO %s: %s；完成后调用 todo_done。", todo.ID, todo.Title)
				}
				s.mu.Lock()
				s.history = append(s.history, llm.Message{Role: "user", Content: prompt})
				s.mu.Unlock()
				s.save()
				s.emit(Event{Type: EvInfo, Text: "达到单轮步数上限，自动继续"})
				continue
			}
			s.emit(Event{Type: EvError, Text: fmt.Sprintf("达到最大步数 %d，未完成任务", s.maxTurns)})
			return
		}

		s.mu.Lock()
		auto := s.auto
		task := s.store.State.Task
		s.mu.Unlock()
		if !auto || task == nil {
			s.emit(Event{Type: EvDone, Text: answer})
			s.trimIfNeeded()
			return
		}
		if failed := s.failedTodo(); failed != nil {
			failed.Status = "replan_asked"
			s.save()
			prompt := fmt.Sprintf("TODO %s 连续失败 3 次。请调用 plan 重新规划剩余工作，已完成项不要重做。", failed.ID)
			s.mu.Lock()
			s.history = append(s.history, llm.Message{Role: "user", Content: prompt})
			s.mu.Unlock()
			s.save()
			s.emit(Event{Type: EvInfo, Text: "TODO 失败，要求重新规划: " + failed.ID})
			continue
		}
		todo := s.nextTodo()
		if todo == nil {
			task := s.currentTask()
			if task != nil && len(task.Acceptance) > 0 && task.Phase != "verified" {
				task.Phase = "verify"
				s.save()
				s.emit(Event{Type: EvInfo, Text: "TODO 已完成，开始验收"})
				ok, out := s.runAcceptance(ctx, task.Acceptance)
				s.emit(Event{Type: EvInfo, Text: "验收结果:\n" + truncate(out, 4000)})
				if ok {
					task.Phase = "verified"
					s.save()
					s.emit(Event{Type: EvDone, Text: answer})
					s.trimIfNeeded()
					return
				}
				if acceptTries < 1 {
					acceptTries++
					s.mu.Lock()
					s.history = append(s.history, llm.Message{Role: "user", Content: "验收失败。请修复问题后结束本轮；不要重复已完成的 TODO，也不要声称交付成功。"})
					s.mu.Unlock()
					s.save()
					continue
				}
				task.Phase = "verify_failed"
				s.save()
				s.emit(Event{Type: EvError, Text: "验收失败，交付未完成；已暂停并保存状态"})
				return
			}
			s.emit(Event{Type: EvDone, Text: answer})
			s.trimIfNeeded()
			return
		}
		prompt := fmt.Sprintf("继续执行 TODO %s: %s。本轮只做最小可验证改动：优先 edit 几行，不要整段重写；预计超过约 50 行就先拆 TODO。完成后调用 todo_done(id, result)，然后结束本轮；还有未完成 TODO 时不要调用 done。", todo.ID, todo.Title)
		todoRounds[todo.ID]++
		if todoRounds[todo.ID] > 5 {
			todo.Status = "failed"
			s.save()
			s.emit(Event{Type: EvError, Text: fmt.Sprintf("TODO %s 连续 5 轮没有完成，已停止并保存状态", todo.ID)})
			return
		}
		s.mu.Lock()
		if n := len(s.history); n == 0 || s.history[n-1].Role != "user" || s.history[n-1].Content != prompt {
			s.history = append(s.history, llm.Message{Role: "user", Content: prompt})
		}
		s.mu.Unlock()
		s.save()
		s.emit(Event{Type: EvInfo, Text: "自动继续 " + todo.ID + ": " + todo.Title})
	}
	s.emit(Event{Type: EvError, Text: "长任务轮次达到上限，已保存状态"})
}

func (s *Session) toolEnv() *tools.Env {
	return &tools.Env{WS: s.ws, Provider: s.provider, Memory: s.mem, MCP: s.mcp, Web: s.webc, Caps: s.caps, Timeout: 2 * time.Minute}
}

func (s *Session) appendToolResult(id, out string) {
	s.mu.Lock()
	s.history = append(s.history, llm.Message{Role: "tool", ToolCallID: id, Content: out})
	s.mu.Unlock()
	s.save()
}

func (s *Session) waitApproval(ctx context.Context) string {
	select {
	case d := <-s.approvals:
		return d
	case <-ctx.Done():
		return ""
	case <-time.After(10 * time.Minute):
		return ""
	}
}

var dangerRe = regexp.MustCompile(`(?i)(rm\s+-[a-z]*r[a-z]*f?\s+(/|~|[a-z]:\\)|rmdir\s+/s|rd\s+/s|mkfs|format\s+[a-z]:|shutdown|diskpart|del\s+/[sq]\s+[a-z]:\\|git\s+reset\s+--hard|git\s+clean\s+-f|git\s+push\s+--force|curl.*\|\s*(sh|bash)|iwr.*iex)`)

func (s *Session) needsApproval(t *tools.Tool, args map[string]any, argText string) bool {
	s.mu.Lock()
	mode := s.approval
	auto := s.auto
	s.mu.Unlock()
	if mode == "yolo" {
		return false
	}
	if auto {
		switch t.Name {
		case "write", "edit", "lua", "batch":
			return false
		case "bash":
			cmd := toStr(args["cmd"])
			if cmd == "" {
				cmd = toStr(args["command"])
			}
			return dangerRe.MatchString(strings.ToLower(cmd))
		}
	}
	switch t.Name {
	case "read", "ls", "glob", "grep", "note", "done":
		return false
	case "write", "edit":
		return mode == "all" || mode == "readonly"
	case "bash":
		cmd := toStr(args["cmd"])
		if cmd == "" {
			cmd = toStr(args["command"])
		}
		cmd = strings.ToLower(cmd)
		if dangerRe.MatchString(cmd) {
			return true
		}
		if mode == "readonly" || mode == "all" {
			return true
		}
		return !readOnlyCmd(cmd)
	case "batch":
		return !toBool(args["dry_run"], true)
	case "lua":
		return true
	}
	return false
}

func readOnlyCmd(cmd string) bool {
	prefixes := []string{"git status", "git diff", "git log", "git show", "rg ", "grep ", "dir", "ls", "type ", "cat ", "head ", "tail ", "go test", "go vet", "go build", "go env", "go version", "pwd", "where ", "Get-ChildItem", "Get-Content"}
	s := strings.TrimSpace(cmd)
	if strings.ContainsAny(s, "|;&>") {
		return false
	}
	for _, p := range prefixes {
		if strings.HasPrefix(strings.ToLower(s), strings.ToLower(p)) {
			return true
		}
	}
	return false
}

func estimateOutput(res *llm.Result) int {
	n := llm.EstimateTokens([]llm.Message{{Role: "assistant", Content: res.Content, ToolCalls: res.ToolCalls}})
	return n
}

func truncate(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + fmt.Sprintf("\n…[truncated, original %d chars]", len(r))
}

func (s *Session) trimIfNeeded() {
	s.mu.Lock()
	defer s.mu.Unlock()
	soft := softLimit(s.contextWin)
	for len(s.history) > 2 && s.historyTokens() > soft {
		cut := -1
		for i := 1; i < len(s.history); i++ {
			if s.history[i].Role == "user" {
				cut = i
				break
			}
		}
		if cut < 0 {
			break
		}
		s.history = append([]llm.Message(nil), s.history[cut:]...)
		s.emit(Event{Type: EvInfo, Text: "上下文接近上限，已丢弃最早的一轮对话"})
	}
}

func (s *Session) UndoLast() (string, error) {
	return s.ws.UndoLast()
}

func storeUsageRecord(s *Session, u *llm.Usage, kind string) store.UsageRecord {
	if u == nil {
		return store.UsageRecord{Time: time.Now().Format(time.RFC3339), Kind: kind, Provider: s.providerID, Model: s.provider.Model}
	}
	return store.UsageRecord{
		Time:      time.Now().Format(time.RFC3339),
		Kind:      kind,
		Provider:  s.providerID,
		Model:     s.provider.Model,
		Input:     u.PromptTokens,
		Output:    u.CompletionTokens,
		Cached:    u.Cached(),
		Reasoning: u.Reasoning(),
	}
}

func toStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func toBool(v any, def bool) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes", "on":
			return true
		case "false", "0", "no", "off":
			return false
		}
	}
	return def
}
