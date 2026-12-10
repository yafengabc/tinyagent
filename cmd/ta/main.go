package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yafengabc/tinyagent/internal/agent"
	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/safe"
	"github.com/yafengabc/tinyagent/internal/store"
	"github.com/yafengabc/tinyagent/internal/ui/repl"
	"github.com/yafengabc/tinyagent/internal/ui/tkui"
)

var version = "0.1.0"

func main() {
	gui := flag.Bool("gui", false, "打开 tk9 GUI")
	replMode := flag.Bool("repl", false, "控制台 REPL")
	cont := flag.Bool("continue", false, "继续当前工作区最近会话")
	sessionID := flag.String("session", "", "打开指定会话 ID")
	dir := flag.String("dir", ".", "工作目录")
	provider := flag.String("provider", "", "provider 名称")
	model := flag.String("model", "", "覆盖模型名")
	contextArg := flag.String("context", "", "64k/128k/数字")
	approval := flag.String("approval", "", "readonly/edits/all/yolo")
	auto := flag.Bool("auto", false, "长任务模式：自动执行 TODO，不逐步询问")
	maxTurns := flag.Int("max-turns", 0, "单轮最大工具步数（0 取配置）")
	portable := flag.Bool("portable", false, "TA_HOME 与缓存放进 .agent")
	printMode := flag.Bool("p", false, "一次性执行")
	initMode := flag.Bool("init", false, "生成配置和 .agent/context.md")
	showVersion := flag.Bool("version", false, "版本")
	flag.Parse()

	if *showVersion {
		fmt.Println("TinyAgent", version)
		return
	}

	abs, err := filepath.Abs(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *portable {
		home := filepath.Join(abs, ".agent", "home")
		_ = os.MkdirAll(home, 0o755)
		os.Setenv("TA_HOME", home)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *provider != "" {
		if _, err := cfg.Provider(*provider); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		cfg.Default = *provider
	}
	prov := cfg.Current()
	if *model != "" {
		prov.Model = *model
	}
	if *contextArg != "" {
		if n := config.ParseContext(*contextArg); n > 0 {
			prov.ContextWindow = n
		}
	}
	opts := agent.Options{
		Config:        cfg,
		ProviderName:  cfg.Default,
		Workspace:     abs,
		Continue:      *cont,
		SessionID:     *sessionID,
		Approval:      *approval,
		ContextWindow: prov.ContextWindow,
		MaxTurns:      *maxTurns,
		Auto:          *auto,
	}

	if *initMode {
		ws, err := safe.New(abs)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if err := store.NewMemory(ws.Root).Ensure(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if _, err := os.Stat(filepath.Join(config.Home(), "config.json")); os.IsNotExist(err) {
			if err := cfg.Save(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
		}
		fmt.Println("initialized:", ws.Root)
		return
	}

	if *printMode {
		args := flag.Args()
		if len(args) == 0 {
			fmt.Fprintln(os.Stderr, "usage: ta -p \"task\"")
			os.Exit(2)
		}
		task := joinArgs(args)
		os.Exit(repl.OneShot(opts, task))
	}

	if *gui {
		if err := tkui.Run(opts); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	_ = replMode
	if err := repl.Run(opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func joinArgs(args []string) string {
	return strings.Join(args, " ")
}
