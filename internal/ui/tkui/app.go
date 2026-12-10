package tkui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	. "modernc.org/tk9.0"
	_ "modernc.org/tk9.0/themes/azure"

	"github.com/yafengabc/tinyagent/internal/agent"
	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
	"github.com/yafengabc/tinyagent/internal/store"
)

type ui struct {
	s             *agent.Session
	activeID      string
	opts          agent.Options
	workspace     string
	sessions      map[string]*agent.Session
	pumps         map[string]chan struct{}
	pending       map[string]agent.Event
	partial       map[string]string
	errors        map[string]string
	busy          map[string]bool
	tabButtons    map[string]*TButtonWidget
	tabBar        *TFrameWidget
	chat          *TextWidget
	input         *TextWidget
	status        *TLabelWidget
	sendBtn       *TButtonWidget
	stopBtn       *TButtonWidget
	modelBtn      *TButtonWidget
	apprBtn       *TButtonWidget
	ctxBtn        *TButtonWidget
	compactBtn    *TButtonWidget
	reasonBtn     *TButtonWidget
	autoBtn       *TButtonWidget
	reasoningOn   bool
	reasoningOpen bool
	streamed      bool

	assistantBuf   strings.Builder
	assistantStart string
	mdLinks        int
}

func Run(opts agent.Options) error {
	s, err := agent.New(opts)
	if err != nil {
		return err
	}
	defer s.Close()
	restore := redirectCache(s.Workspace().Root)
	Initialize()
	restore()
	ActivateTheme("azure light")

	id := s.Snapshot().SessionID
	u := &ui{
		s:          s,
		activeID:   id,
		opts:       opts,
		workspace:  s.Workspace().Root,
		sessions:   map[string]*agent.Session{id: s},
		pumps:      map[string]chan struct{}{},
		pending:    map[string]agent.Event{},
		partial:    map[string]string{},
		errors:     map[string]string{},
		busy:       map[string]bool{},
		tabButtons: map[string]*TButtonWidget{},
	}
	done := make(chan struct{})
	u.pumps[id] = done
	u.build()
	go u.pump(s, id, done)
	App.Center().Wait()
	return nil
}

func (u *ui) build() {
	App.WmTitle("TinyAgent · " + filepath.Base(u.workspace))
	w, h := 1100, 760
	if sw, err := strconv.Atoi(WinfoScreenWidth(App)); err == nil && sw > 0 && w > sw-80 {
		w = sw - 80
	}
	if sh, err := strconv.Atoi(WinfoScreenHeight(App)); err == nil && sh > 0 && h > sh-100 {
		h = sh - 100
	}
	App.Configure(Width(w), Height(h))

	snap := u.s.Snapshot()
	bar := TFrame()
	Grid(bar, Row(0), Column(0), Columnspan(2), Sticky("ew"), Padx("6p"), Pady("2p"))
	u.modelBtn = bar.TButton(Txt(snap.Model), Command(func() { u.cycleModel() }))
	Grid(u.modelBtn, Row(0), Column(0), Sticky("w"), Padx("3p"))
	u.ctxBtn = bar.TButton(Txt(fmt.Sprintf("ctx %s", human(snap.Context.Window))), Command(func() { u.cycleContext() }))
	Grid(u.ctxBtn, Row(0), Column(1), Sticky("w"), Padx("3p"))
	u.apprBtn = bar.TButton(Txt("审批: "+snap.Approval), Command(func() { u.cycleApproval() }))
	Grid(u.apprBtn, Row(0), Column(2), Sticky("w"), Padx("3p"))
	setBtn := bar.TButton(Txt("设置"), Command(func() { u.showSettings() }))
	Grid(setBtn, Row(0), Column(3), Sticky("w"), Padx("3p"))
	memBtn := bar.TButton(Txt("记忆"), Command(func() { u.showMemory() }))
	Grid(memBtn, Row(0), Column(4), Sticky("w"), Padx("3p"))
	fileBtn := bar.TButton(Txt("文件"), Command(func() { u.showFiles() }))
	Grid(fileBtn, Row(0), Column(5), Sticky("w"), Padx("3p"))
	openDirBtn := bar.TButton(Txt("选择目录"), Command(func() { u.chooseFolder() }))
	Grid(openDirBtn, Row(0), Column(6), Sticky("w"), Padx("3p"))
	u.compactBtn = bar.TButton(Txt("压缩记忆"), Command(func() { u.compactNow() }))
	Grid(u.compactBtn, Row(0), Column(7), Sticky("w"), Padx("3p"))
	u.reasoningOn = true
	u.reasonBtn = bar.TButton(Txt("推理: 开"), Command(func() { u.toggleReasoning() }))
	Grid(u.reasonBtn, Row(0), Column(8), Sticky("w"), Padx("3p"))
	autoLabel := "长任务: 关"
	if snap.Auto {
		autoLabel = "长任务: 开"
	}
	u.autoBtn = bar.TButton(Txt(autoLabel), Command(func() { u.toggleAuto() }))
	Grid(u.autoBtn, Row(0), Column(9), Sticky("w"), Padx("3p"))

	u.tabBar = TFrame()
	Grid(u.tabBar, Row(1), Column(0), Columnspan(2), Sticky("ew"), Padx("6p"), Pady("2p"))

	var scroll *TScrollbarWidget
	u.chat = Text(Wrap("char"), Font("Microsoft YaHei UI", 10), State("disabled"),
		Yscrollcommand(func(e *Event) { e.ScrollSet(scroll) }), Padx("6p"), Pady("6p"))
	scroll = TScrollbar(Command(func(e *Event) { e.Yview(u.chat) }))
	Grid(u.chat, Row(2), Column(0), Sticky("nsew"), Padx("6p"))
	Grid(scroll, Row(2), Column(1), Sticky("ns"), Pady("6p"))

	u.input = Text(Height(3), Wrap("char"), Font("Microsoft YaHei UI", 10), Padx("4p"), Pady("4p"))
	Grid(u.input, Row(3), Column(0), Sticky("ew"), Padx("6p"), Pady("6p"))

	buttons := TFrame()
	u.sendBtn = buttons.TButton(Txt("发送"), Command(func() { u.send() }))
	u.stopBtn = buttons.TButton(Txt("停止"), State("disabled"), Command(func() { u.s.Cancel() }))
	Grid(u.sendBtn, Row(0), Column(0), Sticky("ew"), Pady("2p"))
	Grid(u.stopBtn, Row(1), Column(0), Sticky("ew"), Pady("2p"))
	Grid(buttons, Row(3), Column(1), Sticky("ns"), Pady("6p"))

	u.status = TLabel(Txt("ctx 0/0 · in 0 · out 0"))
	Grid(u.status, Row(4), Column(0), Columnspan(2), Sticky("ew"), Padx("6p"), Pady("2p"))
	Bind(u.status, "<Button-1>", Command(func(e *Event) { u.showUsage() }))

	GridRowConfigure(App, 2, Weight(1))
	GridColumnConfigure(App, 0, Weight(1))

	u.chat.TagConfigure("user", Foreground("#1a5fb4"), Font("Microsoft YaHei UI", 10, "bold"))
	u.chat.TagConfigure("assistant", Font("Microsoft YaHei UI", 10))
	u.chat.TagConfigure("tool", Foreground("#555555"), Font("Consolas", 9))
	u.chat.TagConfigure("error", Foreground("#c01c28"), Font("Microsoft YaHei UI", 10, "bold"))
	u.chat.TagConfigure("info", Foreground("#777777"), Font("Microsoft YaHei UI", 9, "italic"))
	u.chat.TagConfigure("reasoning", Foreground("#1a3d7c"), Font("Microsoft YaHei UI", 10, "italic"))
	u.chat.TagConfigure("md_h1", Font("Microsoft YaHei UI", 15, "bold"), Spacing1("8p"), Spacing3("4p"))
	u.chat.TagConfigure("md_h2", Font("Microsoft YaHei UI", 13, "bold"), Spacing1("6p"), Spacing3("3p"))
	u.chat.TagConfigure("md_h3", Font("Microsoft YaHei UI", 11, "bold"), Spacing1("4p"), Spacing3("2p"))
	u.chat.TagConfigure("md_bold", Font("Microsoft YaHei UI", 10, "bold"))
	u.chat.TagConfigure("md_italic", Font("Microsoft YaHei UI", 10, "italic"))
	u.chat.TagConfigure("md_strike", Overstrike(1))
	u.chat.TagConfigure("md_code", Font("Consolas", 9), Background("#f2f2f2"))
	u.chat.TagConfigure("md_codeblock", Font("Consolas", 9), Background("#f6f8fa"), Lmargin1("8p"), Lmargin2("8p"))
	u.chat.TagConfigure("md_quote", Foreground("#6a737d"), Lmargin1("14p"), Lmargin2("14p"))
	u.chat.TagConfigure("md_list", Lmargin1("18p"), Lmargin2("18p"))
	u.chat.TagConfigure("md_table", Font("Consolas", 9))
	u.chat.TagConfigure("md_link", Foreground("#0969da"), Underline(1))
	u.chat.TagConfigure("md_hr", Foreground("#d0d7de"))
	u.chat.TagConfigure("diff_add", Foreground("#1a7f37"))
	u.chat.TagConfigure("diff_del", Foreground("#cf222e"))
	u.chat.TagConfigure("code", Font("Consolas", 9), Background("#f2f2f2"))

	Bind(u.input, "<Return>", Command(func(e *Event) {
		u.send()
		e.SetReturnCodeBreak()
	}))
	Bind(u.input, "<Shift-Return>", Command(func(e *Event) {
		u.input.Insert("insert", "\n")
		e.SetReturnCodeBreak()
	}))
	Bind(App, "<Escape>", Command(func(e *Event) { u.s.Cancel() }))
	u.updateStatus()
	_ = store.SyncWorkspace(u.workspace)
	u.rebuildTabs()
	if h := u.s.History(); len(h) > 0 {
		u.add(fmt.Sprintf("已加载 %d 条历史消息\n", len(h)), "info")
		u.renderHistory(h)
	}
	if runtime.GOOS == "windows" {
		TclAfter(300*time.Millisecond, func() { maximizeWindow() })
	}
}

func (u *ui) approvalLabel(parent *TFrameWidget, mode string) {
	lbl := parent.TLabel(Txt("审批: " + mode))
	Grid(lbl, Row(0), Column(3), Sticky("w"), Padx("12p"))
}

func (u *ui) send() {
	text := strings.TrimSpace(u.input.Text())
	if text == "" || u.busy[u.activeID] {
		return
	}
	u.input.Clear()
	u.streamed = false
	u.busy[u.activeID] = true
	u.rebuildTabs()
	u.sendBtn.Configure(State("disabled"))
	u.stopBtn.Configure(State("normal"))
	u.s.Submit(text)
}

func (u *ui) cycleModel() {
	snap := u.s.Snapshot()
	if snap.Running {
		u.add("\n[info] 当前会话正在运行，先停止再切换模型\n", "info")
		return
	}
	models := []string{"deepseek-v4.1-flash", "hy4-flash", "deepseek-v4-pro"}
	if snap.Provider == "local" {
		models = []string{"minicpm5-q4km"}
	}
	next := models[0]
	for i, m := range models {
		if m == snap.Model && i+1 < len(models) {
			next = models[i+1]
			break
		}
	}
	u.s.SetModel(next)
	snap = u.s.Snapshot()
	u.modelBtn.Configure(Txt(snap.Model))
}

func (u *ui) cycleApproval() {
	snap := u.s.Snapshot()
	modes := []string{"edits", "readonly", "all", "yolo"}
	next := modes[0]
	for i, m := range modes {
		if m == snap.Approval && i+1 < len(modes) {
			next = modes[i+1]
			break
		}
	}
	u.s.SetApproval(next)
	u.apprBtn.Configure(Txt("审批: " + next))
}

func (u *ui) cycleContext() {
	snap := u.s.Snapshot()
	if snap.Running {
		u.add("\n[info] 当前会话正在运行，先停止再切换上下文\n", "info")
		return
	}
	windows := []int{32768, 65536, 131072, 262144, 524288, 1048576}
	next := windows[0]
	for i, n := range windows {
		if n == snap.Context.Window && i+1 < len(windows) {
			next = windows[i+1]
			break
		}
	}
	u.s.SetContextWindow(next)
	u.ctxBtn.Configure(Txt("ctx " + human(next)))
	u.updateStatus()
}

func (u *ui) newSession() {
	u.switchSession("")
}

func (u *ui) compactNow() {
	u.compactBtn.Configure(State("disabled"))
	go func() {
		sum, err := u.s.CompactNow()
		PostEvent(func() {
			u.compactBtn.Configure(State("normal"))
			if err != nil {
				u.add("\n[压缩失败] "+err.Error()+"\n", "error")
				return
			}
			u.add("\n[记忆压缩]\n"+sum+"\n", "info")
			u.updateStatus()
		}, false)
	}()
}

func (u *ui) toggleAuto() {
	snap := u.s.Snapshot()
	on := !snap.Auto
	u.s.SetAuto(on)
	if on {
		u.autoBtn.Configure(Txt("长任务: 开"))
	} else {
		u.autoBtn.Configure(Txt("长任务: 关"))
	}
	u.updateStatus()
}

func (u *ui) toggleReasoning() {
	u.reasoningOn = !u.reasoningOn
	if u.reasoningOn {
		u.reasonBtn.Configure(Txt("推理: 开"))
	} else {
		u.reasonBtn.Configure(Txt("推理: 关"))
	}
}

func (u *ui) rebuildTabs() {
	if u.tabBar == nil {
		return
	}
	for _, child := range WinfoChildren(u.tabBar.Window) {
		Destroy(child)
	}
	u.tabButtons = map[string]*TButtonWidget{}
	metas, _ := agent.ListAllSessions()
	cur := u.s.Snapshot().SessionID
	found := false
	col := 0
	for _, m := range metas {
		m := m
		if m.ID == cur {
			found = true
		}
		label := tabLabel(m)
		if m.ID == cur {
			label = "● " + label
		}
		if _, ok := u.pending[m.ID]; ok {
			label = "! " + label
		} else if u.errors[m.ID] != "" {
			label = "! " + label
		} else if u.busy[m.ID] {
			label = "▶ " + label
		}
		btn := u.tabBar.TButton(Txt(label), Command(func() {
			if m.ID != u.s.Snapshot().SessionID {
				u.switchSession(m.ID)
			}
		}))
		u.tabButtons[m.ID] = btn
		id := m.ID
		name := m.Name
		Bind(btn, "<Button-3>", Command(func(e *Event) {
			menu := Menu()
			menu.AddCommand(Lbl("重命名"), Command(func() { u.renameSession(id, name) }))
			menu.AddCommand(Lbl("删除会话"), Command(func() { u.deleteSession(id) }))
			Popup(menu.Window, e.XRoot, e.YRoot, "")
		}))
		Grid(btn, Row(0), Column(col), Sticky("w"), Padx("1p"))
		col++
	}
	if !found {
		m := store.Meta{ID: cur, Updated: time.Now().Format(time.RFC3339)}
		btn := u.tabBar.TButton(Txt(tabLabel(m)))
		btn.Configure(State("disabled"))
		Grid(btn, Row(0), Column(col), Sticky("w"), Padx("1p"))
		col++
	}
	plus := u.tabBar.TButton(Txt("+ 新会话"), Command(func() { u.switchSession("") }))
	Grid(plus, Row(0), Column(col), Sticky("w"), Padx("2p"))
}

func tabLabel(m store.Meta) string {
	name := strings.TrimSpace(m.Name)
	if name == "" {
		t := m.Updated
		if len(t) >= 16 {
			t = t[5:16]
			t = strings.ReplaceAll(t, "T", " ")
		}
		id := m.ID
		if len(id) > 6 {
			id = id[len(id)-6:]
		}
		name = t + " " + id
	}
	ws := filepath.Base(m.Workspace)
	if ws == "." || ws == "" {
		return short(name, 24)
	}
	return short(ws+" · "+name, 28)
}

func (u *ui) renameSession(id, current string) {
	dlg := Toplevel()
	dlg.WmTitle("重命名会话")
	dlg.Configure(Padx("8p"), Pady("8p"))
	txt := dlg.Text(Height(1), Width(42), Font("Microsoft YaHei UI", 10))
	txt.Insert("1.0", current)
	Grid(dlg.TLabel(Txt("会话名称")), Row(0), Column(0), Sticky("w"))
	Grid(txt, Row(1), Column(0), Sticky("ew"), Pady("4p"))
	btns := dlg.TFrame()
	save := btns.TButton(Txt("保存"), Command(func() {
		name := strings.TrimSpace(txt.Text())
		if name == "" {
			return
		}
		if id == u.s.Snapshot().SessionID {
			_ = u.s.SetSessionName(name)
		} else {
			ws := u.workspace
			if m, err := store.Lookup(id); err == nil && m.Workspace != "" {
				ws = m.Workspace
			}
			_ = store.Rename(ws, id, name)
		}
		Destroy(dlg)
		u.rebuildTabs()
	}))
	cancel := btns.TButton(Txt("取消"), Command(func() { Destroy(dlg) }))
	Grid(save, Row(0), Column(0), Padx("4p"))
	Grid(cancel, Row(0), Column(1), Padx("4p"))
	Grid(btns, Row(2), Column(0), Sticky("e"), Pady("4p"))
	dlg.Center()
}

func (u *ui) deleteSession(id string) {
	if MessageBox(Icon("warning"), Msg("删除会话 "+id+"？此操作不可撤销。"), Title("确认删除"), Type("yesno")) != "yes" {
		return
	}
	current := id == u.s.Snapshot().SessionID
	ws := u.workspace
	if m, err := store.Lookup(id); err == nil && m.Workspace != "" {
		ws = m.Workspace
	}
	u.dropSession(id)
	_ = store.Delete(ws, id)
	if current {
		metas, _ := agent.ListAllSessions()
		if len(metas) > 0 {
			u.switchSession(metas[0].ID)
		} else {
			u.opts.Workspace = ws
			u.switchSession("")
		}
		return
	}
	u.rebuildTabs()
}

func (u *ui) dropSession(id string) {
	if s := u.sessions[id]; s != nil {
		s.Cancel()
	}
	if done := u.pumps[id]; done != nil {
		close(done)
	}
	delete(u.sessions, id)
	delete(u.pumps, id)
	delete(u.pending, id)
	delete(u.partial, id)
	delete(u.errors, id)
	delete(u.busy, id)
}

func (u *ui) chooseFolder() {
	dir := ChooseDirectory(Title("选择工作目录"), Initialdir(u.workspace), Mustexist(true))
	if strings.TrimSpace(dir) == "" {
		return
	}
	if err := u.s.ChangeWorkspace(dir); err != nil {
		u.add("\n[error] "+err.Error()+"\n", "error")
		return
	}
	u.workspace = u.s.Workspace().Root
	u.opts.Workspace = u.workspace
	u.opts.SessionID = u.s.Snapshot().SessionID
	_ = config.SetLastWorkspace(u.workspace)
	App.WmTitle("TinyAgent · " + filepath.Base(u.workspace))
	u.updateStatus()
	u.rebuildTabs()
	u.add("\n[工作目录] "+u.workspace+"（当前会话已迁移）\n", "info")
}

func (u *ui) switchSession(id string) {
	if id != "" && id == u.activeID {
		return
	}
	ns := u.sessions[id]
	if ns == nil {
		if id != "" {
			if m, err := store.Lookup(id); err == nil && m.Workspace != "" {
				u.opts.Workspace = m.Workspace
				u.workspace = m.Workspace
			}
		}
		snap := u.s.Snapshot()
		u.opts.ProviderName = snap.Provider
		u.opts.Approval = snap.Approval
		u.opts.ContextWindow = snap.Context.Window
		u.opts.SessionID = id
		u.opts.Continue = false
		var err error
		ns, err = agent.New(u.opts)
		if err != nil {
			u.add("\n[error] "+err.Error()+"\n", "error")
			return
		}
		nid := ns.Snapshot().SessionID
		u.sessions[nid] = ns
		done := make(chan struct{})
		u.pumps[nid] = done
		go u.pump(ns, nid, done)
	}
	u.s = ns
	u.activeID = ns.Snapshot().SessionID
	u.workspace = ns.Workspace().Root
	u.opts.Workspace = u.workspace
	u.opts.SessionID = u.activeID
	_ = config.SetLastWorkspace(u.workspace)
	u.streamed = false
	u.reasoningOpen = false
	u.assistantStart = ""
	u.assistantBuf.Reset()
	App.WmTitle("TinyAgent · " + filepath.Base(u.workspace))
	u.chat.Configure(State("normal"))
	u.chat.Clear()
	u.chat.Configure(State("disabled"))
	h := ns.History()
	if len(h) > 0 {
		u.add(fmt.Sprintf("已加载 %d 条历史消息\n", len(h)), "info")
	}
	u.renderHistory(h)
	u.updateStatus()
	if partial := u.partial[u.activeID]; partial != "" {
		u.assistantStart = u.chat.Index("end")
		u.assistantBuf.WriteString(partial)
		u.streamed = true
		u.add("\n"+partial, "assistant")
	}
	if errText := u.errors[u.activeID]; errText != "" {
		u.add("\n[后台错误] "+errText+"\n", "error")
		delete(u.errors, u.activeID)
	}
	if u.busy[u.activeID] {
		u.sendBtn.Configure(State("disabled"))
		u.stopBtn.Configure(State("normal"))
		u.add("\n[后台运行中]\n", "info")
	} else {
		u.sendBtn.Configure(State("normal"))
		u.stopBtn.Configure(State("disabled"))
	}
	if id != "" {
		u.add("\n[opened session "+id+"]\n", "info")
	} else {
		u.add("新会话已开始。\n", "info")
	}
	if ev, ok := u.pending[u.activeID]; ok {
		delete(u.pending, u.activeID)
		u.showApproval(ev)
	}
	PostEvent(func() { u.rebuildTabs() }, false)
}

func (u *ui) showSessions() {
	metas, err := agent.ListAllSessions()
	if err != nil {
		u.add("\n[error] "+err.Error()+"\n", "error")
		return
	}
	dlg := Toplevel()
	dlg.WmTitle("会话")
	dlg.Configure(Padx("8p"), Pady("8p"))
	lb := dlg.Listbox(Height(14), Width(72))
	cur := u.s.Snapshot().SessionID
	sel := 0
	for i, m := range metas {
		label := fmt.Sprintf("%s  %s  %s", filepath.Base(m.Workspace), tabLabel(m), m.ID)
		lb.Insert("end", label)
		if m.ID == cur {
			sel = i
		}
	}
	if len(metas) > 0 {
		lb.SelectionSet(sel)
		lb.See(sel)
	}
	Grid(lb, Row(0), Column(0), Columnspan(3), Sticky("nsew"), Pady("4p"))
	openBtn := dlg.TButton(Txt("打开"), Command(func() {
		idx := lb.Curselection()
		if len(idx) == 0 || idx[0] >= len(metas) {
			return
		}
		id := metas[idx[0]].ID
		Destroy(dlg)
		u.switchSession(id)
	}))
	newBtn := dlg.TButton(Txt("新会话"), Command(func() {
		Destroy(dlg)
		u.switchSession("")
	}))
	closeBtn := dlg.TButton(Txt("关闭"), Command(func() { Destroy(dlg) }))
	Grid(openBtn, Row(1), Column(0), Sticky("w"), Padx("4p"))
	Grid(newBtn, Row(1), Column(1), Sticky("w"), Padx("4p"))
	Grid(closeBtn, Row(1), Column(2), Sticky("e"), Padx("4p"))
	dlg.Center()
}

func (u *ui) renderHistory(msgs []llm.Message) {
	for _, m := range msgs {
		switch m.Role {
		case "user":
			u.add("\n\n你\n"+m.Content+"\n", "user")
		case "assistant":
			if m.Content != "" {
				u.renderMarkdown(m.Content)
			}
			for _, tc := range m.ToolCalls {
				u.add("\n⚙ "+agent.FormatToolArgs(tc.Function.Name, tc.Function.Arguments)+"\n", "tool")
			}
		case "tool":
			u.add(indent(short(m.Content, 2000), "  ")+"\n", "tool")
		}
	}
}

func short(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func (u *ui) pump(s *agent.Session, id string, done chan struct{}) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var buf strings.Builder
	var kind agent.EventType
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		ev := agent.Event{Type: kind, Text: buf.String()}
		buf.Reset()
		kind = ""
		PostEvent(func() { u.handleEvent(s, id, ev) }, false)
	}
	for {
		select {
		case <-done:
			flush()
			return
		case ev, ok := <-s.Events():
			if !ok {
				flush()
				return
			}
			if ev.Type == agent.EvDelta || ev.Type == agent.EvReasoning {
				if kind != "" && kind != ev.Type {
					flush()
				}
				kind = ev.Type
				buf.WriteString(ev.Text)
				if buf.Len() >= 16*1024 {
					flush()
				}
				continue
			}
			flush()
			e := ev
			PostEvent(func() { u.handleEvent(s, id, e) }, false)
		case <-ticker.C:
			flush()
		}
	}
}

func (u *ui) handleEvent(s *agent.Session, id string, ev agent.Event) {
	if u.sessions[id] != s {
		return
	}
	if id == u.activeID {
		if ev.Type == agent.EvTurnEnd || ev.Type == agent.EvError {
			delete(u.busy, id)
			u.rebuildTabs()
		}
		u.apply(ev)
		return
	}
	switch ev.Type {
	case agent.EvDelta:
		u.partial[id] += ev.Text
		u.busy[id] = true
	case agent.EvToolStart:
		delete(u.partial, id)
		u.busy[id] = true
	case agent.EvDone:
		delete(u.partial, id)
	case agent.EvApproval:
		u.pending[id] = ev
		u.busy[id] = true
		u.rebuildTabs()
	case agent.EvTurnEnd:
		delete(u.partial, id)
		delete(u.busy, id)
		u.rebuildTabs()
	case agent.EvError:
		u.errors[id] = ev.Text
		delete(u.busy, id)
		u.rebuildTabs()
	}
}

func (u *ui) apply(ev agent.Event) {
	switch ev.Type {
	case agent.EvUser:
		u.finishAssistant()
		delete(u.partial, u.activeID)
		delete(u.errors, u.activeID)
		u.streamed = false
		u.reasoningOpen = false
		u.add("\n\n你\n", "user")
		u.add(ev.Text+"\n", "")
	case agent.EvReasoning:
		if !u.reasoningOn {
			break
		}
		if !u.reasoningOpen {
			u.add("\n\n💭 推理\n", "reasoning")
			u.reasoningOpen = true
		}
		u.add(ev.Text, "reasoning")
	case agent.EvDelta:
		u.streamed = true
		if u.reasoningOpen {
			u.add("\n", "")
			u.reasoningOpen = false
		}
		if u.assistantStart == "" {
			u.assistantStart = u.chat.Index("end")
		}
		u.assistantBuf.WriteString(ev.Text)
		u.partial[u.activeID] = u.assistantBuf.String()
		u.add(ev.Text, "assistant")
	case agent.EvToolStart:
		u.finishAssistant()
		delete(u.partial, u.activeID)
		u.reasoningOpen = false
		u.add("\n\n⚙ "+ev.Tool+" "+ev.Args+"\n", "tool")
	case agent.EvPreview:
		u.addDiff(ev.Preview)
	case agent.EvToolEnd:
		u.add(indent(ev.Text, "  ")+"\n", "tool")
	case agent.EvApproval:
		u.showApproval(ev)
	case agent.EvError:
		u.finishAssistant()
		delete(u.partial, u.activeID)
		u.add("\n[error] "+ev.Text+"\n", "error")
	case agent.EvDone:
		u.finishAssistant()
		delete(u.partial, u.activeID)
		if !u.streamed && ev.Text != "" {
			u.renderMarkdown("\n" + ev.Text + "\n")
		}
	case agent.EvInfo:
		u.add("\n[info] "+ev.Text+"\n", "info")
	case agent.EvUsage:
		u.updateStatus()
	case agent.EvTurnEnd:
		u.finishAssistant()
		delete(u.partial, u.activeID)
		delete(u.errors, u.activeID)
		u.sendBtn.Configure(State("normal"))
		u.stopBtn.Configure(State("disabled"))
		u.reasoningOpen = false
		u.add("\n", "")
	}
}

func (u *ui) finishAssistant() {
	if u.assistantStart == "" {
		return
	}
	start := u.assistantStart
	u.assistantStart = ""
	text := u.assistantBuf.String()
	u.assistantBuf.Reset()
	if strings.TrimSpace(text) == "" {
		return
	}
	u.chat.Configure(State("normal"))
	u.chat.Delete(start, "end")
	u.renderMarkdown(text)
}

func (u *ui) showFiles() {
	var files []string
	skip := map[string]bool{".git": true, "node_modules": true, "dist": true, "target": true, "__pycache__": true, ".agent": true}
	_ = filepath.WalkDir(u.workspace, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != u.workspace && skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(u.workspace, p)
		if err == nil {
			files = append(files, filepath.ToSlash(rel))
		}
		if len(files) >= 800 {
			return fs.SkipAll
		}
		return nil
	})
	dlg := Toplevel()
	dlg.WmTitle("文件（只读）")
	dlg.Configure(Padx("8p"), Pady("8p"))
	lb := dlg.Listbox(Height(18), Width(70))
	for _, f := range files {
		lb.Insert("end", f)
	}
	Grid(lb, Row(0), Column(0), Columnspan(2), Sticky("nsew"), Pady("4p"))
	openBtn := dlg.TButton(Txt("预览"), Command(func() {
		sel := lb.Curselection()
		if len(sel) == 0 || sel[0] >= len(files) {
			return
		}
		u.previewFile(files[sel[0]])
	}))
	closeBtn := dlg.TButton(Txt("关闭"), Command(func() { Destroy(dlg) }))
	Grid(openBtn, Row(1), Column(0), Sticky("w"), Padx("4p"))
	Grid(closeBtn, Row(1), Column(1), Sticky("e"), Padx("4p"))
	dlg.Center()
}

func (u *ui) previewFile(rel string) {
	full := filepath.Join(u.workspace, filepath.FromSlash(rel))
	data, err := os.ReadFile(full)
	if err != nil {
		u.add("\n[error] "+err.Error()+"\n", "error")
		return
	}
	if len(data) > 256<<10 {
		data = data[:256<<10]
	}
	dlg := Toplevel()
	dlg.WmTitle(rel)
	dlg.Configure(Padx("8p"), Pady("8p"))
	txt := dlg.Text(Height(24), Width(100), Wrap("none"), Font("Consolas", 9))
	txt.Insert("1.0", string(data))
	txt.Configure(State("disabled"))
	Grid(txt, Row(0), Column(0), Sticky("nsew"))
	closeBtn := dlg.TButton(Txt("关闭"), Command(func() { Destroy(dlg) }))
	Grid(closeBtn, Row(1), Column(0), Sticky("e"), Pady("4p"))
	dlg.Center()
}

func (u *ui) showSettings() (dlg *ToplevelWidget, mcb *TComboboxWidget, save *TButtonWidget) {
	snap := u.s.Snapshot()
	providers := make([]string, 0, len(u.opts.Config.Providers))
	for name := range u.opts.Config.Providers {
		providers = append(providers, name)
	}
	sort.Strings(providers)
	models := []string{"deepseek-v4.1-flash", "hy4-flash", "deepseek-v4-pro", "minicpm5-q4km"}
	contexts := []string{"32K", "64K", "128K", "256K", "512K", "1M"}
	approvals := []string{"edits", "readonly", "all", "yolo"}

	dlg = Toplevel()
	dlg.WmTitle("设置")
	dlg.Configure(Padx("10p"), Pady("10p"))
	pcb := dlg.TCombobox(Values(providers), Width(24))
	pcb.Current(indexOf(providers, snap.Provider))
	mcb = dlg.TCombobox(Values(models), Width(30))
	mcb.Current(indexOf(models, snap.Model))
	ccb := dlg.TCombobox(Values(contexts), Width(12))
	ccb.Current(contextIndex(snap.Context.Window))
	acb := dlg.TCombobox(Values(approvals), Width(12))
	acb.Current(indexOf(approvals, snap.Approval))

	Grid(dlg.TLabel(Txt("Provider")), Row(0), Column(0), Sticky("w"), Pady("4p"))
	Grid(pcb, Row(0), Column(1), Sticky("w"), Padx("8p"), Pady("4p"))
	Grid(dlg.TLabel(Txt("Model")), Row(1), Column(0), Sticky("w"), Pady("4p"))
	Grid(mcb, Row(1), Column(1), Sticky("w"), Padx("8p"), Pady("4p"))
	Grid(dlg.TLabel(Txt("Context")), Row(2), Column(0), Sticky("w"), Pady("4p"))
	Grid(ccb, Row(2), Column(1), Sticky("w"), Padx("8p"), Pady("4p"))
	Grid(dlg.TLabel(Txt("Approval")), Row(3), Column(0), Sticky("w"), Pady("4p"))
	Grid(acb, Row(3), Column(1), Sticky("w"), Padx("8p"), Pady("4p"))

	btns := dlg.TFrame()
	save = btns.TButton(Txt("应用"), Command(func() {
		pi := comboIndex(pcb, len(providers))
		mi := comboIndex(mcb, len(models))
		ci := comboIndex(ccb, len(contexts))
		ai := comboIndex(acb, len(approvals))
		if err := u.applySettings(providers[pi], models[mi], []int{32768, 65536, 131072, 262144, 524288, 1048576}[ci], approvals[ai]); err != nil {
			u.add("\n[error] "+err.Error()+"\n", "error")
			return
		}
		Destroy(dlg)
	}))
	cancel := btns.TButton(Txt("取消"), Command(func() { Destroy(dlg) }))
	Grid(save, Row(0), Column(0), Padx("4p"))
	Grid(cancel, Row(0), Column(1), Padx("4p"))
	Grid(btns, Row(4), Column(0), Columnspan(2), Sticky("e"), Pady("8p"))
	dlg.Center()
	return dlg, mcb, save
}

// applySettings applies the settings dialog values. It returns an error
// instead of panicking so the dialog can stay open when saving fails.
func (u *ui) applySettings(provider, model string, ctx int, approval string) error {
	if u.s.Snapshot().Running {
		return fmt.Errorf("当前会话正在运行，请先停止再修改设置")
	}
	if provider == "local" && model != "minicpm5-q4km" {
		model = "minicpm5-q4km"
	}
	if provider != "local" && model == "minicpm5-q4km" {
		model = "deepseek-v4.1-flash"
	}
	if err := u.s.SetProvider(provider); err != nil {
		return err
	}
	u.s.SetContextWindow(ctx)
	u.s.SetApproval(approval)
	u.s.SetModel(model)
	u.opts.ProviderName = provider
	u.opts.ContextWindow = ctx
	u.opts.Approval = approval
	u.opts.SessionID = u.s.Snapshot().SessionID
	u.opts.Config.Default = provider
	if p := u.opts.Config.Providers[provider]; p != nil {
		p.Model = model
		p.ContextWindow = ctx
	}
	u.opts.Config.Approval = approval
	if err := u.opts.Config.Save(); err != nil {
		return err
	}
	u.updateStatus()
	return nil
}

func indexOf(list []string, v string) int {
	for i, s := range list {
		if s == v {
			return i
		}
	}
	return 0
}

func contextIndex(n int) int {
	switch {
	case n <= 32768:
		return 0
	case n <= 65536:
		return 1
	case n <= 131072:
		return 2
	case n <= 262144:
		return 3
	case n <= 524288:
		return 4
	default:
		return 5
	}
}

func comboIndex(cb *TComboboxWidget, n int) int {
	// Current(nil) reads the selected index; passing -1 would try to set it
	// and Tk panics with `index "-1" out of range`.
	i, err := strconv.Atoi(strings.TrimSpace(cb.Current(nil)))
	if err != nil || i < 0 || i >= n {
		return 0
	}
	return i
}

func (u *ui) showMemory() {
	dlg := Toplevel()
	dlg.WmTitle("记忆")
	dlg.Configure(Padx("8p"), Pady("8p"))
	project := dlg.Text(Height(12), Width(80), Wrap("word"), Font("Consolas", 9))
	global := dlg.Text(Height(10), Width(80), Wrap("word"), Font("Consolas", 9))
	project.Insert("1.0", u.s.ReadMemory("project"))
	global.Insert("1.0", u.s.ReadMemory("global"))
	Grid(dlg.TLabel(Txt("项目 .agent/context.md")), Row(0), Column(0), Sticky("w"))
	Grid(project, Row(1), Column(0), Sticky("nsew"), Pady("2p"))
	Grid(dlg.TLabel(Txt("全局 ~/.tinyagent/memory.md")), Row(2), Column(0), Sticky("w"), Pady("4p"))
	Grid(global, Row(3), Column(0), Sticky("nsew"), Pady("2p"))
	btns := dlg.TFrame()
	saveP := btns.TButton(Txt("保存项目"), Command(func() {
		if err := u.s.WriteMemory("project", project.Text()); err != nil {
			u.add("\n[error] "+err.Error()+"\n", "error")
		}
	}))
	saveG := btns.TButton(Txt("保存全局"), Command(func() {
		if err := u.s.WriteMemory("global", global.Text()); err != nil {
			u.add("\n[error] "+err.Error()+"\n", "error")
		}
	}))
	closeBtn := btns.TButton(Txt("关闭"), Command(func() { Destroy(dlg) }))
	Grid(saveP, Row(0), Column(0), Padx("4p"))
	Grid(saveG, Row(0), Column(1), Padx("4p"))
	Grid(closeBtn, Row(0), Column(2), Padx("4p"))
	Grid(btns, Row(4), Column(0), Sticky("e"), Pady("4p"))
	dlg.Center()
}

func (u *ui) showUsage() {
	snap := u.s.Snapshot()
	dlg := Toplevel()
	dlg.WmTitle("Token 用量")
	dlg.Configure(Padx("8p"), Pady("8p"))
	txt := dlg.Text(Height(18), Width(90), Wrap("none"), Font("Consolas", 9))
	var b strings.Builder
	fmt.Fprintf(&b, "session: %s\n", snap.SessionID)
	fmt.Fprintf(&b, "input: %d\noutput: %d\ncached: %d\nreasoning: %d\nrequests: %d\n", snap.Usage.Input, snap.Usage.Output, snap.Usage.Cached, snap.Usage.Reasoning, snap.Usage.Requests)
	fmt.Fprintf(&b, "context: %d/%d (%.1f%%)\n\n", snap.Context.Tokens, snap.Context.Window, snap.Context.Percent)
	data, err := os.ReadFile(filepath.Join(u.s.Store().Dir, "usage.jsonl"))
	if err == nil {
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) > 60 {
			lines = lines[len(lines)-60:]
		}
		b.WriteString(strings.Join(lines, "\n"))
	}
	txt.Insert("1.0", b.String())
	txt.Configure(State("disabled"))
	Grid(txt, Row(0), Column(0), Sticky("nsew"))
	closeBtn := dlg.TButton(Txt("关闭"), Command(func() { Destroy(dlg) }))
	Grid(closeBtn, Row(1), Column(0), Sticky("e"), Pady("4p"))
	dlg.Center()
}

func (u *ui) showApproval(ev agent.Event) {
	dlg := Toplevel()
	dlg.WmTitle("需要确认")
	dlg.Configure(Padx("8p"), Pady("8p"))
	body := ev.Tool + " " + ev.Args
	if ev.Preview != "" {
		body += "\n\n" + ev.Preview
	}
	txt := dlg.Text(Height(12), Width(90), Wrap("none"), Font("Consolas", 9))
	txt.TagConfigure("add", Foreground("#1a7f37"))
	txt.TagConfigure("del", Foreground("#cf222e"))
	for _, line := range strings.Split(body, "\n") {
		tag := ""
		if strings.HasPrefix(line, "+") {
			tag = "add"
		} else if strings.HasPrefix(line, "-") {
			tag = "del"
		}
		if tag == "" {
			txt.Insert("end", line+"\n")
		} else {
			txt.Insert("end", line+"\n", tag)
		}
	}
	txt.Configure(State("disabled"))
	Grid(txt, Row(0), Column(0), Columnspan(3), Sticky("nsew"), Padx("4p"), Pady("4p"))
	yes := dlg.TButton(Txt("允许"), Command(func() {
		u.s.Approve(ev.ID, "yes")
		Destroy(dlg)
	}))
	no := dlg.TButton(Txt("拒绝"), Command(func() {
		u.s.Approve(ev.ID, "no")
		Destroy(dlg)
	}))
	always := dlg.TButton(Txt("本会话总是允许"), Command(func() {
		u.s.Approve(ev.ID, "always")
		Destroy(dlg)
	}))
	Grid(yes, Row(1), Column(0), Sticky("e"), Padx("4p"), Pady("4p"))
	Grid(no, Row(1), Column(1), Sticky("e"), Padx("4p"), Pady("4p"))
	Grid(always, Row(1), Column(2), Sticky("e"), Padx("4p"), Pady("4p"))
	dlg.Center()
}

func (u *ui) addDiff(s string) {
	u.chat.Configure(State("normal"))
	for _, line := range strings.Split(s, "\n") {
		tag := "code"
		if strings.HasPrefix(line, "+") {
			tag = "diff_add"
		} else if strings.HasPrefix(line, "-") {
			tag = "diff_del"
		}
		u.chat.Insert("end", line+"\n", tag)
	}
	u.chat.Configure(State("disabled"))
	u.chat.See("end")
}

func (u *ui) add(text, tag string) {
	u.chat.Configure(State("normal"))
	if tag != "" {
		u.chat.Insert("end", text, tag)
	} else {
		u.chat.Insert("end", text)
	}
	u.chat.Configure(State("disabled"))
	u.chat.See("end")
}

func (u *ui) updateStatus() {
	snap := u.s.Snapshot()
	u.status.Configure(Txt(fmt.Sprintf(
		"ctx %s/%s (%.1f%%) · in %s · out %s · cache %s · approval %s",
		human(snap.Context.Tokens), human(snap.Context.Window), snap.Context.Percent,
		human(snap.Usage.Input), human(snap.Usage.Output), human(snap.Usage.Cached), snap.Approval)))
	if u.ctxBtn != nil {
		u.ctxBtn.Configure(Txt("ctx " + human(snap.Context.Window)))
	}
	if u.modelBtn != nil {
		u.modelBtn.Configure(Txt(snap.Model))
	}
	if u.apprBtn != nil {
		u.apprBtn.Configure(Txt("审批: " + snap.Approval))
	}
	if u.autoBtn != nil {
		if snap.Auto {
			u.autoBtn.Configure(Txt("长任务: 开"))
		} else {
			u.autoBtn.Configure(Txt("长任务: 关"))
		}
	}
}

func human(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

func redirectCache(workspace string) func() {
	cache := filepath.Join(workspace, ".agent", "cache", "tk")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return func() {}
	}
	switch runtime.GOOS {
	case "windows":
		old, had := os.LookupEnv("LOCALAPPDATA")
		os.Setenv("LOCALAPPDATA", cache)
		return func() {
			if had {
				os.Setenv("LOCALAPPDATA", old)
			} else {
				os.Unsetenv("LOCALAPPDATA")
			}
		}
	case "linux":
		old, had := os.LookupEnv("XDG_CACHE_HOME")
		os.Setenv("XDG_CACHE_HOME", cache)
		return func() {
			if had {
				os.Setenv("XDG_CACHE_HOME", old)
			} else {
				os.Unsetenv("XDG_CACHE_HOME")
			}
		}
	}
	return func() {}
}
