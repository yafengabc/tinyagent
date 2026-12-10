package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// FormatToolArgs turns raw JSON arguments into a compact display form.
func FormatToolArgs(name, argsJSON string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil || m == nil {
		if len(argsJSON) > 300 {
			argsJSON = argsJSON[:300] + "…"
		}
		return name + " " + argsJSON
	}
	switch name {
	case "write":
		content := fmt.Sprint(m["content"])
		if fmt.Sprint(m["append"]) == "true" {
			return fmt.Sprintf("append %s (%d chars)", fmt.Sprint(m["path"]), len([]rune(content)))
		}
		return fmt.Sprintf("write %s (%d chars)", fmt.Sprint(m["path"]), len([]rune(content)))
	case "edit":
		return "edit " + fmt.Sprint(m["path"])
	case "read":
		return "read " + fmt.Sprint(m["path"])
	case "ls":
		p := fmt.Sprint(m["path"])
		if p == "" || p == "<nil>" {
			p = "."
		}
		return "ls " + p
	case "glob":
		return "glob " + fmt.Sprint(m["pattern"])
	case "grep":
		return "grep " + fmt.Sprint(m["pattern"])
	case "bash":
		cmd := strings.TrimSpace(fmt.Sprint(m["cmd"]))
		if cmd == "<nil>" || cmd == "" {
			cmd = strings.TrimSpace(fmt.Sprint(m["command"]))
		}
		if strings.Contains(cmd, "\n") {
			return "bash:\n" + indentText(cmd, "  ")
		}
		return "bash: " + cmd
	case "batch":
		return fmt.Sprintf("batch %s %s", fmt.Sprint(m["op"]), fmt.Sprint(m["pattern"]))
	case "note":
		return fmt.Sprintf("note %s/%s", fmt.Sprint(m["scope"]), fmt.Sprint(m["section"]))
	case "done":
		return "done"
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return name + " " + argsJSON
	}
	return name + "\n" + string(b)
}

func invalidArgsMessage(name, raw string) string {
	head := []rune(raw)
	if len(head) > 120 {
		head = head[:120]
	}
	hint := "参数不是合法 JSON，可能被截断；请减少单次输出后重试。"
	if name == "write" {
		hint = "参数不是合法 JSON，可能被截断；大文件请拆成多次 write，后续使用 append=true。"
	}
	return fmt.Sprintf("ERR: invalid tool arguments (%d chars): %s head=%q", len([]rune(raw)), hint, string(head))
}

func indentText(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}
