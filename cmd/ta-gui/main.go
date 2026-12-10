package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/yafengabc/tinyagent/internal/agent"
	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/ui/tkui"
)

func main() {
	cont := flag.Bool("continue", false, "继续当前工作区最近会话（默认开启）")
	newSession := flag.Bool("new", false, "启动新会话，不恢复最近会话")
	sessionID := flag.String("session", "", "打开指定会话 ID")
	dir := flag.String("dir", "", "工作目录（默认上次打开的目录）")
	provider := flag.String("provider", "", "provider 名称")
	model := flag.String("model", "", "覆盖模型名")
	contextArg := flag.String("context", "", "64k/128k/数字")
	approval := flag.String("approval", "", "readonly/edits/all/yolo")
	auto := flag.Bool("auto", false, "长任务模式：自动执行 TODO，不逐步询问")
	maxTurns := flag.Int("max-turns", 0, "单轮最大工具步数（0 取配置）")
	portable := flag.Bool("portable", false, "TA_HOME 与缓存放进 .agent")
	flag.Parse()

	workDir := *dir
	if workDir == "" {
		if last := config.LastWorkspace(); last != "" {
			if fi, err := os.Stat(last); err == nil && fi.IsDir() {
				workDir = last
			}
		}
	}
	if workDir == "" {
		workDir = "."
	}
	abs, err := filepath.Abs(workDir)
	if err != nil {
		fail(err)
	}
	if *portable {
		home := filepath.Join(abs, ".agent", "home")
		_ = os.MkdirAll(home, 0o755)
		os.Setenv("TA_HOME", home)
	}
	_ = config.SetLastWorkspace(abs)
	cfg, err := config.Load()
	if err != nil {
		fail(err)
	}
	if *provider != "" {
		if _, err := cfg.Provider(*provider); err != nil {
			fail(err)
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
		Continue:      *cont || (!*newSession && *sessionID == ""),
		SessionID:     *sessionID,
		Approval:      *approval,
		ContextWindow: prov.ContextWindow,
		MaxTurns:      *maxTurns,
		Auto:          *auto,
	}
	if err := tkui.Run(opts); err != nil {
		fail(err)
	}
}

func fail(err error) {
	home, _ := os.UserHomeDir()
	logDir := filepath.Join(home, ".tinyagent")
	_ = os.MkdirAll(logDir, 0o755)
	f, _ := os.OpenFile(filepath.Join(logDir, "gui-error.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if f != nil {
		fmt.Fprintf(f, "%s: %v\n", "tinyagent", err)
		f.Close()
	}
	os.Exit(1)
}
