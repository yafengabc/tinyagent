package repl

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yafengabc/tinyagent/internal/agent"
)

func Run(opts agent.Options) error {
	s, err := agent.New(opts)
	if err != nil {
		return err
	}
	r := bufio.NewReader(os.Stdin)
	fmt.Println("TinyAgent · 极简编程 agent")
	snap := s.Snapshot()
	fmt.Printf("dir   %s\n", snap.Workspace)
	fmt.Printf("model %s · %s | approval %s | tools %d\n", snap.Provider, snap.Model, snap.Approval, len(snap.Tools))
	fmt.Println("输入任务；/help 查看命令；exit 退出")
	for {
		fmt.Print("\n> ")
		line, err := r.ReadString('\n')
		if err != nil {
			return nil
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		switch {
		case line == "exit" || line == "/quit":
			return nil
		case line == "/help":
			help()
		case line == "/new":
			if err := s.Reset(); err != nil {
				fmt.Println("[error]", err)
			}
		case line == "/context":
			printContext(s.Snapshot())
		case line == "/usage":
			printUsage(s.Snapshot())
		case line == "/tools":
			fmt.Println(strings.Join(s.Snapshot().Tools, ", "))
		case line == "/cd" || strings.HasPrefix(line, "/cd "):
			arg := strings.TrimSpace(strings.TrimPrefix(line, "/cd"))
			if arg == "" {
				fmt.Println(s.Workspace().Root)
				break
			}
			abs, err := filepath.Abs(arg)
			if err != nil {
				fmt.Println("[error]", err)
				break
			}
			if err := s.ChangeWorkspace(abs); err != nil {
				fmt.Println("[error]", err)
				break
			}
			opts.Workspace = s.Workspace().Root
			fmt.Println("workspace:", s.Workspace().Root)
		case line == "/sessions":
			metas, err := agent.ListSessions(s.Workspace().Root)
			if err != nil {
				fmt.Println("[error]", err)
				break
			}
			cur := s.Snapshot().SessionID
			for _, m := range metas {
				mark := " "
				if m.ID == cur {
					mark = "*"
				}
				fmt.Printf("%s %s  %s  %s\n", mark, m.ID, m.Updated, m.Model)
			}
		case strings.HasPrefix(line, "/open "):
			id := strings.TrimSpace(strings.TrimPrefix(line, "/open "))
			opts.SessionID = id
			opts.Continue = false
			ns, err := agent.New(opts)
			if err != nil {
				fmt.Println("[error]", err)
				break
			}
			s = ns
			fmt.Println("opened", id)
		case line == "/yolo":
			s.SetApproval("yolo")
			fmt.Println("approval = yolo")
		case line == "/auto":
			snap := s.Snapshot()
			s.SetAuto(!snap.Auto)
			fmt.Println("long task =", !snap.Auto)
		case line == "/plan":
			if snap := s.Snapshot(); snap.Auto {
				fmt.Println("long task mode is on; submit a goal to start planning")
			} else {
				fmt.Println("long task mode is off; use /auto or --auto")
			}
		case line == "/undo":
			msg, err := s.Undo()
			if err != nil {
				fmt.Println("[error]", err)
			} else {
				fmt.Println(msg)
			}
		case line == "/memory":
			snap := s.Snapshot()
			fmt.Println("project:", snap.Workspace+`/.agent/context.md`)
			fmt.Println("global :", "~/.tinyagent/memory.md")
		case strings.HasPrefix(line, "/"):
			fmt.Println("unknown command; /help")
		default:
			s.Submit(line)
			consume(s, r)
		}
	}
}

func OneShot(opts agent.Options, task string) int {
	s, err := agent.New(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	r := bufio.NewReader(os.Stdin)
	s.Submit(task)
	final := consume(s, r)
	if strings.TrimSpace(final) == "" {
		return 1
	}
	return 0
}

func consume(s *agent.Session, r *bufio.Reader) string {
	printed := false
	final := ""
	for ev := range s.Events() {
		switch ev.Type {
		case agent.EvDelta:
			fmt.Print(ev.Text)
			printed = true
		case agent.EvToolStart:
			fmt.Printf("\n[tool] %s %s\n", ev.Tool, ev.Args)
		case agent.EvPreview:
			fmt.Println(ev.Preview)
		case agent.EvToolEnd:
			if ev.Text != "" {
				fmt.Printf("[result] %s\n", firstLines(ev.Text, 20))
			}
		case agent.EvApproval:
			fmt.Printf("\n[approval] %s %s\n", ev.Tool, ev.Args)
			if ev.Preview != "" {
				fmt.Println(ev.Preview)
			}
			fmt.Print("allow? [y/N/a] ")
			line, _ := r.ReadString('\n')
			d := strings.ToLower(strings.TrimSpace(line))
			switch d {
			case "y", "yes":
				s.Approve(ev.ID, "yes")
			case "a", "always":
				s.Approve(ev.ID, "always")
			default:
				s.Approve(ev.ID, "no")
			}
		case agent.EvError:
			fmt.Printf("\n[error] %s\n", ev.Text)
		case agent.EvDone:
			final = ev.Text
			if !printed && final != "" {
				fmt.Println(final)
			}
		case agent.EvInfo:
			fmt.Printf("\n[info] %s\n", ev.Text)
		case agent.EvTurnEnd:
			if printed {
				fmt.Println()
			}
			printUsage(s.Snapshot())
			return final
		}
	}
	return final
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.Join(lines, "\n")
}

func printContext(snap agent.Snapshot) {
	fmt.Printf("context %d/%d (%.1f%%) · in %d · out %d\n",
		snap.Context.Tokens, snap.Context.Window, snap.Context.Percent, snap.Usage.Input, snap.Usage.Output)
}

func printUsage(snap agent.Snapshot) {
	fmt.Printf("[usage] in %d | out %d | cache %d | reasoning %d | requests %d | ctx %d/%d (%.1f%%)\n",
		snap.Usage.Input, snap.Usage.Output, snap.Usage.Cached, snap.Usage.Reasoning,
		snap.Usage.Requests, snap.Context.Tokens, snap.Context.Window, snap.Context.Percent)
}

func help() {
	fmt.Print(`命令：
  /new        新会话
  /context    上下文占用
  /usage      token 用量
  /tools      工具列表
  /sessions   列出会话
  /open ID    打开会话
  /cd DIR     切换工作目录并开新会话
  /undo       撤销最近一次写入
  /yolo       本会话全自动
  /auto       长任务模式开关
  /memory     记忆文件位置
  /quit       退出
`)
}
