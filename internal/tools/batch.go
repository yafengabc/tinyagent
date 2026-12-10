package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

func registerBatch(add func(*Tool)) {
	add(&Tool{
		Name: "batch",
		Desc: "批量文件操作：rename/move/copy/delete/replace。默认 dry_run=true，只返回计划。",
		Params: obj(map[string]any{
			"op":      prop("string", "rename | move | copy | delete | replace"),
			"pattern": prop("string", "glob，例如 **/*.txt"),
			"find":    prop("string", "rename/replace 要查找的文本"),
			"replace": prop("string", "rename/replace 替换成什么"),
			"to":      prop("string", "move/copy 目标目录"),
			"regex":   prop("boolean", "replace 是否按正则，默认 false"),
			"dry_run": prop("boolean", "默认 true，只列计划"),
			"limit":   prop("integer", "最多处理数量，默认 1000"),
		}, "op", "pattern"),
		Run: runBatch,
		Risky: func(args map[string]any) bool {
			return !toBool(args["dry_run"], true)
		},
	})
}

var (
	batchMu        sync.Mutex
	batchConfirmed = map[string]bool{}
)

type batchPlan struct {
	from  string
	to    string
	write bool
	note  string
}

func runBatch(ctx context.Context, args map[string]any, env *Env) (string, error) {
	op := strings.ToLower(strings.TrimSpace(toStr(args["op"])))
	pattern := toStr(args["pattern"])
	if op == "" || pattern == "" {
		return "", fmt.Errorf("ERR: op and pattern are required")
	}
	if strings.Contains(pattern, "..") {
		return "", fmt.Errorf("ERR: pattern must not contain ..")
	}
	dry := toBool(args["dry_run"], true)
	limit := toInt(args["limit"], 1000)
	files, total, err := globWalk(env.WS.Root, pattern, limit)
	if err != nil {
		return "", err
	}
	if total == 0 {
		return "no matches", nil
	}
	var plan []batchPlan
	var skip []string
	forcedDry := false
	switch op {
	case "rename":
		find, repl := toStr(args["find"]), toStr(args["replace"])
		if find == "" {
			return `ERR: rename needs find and replace, e.g. {"op":"rename","pattern":"**/*.txt","find":".txt","replace":".md"}`, nil
		}
		seen := map[string]bool{}
		for _, rel := range files {
			base := filepath.Base(rel)
			nb := strings.ReplaceAll(base, find, repl)
			if nb == base {
				continue
			}
			dst := rel
			if dir := filepath.Dir(rel); dir != "." {
				dst = filepath.ToSlash(filepath.Join(dir, nb))
			} else {
				dst = nb
			}
			if seen[dst] {
				skip = append(skip, rel+" -> "+dst+" (duplicate in batch)")
				continue
			}
			if _, err := os.Lstat(filepath.Join(env.WS.Root, filepath.FromSlash(dst))); err == nil {
				skip = append(skip, rel+" -> "+dst+" (target exists)")
				continue
			}
			seen[dst] = true
			plan = append(plan, batchPlan{from: rel, to: dst})
		}
	case "move", "copy":
		toDir := toStr(args["to"])
		if toDir == "" {
			return "", fmt.Errorf("ERR: %s needs to", op)
		}
		if _, err := env.WS.Resolve(toDir); err != nil {
			return "", err
		}
		for _, rel := range files {
			dst := filepath.ToSlash(filepath.Join(toDir, filepath.Base(rel)))
			if _, err := os.Lstat(filepath.Join(env.WS.Root, filepath.FromSlash(dst))); err == nil {
				skip = append(skip, rel+" -> "+dst+" (target exists)")
				continue
			}
			plan = append(plan, batchPlan{from: rel, to: dst})
		}
	case "delete":
		if !dry && !batchConfirmed[pattern] {
			dry = true
			forcedDry = true
		}
		for _, rel := range files {
			plan = append(plan, batchPlan{from: rel})
		}
	case "replace":
		find := toStr(args["find"])
		if find == "" {
			return "", fmt.Errorf("ERR: replace needs find")
		}
		var re *regexp.Regexp
		if toBool(args["regex"], false) {
			var err error
			re, err = regexp.Compile(find)
			if err != nil {
				return "", fmt.Errorf("ERR: %w", err)
			}
		}
		for _, rel := range files {
			full := filepath.Join(env.WS.Root, filepath.FromSlash(rel))
			data, err := os.ReadFile(full)
			if err != nil || len(data) > 4<<20 {
				skip = append(skip, rel+" (unreadable or too large)")
				continue
			}
			src := string(data)
			var dst string
			var n int
			if re != nil {
				n = len(re.FindAllStringIndex(src, -1))
				dst = re.ReplaceAllString(src, toStr(args["replace"]))
			} else {
				n = strings.Count(src, find)
				dst = strings.ReplaceAll(src, find, toStr(args["replace"]))
			}
			if n == 0 || dst == src {
				continue
			}
			plan = append(plan, batchPlan{from: rel, write: true, note: fmt.Sprintf("%d matches", n)})
		}
	default:
		return "", fmt.Errorf("ERR: unknown op %q", op)
	}
	var b strings.Builder
	for i, p := range plan {
		if i >= 40 {
			fmt.Fprintf(&b, "… %d more\n", len(plan)-i)
			break
		}
		switch {
		case p.write:
			fmt.Fprintf(&b, "replace %s (%s)\n", p.from, p.note)
		case p.to == "":
			fmt.Fprintf(&b, "delete %s\n", p.from)
		default:
			fmt.Fprintf(&b, "%s -> %s\n", p.from, p.to)
		}
	}
	if len(skip) > 0 {
		fmt.Fprintf(&b, "skip %d: %s\n", len(skip), strings.Join(skip[:min(5, len(skip))], "; "))
	}
	if len(plan) == 0 {
		return "no action needed: target state already reached.", nil
	}
	if dry {
		batchMu.Lock()
		batchConfirmed[pattern] = true
		batchMu.Unlock()
		if forcedDry {
			fmt.Fprintf(&b, "[forced DryRun] delete first only shows plan; call again with dry_run=false\n")
		} else {
			fmt.Fprintf(&b, "[DryRun] %d operation(s); call again with dry_run=false to execute\n", len(plan))
		}
		return b.String(), nil
	}
	done, failed := 0, 0
	var errs []string
	for _, p := range plan {
		src := filepath.Join(env.WS.Root, filepath.FromSlash(p.from))
		var err error
		switch {
		case p.write:
			data, _ := os.ReadFile(src)
			var dst string
			if re := toBool(args["regex"], false); re {
				r, _ := regexp.Compile(toStr(args["find"]))
				dst = r.ReplaceAllString(string(data), toStr(args["replace"]))
			} else {
				dst = strings.ReplaceAll(string(data), toStr(args["find"]), toStr(args["replace"]))
			}
			_, _ = env.WS.Backup(src)
			err = os.WriteFile(src, []byte(dst), 0o644)
		case p.to == "":
			_, _ = env.WS.Backup(src)
			err = os.Remove(src)
		case op == "copy":
			err = copyFile(src, filepath.Join(env.WS.Root, filepath.FromSlash(p.to)))
		default:
			err = os.Rename(src, filepath.Join(env.WS.Root, filepath.FromSlash(p.to)))
		}
		if err != nil {
			failed++
			if len(errs) < 5 {
				errs = append(errs, p.from+": "+err.Error())
			}
		} else {
			done++
		}
	}
	fmt.Fprintf(&b, "\n[done] %d succeeded, %d failed", done, failed)
	if len(errs) > 0 {
		fmt.Fprintf(&b, "\n%s", strings.Join(errs, "; "))
	} else {
		b.WriteString(" (already applied; no need to re-check)")
	}
	return b.String(), nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
