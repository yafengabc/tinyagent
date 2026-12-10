package tkui

import (
	"path/filepath"
	"strings"
	"testing"

	. "modernc.org/tk9.0"

	"github.com/yafengabc/tinyagent/internal/agent"
	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
)

// TestUI keeps all Tk-dependent checks in one function on purpose: tk9 must be
// used from the thread that created the interpreter, and each Go test/subtest
// runs on a fresh goroutine/thread. Do not split this into separate tests or
// t.Run subtests.
func TestUI(t *testing.T) {
	Initialize()
	defer Destroy(App)

	u := &ui{chat: Text(Wrap("char"))}
	u.renderHistory([]llm.Message{
		{Role: "user", Content: "第一轮任务"},
		{Role: "assistant", Content: "**完成** `code`"},
		{Role: "tool", Content: "ok"},
	})
	got := u.chat.Text()
	for _, want := range []string{"第一轮任务", "完成", "code", "ok"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}

	// Settings dialog: applying hy4-flash used to crash the GUI because
	// comboIndex called Current(-1), which Tk rejects.
	su := newTestUI(t)
	defer su.s.Close()
	dlg, mcb, save := su.showSettings()
	if dlg == nil || mcb == nil || save == nil {
		t.Fatal("settings dialog widgets missing")
	}
	mcb.Current(1) // hy4-flash
	if got := comboIndex(mcb, 4); got != 1 {
		t.Fatalf("combo index = %d, want 1", got)
	}
	done := make(chan struct{})
	TclAfter(0, func() {
		defer close(done)
		if err := su.applySettings("opencode-go", "hy4-flash", 131072, "edits"); err != nil {
			t.Error(err)
			return
		}
		Destroy(dlg)
	})
	for i := 0; i < 100; i++ {
		Update()
		select {
		case <-done:
			i = 100
		default:
		}
	}
	if got := su.s.Snapshot().Model; got != "hy4-flash" {
		t.Fatalf("model = %q", got)
	}
}

// newTestUI builds the minimal UI state needed by the settings dialog.
func newTestUI(t *testing.T) *ui {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TA_HOME", home)
	cfg := config.Default()
	cfg.Path = filepath.Join(home, "config.json")
	s, err := agent.New(agent.Options{
		Config:        cfg,
		ProviderName:  "opencode-go",
		Workspace:     t.TempDir(),
		Approval:      "edits",
		ContextWindow: 131072,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &ui{
		s:        s,
		activeID: s.Snapshot().SessionID,
		opts: agent.Options{
			Config:        cfg,
			ProviderName:  "opencode-go",
			ContextWindow: 131072,
			Approval:      "edits",
		},
		chat:   Text(Wrap("char")),
		status: TLabel(),
	}
}
