package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

func registerShell(add func(*Tool)) {
	add(&Tool{
		Name: "bash",
		Desc: "执行单条 shell 命令（Windows PowerShell / 其他 sh -c）。多文件/多命令只读探查优先用 lua 的 tools.*，不要用 Python/PowerShell 循环。",
		Params: obj(map[string]any{
			"cmd":        prop("string", "要执行的命令"),
			"cwd":        prop("string", "工作目录，默认工作区根目录"),
			"timeout_ms": prop("integer", "超时毫秒，默认 120000"),
		}, "cmd"),
		Run: runBash,
		Risky: func(args map[string]any) bool {
			return !readOnlyCommand(toStr(args["cmd"]))
		},
	})
}

func runBash(ctx context.Context, args map[string]any, env *Env) (string, error) {
	cmdline := toStr(args["cmd"])
	if cmdline == "" {
		cmdline = toStr(args["command"]) // tolerate the common alias
	}
	if cmdline == "" {
		return "", fmt.Errorf("ERR: missing cmd/command")
	}
	cwd := env.WS.Root
	if v := toStr(args["cwd"]); v != "" {
		p, err := env.WS.Resolve(v)
		if err != nil {
			return "", err
		}
		cwd = p
	}
	timeout := time.Duration(toInt(args["timeout_ms"], int(env.Timeout/time.Millisecond))) * time.Millisecond
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		shell := "powershell.exe"
		if _, err := exec.LookPath(shell); err != nil {
			shell = "cmd.exe"
			cmd = exec.CommandContext(cctx, shell, "/c", cmdline)
		} else {
			cmd = exec.CommandContext(cctx, shell, "-NoProfile", "-NonInteractive", "-Command", cmdline)
		}
	} else {
		cmd = exec.CommandContext(cctx, "/bin/sh", "-c", cmdline)
	}
	cmd.Dir = cwd
	envs := os.Environ()
	envs = append(envs, "TMP="+env.WS.TmpDir, "TEMP="+env.WS.TmpDir, "NO_COLOR=1")
	cmd.Env = envs
	hideWindow(cmd)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return fmt.Sprintf("[timeout] command exceeded %s", timeout), nil
	}
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			return "", fmt.Errorf("ERR: %w", err)
		}
	}
	out := stdout.String()
	if s := strings.TrimSpace(stderr.String()); s != "" {
		out += "\n[stderr] " + s
	}
	if strings.TrimSpace(out) == "" {
		out = "(no output)"
	}
	out = smartTrim(out, env.Caps.BashLines)
	out = truncateBytes(out, env.Caps.BashBytes)
	if looksLikeScripting(cmdline) {
		out = strings.TrimRight(out, "\n") + "\n[tip] 多文件只读探查可用 lua tools.grep/read/glob，一次完成，减少往返。"
	}
	return fmt.Sprintf("[exit %d]\n%s", code, strings.TrimRight(out, "\n")), nil
}

var scriptingRe = regexp.MustCompile(`(?i)(\bpython(3)?\b|\bpwsh\b|\bpowershell\b|\bforeach-object\b|\bnode\s+-e\b|\bperl\s+-e\b|\bruby\s+-e\b)`)

func looksLikeScripting(cmd string) bool {
	if strings.Count(cmd, "\n") > 0 {
		return true
	}
	return scriptingRe.MatchString(cmd)
}

var errLineRe = regexp.MustCompile(`(?i)(error|错误|undefined|cannot|declared|failed|--- fail|^fail|fatal|panic|warning:|note:)`)

func smartTrim(s string, maxLines int) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if maxLines <= 0 || len(lines) <= maxLines {
		return s
	}
	head := lines[:8]
	var key []string
	for _, l := range lines[8:] {
		if errLineRe.MatchString(l) {
			key = append(key, l)
		}
	}
	if len(key) > maxLines-12 {
		key = key[:maxLines-12]
	}
	tail := lines[len(lines)-3:]
	out := append([]string{}, head...)
	if len(key) > 0 {
		out = append(out, "  ...(relevant error lines)")
		out = append(out, key...)
	}
	out = append(out, "  ...(tail)")
	out = append(out, tail...)
	return strings.Join(out, "\n") + fmt.Sprintf("\n[original %d lines, trimmed]", len(lines))
}

var readOnlyPrefixes = []string{
	"git status", "git diff", "git log", "git show", "git branch",
	"rg ", "grep ", "find ", "dir", "ls", "type ", "cat ", "head ", "tail ", "echo ",
	"go test", "go vet", "go build", "go env", "go version",
	"pwd", "whoami", "where ", "which ", "Get-ChildItem", "Get-Content",
}

func readOnlyCommand(cmd string) bool {
	s := strings.TrimSpace(strings.ToLower(cmd))
	if s == "" {
		return false
	}
	// Obvious shell metacharacters can chain arbitrary commands.
	if strings.ContainsAny(s, "|;&>") {
		return false
	}
	for _, p := range readOnlyPrefixes {
		if strings.HasPrefix(s, strings.ToLower(p)) {
			return true
		}
	}
	return false
}
