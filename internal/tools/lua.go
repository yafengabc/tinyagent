package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yafengabc/tinyagent/internal/diff"
	"github.com/yafengabc/tinyagent/internal/script"
)

func registerLua(add func(*Tool)) {
	add(&Tool{
		Name: "lua",
		Desc: "用 Lua 5.1 批量文件操作与只读 PTC。多文件/多命令只读探查优先用本工具，不要用 bash 写 Python/PowerShell 循环。API: fs.read/write/exists/list/glob, path.*, re.*, json, print；只读工具: tools.read/raw/grep/grep_lines/glob/ls/bash（bash 仅只读）。grep 返回文本；grep_lines/glob/ls 返回数组；read/bash/raw 返回字符串。例: local h=tools.grep_lines(\"TODO\",\"**/*.go\",200); for _,x in ipairs(h) do print(x) end。写入先暂存，显示 diff 后落盘。",
		Params: obj(map[string]any{
			"script": prop("string", "Lua 脚本"),
		}, "script"),
		Preview: luaPreview,
		Run:     luaRun,
		Risky:   func(map[string]any) bool { return true },
	})
}

func luaEnv(ctx context.Context, env *Env) *script.Env {
	return &script.Env{
		WS:      env.WS,
		Timeout: 90 * time.Second,
		Glob: func(pattern string, limit int) ([]string, error) {
			files, _, err := globWalk(env.WS.Root, pattern, limit)
			return files, err
		},
		Call: func(c context.Context, name string, args map[string]any) (string, error) {
			switch name {
			case "read":
				return runRead(c, args, env)
			case "ls":
				return runLS(c, args, env)
			case "glob":
				return runGlob(c, args, env)
			case "grep":
				return runGrep(c, args, env)
			case "read_raw":
				p, err := env.WS.Resolve(toStr(args["path"]))
				if err != nil {
					return "", err
				}
				data, err := os.ReadFile(p)
				if err != nil {
					return "", err
				}
				out := string(data)
				if r := []rune(out); len(r) > 32*1024 {
					out = string(r[:32*1024]) + "\n…[truncated]"
				}
				return out, nil
			case "bash":
				cmd := toStr(args["cmd"])
				if cmd == "" {
					cmd = toStr(args["command"])
				}
				if !readOnlyCommand(cmd) {
					return "", fmt.Errorf("ERR: scripts may only run read-only bash commands")
				}
				return runBash(c, args, env)
			default:
				return "", fmt.Errorf("ERR: tool %q is not allowed in scripts", name)
			}
		},
	}
}

func luaPreview(ctx context.Context, args map[string]any, env *Env) (string, error) {
	src := toStr(args["script"])
	// Read-only scripts have no diff to preview. Running them here would
	// execute every grep/read twice (preview + run) and double PTC latency.
	if !strings.Contains(src, "fs.write") {
		return "", nil
	}
	res, err := script.Run(ctx, luaEnv(ctx, env), src)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	paths := sortedFiles(res.Files)
	for _, rel := range paths {
		full, err := env.WS.Resolve(rel)
		if err != nil {
			continue
		}
		old, _ := os.ReadFile(full)
		d := diff.Unified(string(old), res.Files[rel], 2)
		fmt.Fprintf(&b, "== %s ==\n%s\n", rel, d)
	}
	if res.Output != "" {
		fmt.Fprintf(&b, "script output:\n%s\n", res.Output)
	}
	if len(paths) == 0 {
		b.WriteString("(no files staged)\n")
	}
	return truncateBytes(b.String(), env.Caps.ToolOutBytes), nil
}

func luaRun(ctx context.Context, args map[string]any, env *Env) (string, error) {
	res, err := script.Run(ctx, luaEnv(ctx, env), toStr(args["script"]))
	if err != nil {
		return "", err
	}
	paths := sortedFiles(res.Files)
	for _, rel := range paths {
		full, err := env.WS.Resolve(rel)
		if err != nil {
			return "", err
		}
		if _, err := env.WS.Backup(full); err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, []byte(res.Files[rel]), 0o644); err != nil {
			return "", err
		}
	}
	var msg string
	if len(paths) > 0 {
		msg = fmt.Sprintf("ok: applied %d file(s)", len(paths))
	}
	if res.Output != "" {
		if msg != "" {
			msg += "\n"
		}
		msg += res.Output
	}
	if len(paths) > 0 {
		msg += "\n" + strings.Join(paths, "\n")
	}
	if msg == "" {
		msg = "ok"
	}
	return truncateBytes(msg, env.Caps.ToolOutBytes), nil
}

func sortedFiles(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
