package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/yafengabc/tinyagent/internal/llm"
	"github.com/yafengabc/tinyagent/internal/store"
)

// todoLabelRe matches planner titles that already carry an ID-like prefix,
// e.g. "T3a 修复 IT 块". The label is stripped and markTodo also accepts it.
var todoLabelRe = regexp.MustCompile(`(?i)^(T\d+[a-z]?)(?:[\s:：、.\-]+|$)`)

func splitTodoLabel(title string) (label, rest string) {
	if m := todoLabelRe.FindStringSubmatch(title); m != nil {
		return m[1], strings.TrimSpace(title[len(m[0]):])
	}
	return "", title
}

func stringSlice(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s := strings.TrimSpace(fmt.Sprint(e))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		var out []string
		for _, line := range strings.Split(x, "\n") {
			line = strings.TrimSpace(strings.TrimLeft(line, "-*0123456789. "))
			if line != "" {
				out = append(out, line)
			}
		}
		return out
	}
	return nil
}

func (s *Session) applyPlan(args map[string]any) {
	goal := strings.TrimSpace(toStr(args["goal"]))
	if goal == "" {
		goal = "长任务"
	}
	task := &store.Task{
		Goal:       goal,
		Acceptance: stringSlice(args["acceptance"]),
		Phase:      "execute",
		Created:    time.Now().Format(time.RFC3339),
	}
	var todos []any
	switch v := args["todos"].(type) {
	case []any:
		todos = v
	case []string:
		for _, s := range v {
			todos = append(todos, s)
		}
	}
	var built []store.Todo
	for _, raw := range todos {
		title, verify := "", ""
		switch x := raw.(type) {
		case string:
			title = strings.TrimSpace(x)
		case map[string]any:
			title = strings.TrimSpace(toStr(x["title"]))
			verify = strings.TrimSpace(toStr(x["verify"]))
		}
		if title == "" {
			continue
		}
		_, title = splitTodoLabel(title)
		built = append(built, store.Todo{Title: title, Verify: verify, Status: "pending"})
	}

	// Replanning the same goal must not discard completed work: keep done
	// TODOs and drop new entries that repeat them.
	s.mu.Lock()
	old := s.store.State.Task
	s.mu.Unlock()
	if old != nil && old.Goal == goal {
		done := map[string]bool{}
		var merged []store.Todo
		for _, t := range old.Todos {
			if t.Status == "done" {
				merged = append(merged, t)
				done[t.Title] = true
			}
		}
		for _, t := range built {
			if done[t.Title] {
				continue
			}
			merged = append(merged, t)
		}
		built = merged
	}
	for i := range built {
		built[i].ID = fmt.Sprintf("T%d", i+1)
	}
	task.Todos = built

	s.mu.Lock()
	s.store.State.Task = task
	s.mu.Unlock()
	s.save()
	s.emit(Event{Type: EvInfo, Text: fmt.Sprintf("计划已建立：%d 个 TODO", len(task.Todos))})
}

func (s *Session) markTodo(args map[string]any) *store.Todo {
	s.mu.Lock()
	task := s.store.State.Task
	id := strings.TrimSpace(toStr(args["id"]))
	result := strings.TrimSpace(toStr(args["result"]))
	var todo *store.Todo
	if task != nil {
		for i := range task.Todos {
			if strings.EqualFold(task.Todos[i].ID, id) {
				todo = &task.Todos[i]
				break
			}
		}
		// Older/merged plans may keep an ID-like prefix in the title
		// ("T3a ...") while the actual ID is T3. Accept the label when it
		// uniquely identifies a TODO.
		if todo == nil && id != "" {
			matches := 0
			for i := range task.Todos {
				label, _ := splitTodoLabel(task.Todos[i].Title)
				if strings.EqualFold(label, id) {
					todo = &task.Todos[i]
					matches++
				}
			}
			if matches != 1 {
				todo = nil
			}
		}
		if todo != nil {
			todo.Result = result
			todo.Attempts++
			if todo.Verify == "" {
				todo.Status = "done"
			} else {
				todo.Status = "verify"
			}
		}
	}
	s.mu.Unlock()
	s.save()
	return todo
}

func (s *Session) currentTask() *store.Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.State.Task
}

func (s *Session) nextTodo() *store.Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	task := s.store.State.Task
	if task == nil {
		return nil
	}
	for i := range task.Todos {
		if task.Todos[i].Status == "pending" {
			return &task.Todos[i]
		}
	}
	return nil
}

func (s *Session) failedTodo() *store.Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	task := s.store.State.Task
	if task == nil {
		return nil
	}
	for i := range task.Todos {
		if task.Todos[i].Status == "failed" {
			return &task.Todos[i]
		}
	}
	return nil
}

const plannerPrompt = `你是任务规划器。根据用户目标输出严格 JSON，不要 Markdown：
{"goal":"...","acceptance":["验收命令"],"todos":[{"title":"一步可独立完成的工作","verify":"验证命令，可为空"}]}
要求：
- 5 到 20 个 todo，按顺序执行；宁可多拆，不要合并
- 每个 todo 只做一件事：通常只改 1 个文件的一个函数或一组相邻分支，目标 diff 不超过约 50 行
- 不要写“补全/实现全量/完整支持/所有 X”这类大范围 todo；按函数、指令族、文件格式、错误类型拆成多个 todo
- 一个 todo 预计要改多个文件时，继续拆
- verify 要能单独验证这个 todo，优先写只跑相关包的短命令（如 go test ./internal/arch/...）
- verify/acceptance 必须能在当前 shell 直接执行；Windows 用 PowerShell 语法（如 Get-ChildItem -Name），不要写 ls -1、grep、sed、awk 等 Unix 专用命令
- acceptance 只能写可直接执行的 shell 命令（如 go build ./...、go vet ./...、go test ./...），不要写中文描述
- 描述性的验收标准放进 todo 的 verify 或最终说明
只输出 JSON。`

const plannerMaxTokens = 3000

func (s *Session) ensurePlan(ctx context.Context, goal string) error {
	if s.currentTask() != nil {
		return nil
	}
	shell := "sh"
	if runtime.GOOS == "windows" {
		shell = "Windows PowerShell"
	}
	system := plannerPrompt + "\n当前环境: " + runtime.GOOS + " / " + shell + "。"

	max := plannerMaxTokens
	if s.maxTokens > 0 && max > s.maxTokens {
		max = s.maxTokens
	}
	plan, err := s.requestPlan(ctx, system, goal, max)
	if err != nil {
		return err
	}
	if plan == nil {
		// Reasoning models can spend the whole budget before the JSON. Retry
		// once with a shorter instruction and a fresh budget.
		retry := system + "\n上次输出不是合法 JSON。只输出 JSON，不要解释；todos 5-10 个。"
		rMax := 2000
		if s.maxTokens > 0 && rMax > s.maxTokens {
			rMax = s.maxTokens
		}
		plan, err = s.requestPlan(ctx, retry, goal, rMax)
		if err != nil {
			return err
		}
	}
	if plan == nil {
		// Fallback: one verifiable item so the task still starts.
		plan = map[string]any{"goal": goal, "todos": []any{map[string]any{"title": goal}}}
		s.emit(Event{Type: EvInfo, Text: "规划 JSON 解析失败，使用单 TODO 回退"})
	}
	if _, ok := plan["goal"]; !ok || strings.TrimSpace(toStr(plan["goal"])) == "" {
		plan["goal"] = goal
	}
	s.applyPlan(plan)
	return nil
}

func (s *Session) requestPlan(ctx context.Context, system, goal string, maxTokens int) (map[string]any, error) {
	msgs := []llm.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: goal},
	}
	text, usage, err := s.client.Complete(ctx, msgs, maxTokens)
	if usage != nil {
		s.calibrate(llm.EstimateTokens(msgs), usage)
		s.recordUsage(usage, "plan")
	}
	if err != nil {
		return nil, err
	}
	return parsePlanJSON(text), nil
}

func parsePlanJSON(text string) map[string]any {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
	}
	start, end := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if start < 0 || end <= start {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(text[start:end+1]), &m) != nil {
		return nil
	}
	return m
}

func (s *Session) recordUsage(usage *llm.Usage, kind string) {
	s.mu.Lock()
	s.usage.Add(usage, false)
	s.contextInfo = s.contextFrom(usage.PromptTokens, usage.CompletionTokens)
	usageCopy := s.usage
	ctxCopy := s.contextInfo
	s.mu.Unlock()
	_ = s.store.AppendUsage(storeUsageRecord(s, usage, kind))
	s.emit(Event{Type: EvUsage, Usage: usageCopy, Context: ctxCopy})
}

func (s *Session) runVerify(ctx context.Context, cmd string) (bool, string) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return true, ""
	}
	if dangerRe.MatchString(strings.ToLower(cmd)) {
		return false, "verify rejected: dangerous command"
	}
	tool := s.tools.Get("bash")
	if tool == nil {
		return false, "bash tool unavailable"
	}
	vctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := tool.Run(vctx, map[string]any{"cmd": cmd, "timeout_ms": 600000}, s.toolEnv())
	if err != nil {
		return false, err.Error()
	}
	ok := strings.HasPrefix(strings.TrimSpace(out), "[exit 0]")
	out = truncate(out, s.caps.ToolOutBytes)
	if !ok && runtime.GOOS == "windows" && unixOnlyRe.MatchString(cmd) {
		out += "\n[hint] 当前是 Windows PowerShell；verify 命令需用 PowerShell 语法（例如 Get-ChildItem -Name 代替 ls -1）。"
	}
	return ok, out
}

var unixOnlyRe = regexp.MustCompile(`(?i)(\bls\s+-|\bgrep\s|\bsed\s|\bawk\s|\bfind\s|\bchmod\s|\brm\s+-[a-z]*r)`)

func (s *Session) runAcceptance(ctx context.Context, cmds []string) (bool, string) {
	if len(cmds) == 0 {
		return true, ""
	}
	var b strings.Builder
	ok := true
	ran := 0
	for _, item := range cmds {
		cmd := acceptanceCommand(item)
		if !looksLikeCommand(cmd) {
			b.WriteString("[skip non-command criterion] " + item + "\n")
			continue
		}
		ran++
		pass, out := s.runVerify(ctx, cmd)
		b.WriteString("[acceptance] " + cmd + "\n" + out + "\n")
		if !pass {
			ok = false
		}
	}
	if ran == 0 {
		b.WriteString("[no executable acceptance command; relying on TODO verify/tests]\n")
	}
	return ok, b.String()
}

// acceptanceCommand converts common planner output like
// "go test ./... 全部通过" into "go test ./...".
func acceptanceCommand(s string) string {
	s = strings.TrimSpace(strings.TrimLeft(s, "-* "))
	for i, r := range s {
		if r > 127 {
			if i > 0 {
				s = strings.TrimSpace(s[:i])
			}
			break
		}
	}
	s = strings.TrimSpace(strings.TrimRight(s, "。；;，,"))
	return s
}

func looksLikeCommand(s string) bool {
	if s == "" {
		return false
	}
	first := strings.Fields(s)[0]
	prefixes := []string{
		"go", "git", "npm", "pnpm", "yarn", "make", "cargo", "gcc", "clang",
		"python", "py", "node", "dotnet", "bash", "sh", "pwsh", "powershell", "cmd",
		"test", "echo", "rg", "grep", "ls", "dir", "Get-", "Select-", "cat", "type",
	}
	for _, p := range prefixes {
		if first == p || strings.HasPrefix(first, p) {
			return true
		}
	}
	return strings.HasPrefix(first, "./") || strings.HasPrefix(first, ".\\") ||
		strings.HasPrefix(first, "/") || (len(first) > 2 && first[1] == ':')
}

func taskSummary(t *store.Task) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("目标: " + t.Goal + "\n")
	if len(t.Acceptance) > 0 {
		b.WriteString("验收:\n")
		for _, a := range t.Acceptance {
			b.WriteString("- " + a + "\n")
		}
	}
	b.WriteString("TODO:\n")
	for _, todo := range t.Todos {
		mark := "[ ]"
		if todo.Status == "done" {
			mark = "[x]"
		}
		b.WriteString(fmt.Sprintf("- %s %s %s", mark, todo.ID, todo.Title))
		if todo.Verify != "" {
			b.WriteString(" [verify: " + todo.Verify + "]")
		}
		if todo.Result != "" {
			b.WriteString(" — " + todo.Result)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (s *Session) SetAuto(on bool) {
	s.mu.Lock()
	s.auto = on
	s.store.State.Auto = on
	running := s.running
	s.mu.Unlock()
	if !running {
		s.save()
	}
	if on {
		s.emit(Event{Type: EvInfo, Text: "长任务模式: 开"})
	} else {
		s.emit(Event{Type: EvInfo, Text: "长任务模式: 关"})
	}
}
