package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/yafengabc/tinyagent/internal/llm"
)

func softLimit(window int) int {
	switch {
	case window <= 65536:
		return window * 50 / 100
	case window <= 131072:
		return window * 55 / 100
	default:
		return window * 60 / 100
	}
}

func keepTurns(window int) int {
	switch {
	case window <= 65536:
		return 6
	case window <= 131072:
		return 8
	case window <= 524288:
		return 10
	default:
		return 12
	}
}

func (s *Session) scaledTokens(raw int) int {
	r := s.tokenRatio
	if r <= 0 {
		r = 1
	}
	return int(float64(raw) * r)
}

func (s *Session) requestTokens(msgs []llm.Message) int {
	raw := llm.EstimateTokens(msgs) + llm.EstimateToolDefs(s.tools.Schemas())
	return s.scaledTokens(raw)
}

func (s *Session) historyTokens() int {
	raw := llm.EstimateTokens(s.history) + llm.EstimateToolDefs(s.tools.Schemas())
	return s.scaledTokens(raw)
}

func (s *Session) calibrate(raw int, usage *llm.Usage) {
	if raw <= 0 || usage == nil || usage.PromptTokens <= 0 {
		return
	}
	observed := float64(usage.PromptTokens) / float64(raw)
	if observed < 0.2 || observed > 5 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tokenRatio <= 0 {
		s.tokenRatio = 1
	}
	s.tokenRatio = s.tokenRatio*0.7 + observed*0.3
	if s.tokenRatio < 0.5 {
		s.tokenRatio = 0.5
	}
	if s.tokenRatio > 3 {
		s.tokenRatio = 3
	}
}

func (s *Session) needsCompact() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.historyTokens() > softLimit(s.contextWin)
}

// maybeCompact summarizes early conversation into context.md when over budget.
func (s *Session) maybeCompact(ctx context.Context) bool {
	s.mu.Lock()
	before := len(s.history)
	s.mu.Unlock()
	if _, err := s.compact(ctx, false, false); err != nil {
		return false
	}
	s.mu.Lock()
	after := len(s.history)
	s.mu.Unlock()
	return after < before
}

// CompactNow is the explicit "压缩记忆" action.
func (s *Session) CompactNow() (string, error) {
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	if running {
		return "", fmt.Errorf("当前轮还在运行，先停止或等待结束")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	return s.compact(ctx, true, true)
}

func (s *Session) compact(ctx context.Context, force, skipCheck bool) (string, error) {
	if !force && !skipCheck && !s.needsCompact() {
		return "", nil
	}
	s.mu.Lock()
	history := append([]llm.Message(nil), s.history...)
	s.mu.Unlock()

	cut := -1
	users := 0
	keep := keepTurns(s.contextWin)
	if force {
		keep = 1
	}
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			users++
			if users > keep {
				cut = i + 1
				break
			}
		}
	}
	if cut <= 0 || cut >= len(history) {
		if force {
			return "", fmt.Errorf("没有可压缩的历史（至少需要 2 轮对话）")
		}
		return "", nil
	}
	old := history[:cut]
	kept := append([]llm.Message(nil), history[cut:]...)

	facts := extractSummaryFacts(old)
	summary := formatSummary(facts)

	s.mu.Lock()
	s.summary = summary
	s.history = kept
	est := s.historyTokens()
	s.contextInfo = ContextInfo{Tokens: est, Window: s.contextWin, Percent: float64(est) * 100 / float64(s.contextWin)}
	s.mu.Unlock()
	if summary != "" {
		_ = os.WriteFile(filepath.Join(s.store.Dir, "summary.md"), []byte(summary+"\n"), 0o644)
	}
	s.save()
	s.emit(Event{Type: EvInfo, Text: fmt.Sprintf("记忆已压缩，保留最近 %d 条消息", len(kept))})
	if summary == "" {
		summary = "已压缩早期对话（未提取到文件/命令/错误事实）"
	}
	return summary, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
