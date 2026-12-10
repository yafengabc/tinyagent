package agent

import (
	"encoding/json"
	"strings"

	"github.com/yafengabc/tinyagent/internal/llm"
)

// summaryFacts is built deterministically from tool calls/results. No model
// call is involved, so the summary cannot claim work that did not happen.
type summaryFacts struct {
	Files    []string
	Commands []string
	Errors   []string
}

func extractSummaryFacts(old []llm.Message) summaryFacts {
	var f summaryFacts
	for _, m := range old {
		switch m.Role {
		case "assistant":
			for _, tc := range m.ToolCalls {
				var args map[string]any
				if json.Unmarshal([]byte(tc.Function.Arguments), &args) != nil {
					continue
				}
				switch tc.Function.Name {
				case "write", "edit", "read":
					addUnique(&f.Files, toStr(args["path"]), 40)
				case "glob", "grep", "batch":
					addUnique(&f.Files, "pattern: "+toStr(args["pattern"]), 40)
				case "bash":
					cmd := toStr(args["cmd"])
					if cmd == "" {
						cmd = toStr(args["command"])
					}
					addUnique(&f.Commands, clip(cmd, 160), 25)
				}
			}
		case "tool":
			if isErrorOutput(m.Content) {
				addUnique(&f.Errors, firstErrorLine(m.Content), 15)
			}
		}
	}
	return f
}

func addUnique(dst *[]string, s string, limit int) {
	s = strings.TrimSpace(s)
	if s == "" || s == "<nil>" || len(*dst) >= limit {
		return
	}
	for _, x := range *dst {
		if x == s {
			return
		}
	}
	*dst = append(*dst, s)
}

func isErrorOutput(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), "ERR:") ||
		strings.Contains(s, "[exit 1]") ||
		strings.Contains(s, "--- FAIL") ||
		strings.Contains(s, "FAIL\t") ||
		strings.Contains(s, "error:")
}

func firstErrorLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "[stderr]" || strings.HasPrefix(line, "[exit ") {
			continue
		}
		if isErrorOutput(line) || strings.Contains(strings.ToLower(line), "error") || strings.Contains(line, "FAIL") {
			return clip(line, 200)
		}
	}
	line := strings.TrimSpace(strings.Split(s, "\n")[0])
	return clip(line, 200)
}

func formatSummary(f summaryFacts) string {
	var b strings.Builder
	writeList := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		b.WriteString("**" + title + "**:\n")
		for _, item := range items {
			b.WriteString("- " + item + "\n")
		}
	}
	writeList("涉及文件", f.Files)
	writeList("关键命令", f.Commands)
	writeList("未解决错误", f.Errors)
	return strings.TrimSpace(b.String())
}
