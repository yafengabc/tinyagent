package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func registerGrep(add func(*Tool)) {
	add(&Tool{
		Name: "grep",
		Desc: "按 Go RE2 正则搜索文件内容，返回 路径:行号: 内容。",
		Params: obj(map[string]any{
			"pattern":     prop("string", "正则"),
			"glob":        prop("string", "文件范围，默认 **/*"),
			"ignore_case": prop("boolean", "忽略大小写"),
			"limit":       prop("integer", "最多匹配条数"),
		}, "pattern"),
		Run: runGrep,
	})
}

func runGrep(ctx context.Context, args map[string]any, env *Env) (string, error) {
	pat := toStr(args["pattern"])
	if pat == "" {
		return "", fmt.Errorf("ERR: missing pattern")
	}
	if toBool(args["ignore_case"], false) {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return "", fmt.Errorf("ERR: invalid regexp (Go RE2): %w", err)
	}
	glob := toStr(args["glob"])
	if glob == "" {
		glob = "**/*"
	}
	limit := toInt(args["limit"], env.Caps.GrepMax)
	if limit <= 0 || limit > env.Caps.GrepMax {
		limit = env.Caps.GrepMax
	}
	files, total, err := globWalk(env.WS.Root, glob, 20000)
	if err != nil {
		return "", err
	}
	if total == 0 {
		return "no files match glob " + glob, nil
	}
	var out []string
	hits := 0
	for _, rel := range files {
		full := filepath.Join(env.WS.Root, filepath.FromSlash(rel))
		fi, err := os.Stat(full)
		if err != nil || fi.Size() > 4<<20 {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		for i, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			if !re.MatchString(line) {
				continue
			}
			hits++
			if len(out) < limit {
				text := strings.TrimSpace(line)
				if len([]rune(text)) > 200 {
					text = string([]rune(text)[:200]) + "…"
				}
				out = append(out, fmt.Sprintf("%s:%d: %s", rel, i+1, text))
			}
		}
	}
	if hits == 0 {
		return fmt.Sprintf("no matches (scanned %d files)", total), nil
	}
	s := strings.Join(out, "\n")
	if hits > len(out) {
		s += fmt.Sprintf("\n[total %d, showing %d]", hits, len(out))
	} else {
		s += fmt.Sprintf("\n[total %d]", hits)
	}
	return truncateBytes(s, env.Caps.ToolOutBytes), nil
}
