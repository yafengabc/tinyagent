package tools

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yafengabc/tinyagent/internal/diff"
)

var ignoreDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "target": true,
	"__pycache__": true, ".agent": true, ".idea": true, ".vscode": true,
}

func registerFS(add func(*Tool)) {
	add(&Tool{
		Name: "read",
		Desc: "读取文本文件，带行号。offset 从 1 开始，limit 为行数。",
		Params: obj(map[string]any{
			"path":   prop("string", "文件路径，相对工作区"),
			"offset": prop("integer", "起始行，默认 1"),
			"limit":  prop("integer", "最多读取行数"),
		}, "path"),
		Run: runRead,
	})
	add(&Tool{
		Name: "write",
		Desc: "写入文件；append=true 追加。大文件分块写，写前显示 diff 并备份。",
		Params: obj(map[string]any{
			"path":    prop("string", "文件路径"),
			"content": prop("string", "内容"),
			"append":  prop("boolean", "追加到文件末尾，默认 false；大文件分块写时用"),
		}, "path", "content"),
		Preview: previewWrite,
		Run:     runWrite,
		Risky:   func(map[string]any) bool { return true },
	})
	add(&Tool{
		Name: "edit",
		Desc: "精确替换文件中的一段文本；old 必须唯一匹配，除非 all=true。",
		Params: obj(map[string]any{
			"path": prop("string", "文件路径"),
			"old":  prop("string", "要替换的原文，需带足够上下文"),
			"new":  prop("string", "替换后的文本"),
			"all":  prop("boolean", "替换全部匹配，默认 false"),
		}, "path", "old", "new"),
		Preview: previewEdit,
		Run:     runEdit,
		Risky:   func(map[string]any) bool { return true },
	})
	add(&Tool{
		Name: "ls",
		Desc: "列出目录内容，可指定递归深度。",
		Params: obj(map[string]any{
			"path":  prop("string", "目录，默认 ."),
			"depth": prop("integer", "递归深度，默认 1"),
		}),
		Run: runLS,
	})
	add(&Tool{
		Name: "glob",
		Desc: "按通配符查找文件，支持 **，返回相对路径。",
		Params: obj(map[string]any{
			"pattern": prop("string", "例如 **/*.go"),
			"limit":   prop("integer", "最多返回数量，默认 200"),
		}, "pattern"),
		Run: runGlob,
	})
}

func runRead(ctx context.Context, args map[string]any, env *Env) (string, error) {
	p, err := env.WS.Resolve(toStr(args["path"]))
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("ERR: %w", err)
	}
	if fi.IsDir() {
		return "", fmt.Errorf("ERR: is a directory: %s", env.WS.Rel(p))
	}
	if fi.Size() > 4<<20 {
		return "", fmt.Errorf("ERR: file too large (%d bytes), use grep or offset", fi.Size())
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("ERR: binary file")
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	start := toInt(args["offset"], 1)
	if start < 1 {
		start = 1
	}
	limit := toInt(args["limit"], env.Caps.ReadLines)
	if limit <= 0 || limit > env.Caps.ReadLines {
		limit = env.Caps.ReadLines
	}
	if start > len(lines) {
		return fmt.Sprintf("ERR: file has %d lines", len(lines)), nil
	}
	end := start + limit - 1
	if end > len(lines) {
		end = len(lines)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "(%d lines, showing %d-%d)\n", len(lines), start, end)
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "%4d| %s\n", i, lines[i-1])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "… use offset=%d for more\n", end+1)
	}
	return truncateBytes(b.String(), env.Caps.ReadBytes), nil
}

func previewWrite(ctx context.Context, args map[string]any, env *Env) (string, error) {
	p, err := env.WS.Resolve(toStr(args["path"]))
	if err != nil {
		return "", err
	}
	old, _ := os.ReadFile(p)
	newText := toStr(args["content"])
	if toBool(args["append"], false) {
		newText = string(old) + newText
	}
	d := diff.Unified(string(old), newText, 3)
	return capDiff(d, env.Caps.ToolOutBytes), nil
}

func runWrite(ctx context.Context, args map[string]any, env *Env) (string, error) {
	p, err := env.WS.Resolve(toStr(args["path"]))
	if err != nil {
		return "", err
	}
	content := toStr(args["content"])
	if _, err := env.WS.Backup(p); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if toBool(args["append"], false) {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return "", err
		}
		_, werr := f.WriteString(content)
		cerr := f.Close()
		if werr != nil {
			return "", werr
		}
		if cerr != nil {
			return "", cerr
		}
		return fmt.Sprintf("ok: appended %s (%d bytes)", env.WS.Rel(p), len(content)), nil
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("ok: wrote %s (%d bytes)", env.WS.Rel(p), len(content)), nil
}

func editContent(data, old, new string, all bool) (string, int, error) {
	crlf := strings.Contains(data, "\r\n")
	norm := strings.ReplaceAll(data, "\r\n", "\n")
	old = strings.ReplaceAll(old, "\r\n", "\n")
	new = strings.ReplaceAll(new, "\r\n", "\n")
	if old == "" {
		return "", 0, fmt.Errorf("ERR: old is empty")
	}
	n := strings.Count(norm, old)
	if n == 0 {
		return "", 0, fmt.Errorf("ERR: old text not found; read the file and include more context")
	}
	if n > 1 && !all {
		return "", 0, fmt.Errorf("ERR: old text matches %d places; include more context or set all=true", n)
	}
	if all {
		norm = strings.ReplaceAll(norm, old, new)
	} else {
		norm = strings.Replace(norm, old, new, 1)
		n = 1
	}
	if crlf {
		norm = strings.ReplaceAll(norm, "\n", "\r\n")
	}
	return norm, n, nil
}

func previewEdit(ctx context.Context, args map[string]any, env *Env) (string, error) {
	p, err := env.WS.Resolve(toStr(args["path"]))
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	next, _, err := editContent(string(data), toStr(args["old"]), toStr(args["new"]), toBool(args["all"], false))
	if err != nil {
		return "", err
	}
	return capDiff(diff.Unified(string(data), next, 3), env.Caps.ToolOutBytes), nil
}

func runEdit(ctx context.Context, args map[string]any, env *Env) (string, error) {
	p, err := env.WS.Resolve(toStr(args["path"]))
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	oldText := toStr(args["old"])
	newText := toStr(args["new"])
	next, n, err := editContent(string(data), oldText, newText, toBool(args["all"], false))
	if err != nil {
		return "", err
	}
	if _, err := env.WS.Backup(p); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, []byte(next), 0o644); err != nil {
		return "", err
	}
	msg := fmt.Sprintf("ok: %d replacement(s), %d line(s) -> %d line(s) in %s",
		n, countLines(oldText), countLines(newText), env.WS.Rel(p))
	if countLines(newText) >= 60 {
		msg += "\nWARN: large edit block; prefer splitting it into smaller edits."
	}
	return msg, nil
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func runLS(ctx context.Context, args map[string]any, env *Env) (string, error) {
	root, err := env.WS.Resolve(toStr(args["path"]))
	if err != nil {
		return "", err
	}
	depth := toInt(args["depth"], 1)
	if depth < 1 {
		depth = 1
	}
	if depth > 4 {
		depth = 4
	}
	var out []string
	baseDepth := strings.Count(filepath.Clean(root), string(os.PathSeparator))
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		cur := strings.Count(p, string(os.PathSeparator)) - baseDepth
		if d.IsDir() && ignoreDirs[d.Name()] {
			return filepath.SkipDir
		}
		if cur > depth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			name += "/"
		} else if fi, e := d.Info(); e == nil {
			name += fmt.Sprintf(" (%d B)", fi.Size())
		}
		out = append(out, name)
		if len(out) >= 300 {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(out)
	if len(out) == 0 {
		return "(empty)", nil
	}
	return strings.Join(out, "\n"), nil
}

func runGlob(ctx context.Context, args map[string]any, env *Env) (string, error) {
	pattern := toStr(args["pattern"])
	if pattern == "" {
		return "", fmt.Errorf("ERR: missing pattern")
	}
	limit := toInt(args["limit"], 200)
	if limit <= 0 {
		limit = 200
	}
	files, total, err := globWalk(env.WS.Root, pattern, limit)
	if err != nil {
		return "", err
	}
	if total == 0 {
		return "no matches", nil
	}
	s := strings.Join(files, "\n")
	if total > len(files) {
		s += fmt.Sprintf("\n[total %d, showing %d]", total, len(files))
	} else {
		s += fmt.Sprintf("\n[total %d]", total)
	}
	return truncateBytes(s, env.Caps.ToolOutBytes), nil
}

func capDiff(s string, n int) string {
	if s == "" {
		return "(no changes)"
	}
	return truncateBytes(s, n)
}

func globWalk(root, pattern string, limit int) ([]string, int, error) {
	var out []string
	total := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && ignoreDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if globMatch(pattern, rel) {
			total++
			if len(out) < limit {
				out = append(out, rel)
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, total, err
}

func globMatch(pattern, path string) bool {
	pattern = filepath.ToSlash(strings.TrimPrefix(pattern, "./"))
	path = filepath.ToSlash(strings.TrimPrefix(path, "./"))
	return matchSegs(strings.Split(pattern, "/"), strings.Split(path, "/"))
}

func matchSegs(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchSegs(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 || !segMatch(pat[0], name[0]) {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

func segMatch(pat, s string) bool {
	return segRec([]rune(pat), []rune(s))
}

func segRec(pat, s []rune) bool {
	for len(pat) > 0 {
		switch pat[0] {
		case '*':
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if segRec(pat[1:], s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
			pat, s = pat[1:], s[1:]
		default:
			if len(s) == 0 || pat[0] != s[0] {
				return false
			}
			pat, s = pat[1:], s[1:]
		}
	}
	return len(s) == 0
}
