package store

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yafengabc/tinyagent/internal/config"
	"github.com/yafengabc/tinyagent/internal/llm"
)

type UsageTotals struct {
	Input     int  `json:"input"`
	Output    int  `json:"output"`
	Total     int  `json:"total"`
	Cached    int  `json:"cached"`
	Reasoning int  `json:"reasoning"`
	Requests  int  `json:"requests"`
	Estimated bool `json:"estimated,omitempty"`
}

func (u *UsageTotals) Add(usage *llm.Usage, estimated bool) {
	if usage == nil {
		return
	}
	u.Input += usage.PromptTokens
	u.Output += usage.CompletionTokens
	if usage.TotalTokens > 0 {
		u.Total += usage.TotalTokens
	} else {
		u.Total += usage.PromptTokens + usage.CompletionTokens
	}
	u.Cached += usage.Cached()
	u.Reasoning += usage.Reasoning()
	u.Requests++
	if estimated {
		u.Estimated = true
	}
}

type UsageRecord struct {
	Time      string `json:"time"`
	Kind      string `json:"kind"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Input     int    `json:"input"`
	Output    int    `json:"output"`
	Cached    int    `json:"cached"`
	Reasoning int    `json:"reasoning"`
	TTFTms    int64  `json:"ttft_ms"`
	ElapsedMs int64  `json:"elapsed_ms"`
	Estimated bool   `json:"estimated,omitempty"`
}

type Meta struct {
	ID          string      `json:"id"`
	Name        string      `json:"name,omitempty"`
	Created     string      `json:"created"`
	Updated     string      `json:"updated"`
	Workspace   string      `json:"workspace"`
	Provider    string      `json:"provider"`
	Model       string      `json:"model"`
	OpenCodeSID string      `json:"opencode_session"`
	Messages    int         `json:"messages"`
	Usage       UsageTotals `json:"usage"`
}

func Rename(workspace, id, name string) error {
	dir := filepath.Join(workspace, ".agent", "sessions", id)
	path := filepath.Join(dir, "meta.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var m Meta
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	m.Name = strings.TrimSpace(name)
	if err := writeJSON(path, m); err != nil {
		return err
	}
	updateIndex(m)
	return nil
}

func Delete(workspace, id string) error {
	dir := filepath.Join(workspace, ".agent", "sessions", id)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	removeIndex(id)
	return nil
}

var indexMu sync.Mutex

func indexFile() string {
	return filepath.Join(config.Home(), "sessions.json")
}

func readIndex() []Meta {
	data, err := os.ReadFile(indexFile())
	if err != nil {
		return nil
	}
	var items []Meta
	_ = json.Unmarshal(data, &items)
	return items
}

func writeIndex(items []Meta) error {
	if err := os.MkdirAll(config.Home(), 0o755); err != nil {
		return err
	}
	return writeJSON(indexFile(), items)
}

func updateIndex(m Meta) {
	indexMu.Lock()
	defer indexMu.Unlock()
	items := readIndex()
	replaced := false
	for i := range items {
		if items[i].ID == m.ID {
			items[i] = m
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, m)
	}
	_ = writeIndex(items)
}

func removeIndex(id string) {
	indexMu.Lock()
	defer indexMu.Unlock()
	items := readIndex()
	out := items[:0]
	for _, m := range items {
		if m.ID != id {
			out = append(out, m)
		}
	}
	_ = writeIndex(out)
}

func Lookup(id string) (Meta, error) {
	for _, m := range readIndex() {
		if m.ID == id {
			return m, nil
		}
	}
	return Meta{}, fmt.Errorf("session not found: %s", id)
}

func SyncWorkspace(workspace string) error {
	metas, err := List(workspace)
	if err != nil {
		return err
	}
	for _, m := range metas {
		updateIndex(m)
	}
	return nil
}

func ListAll() ([]Meta, error) {
	items := readIndex()
	if len(items) == 0 {
		if lw := config.LastWorkspace(); lw != "" {
			_ = SyncWorkspace(lw)
			items = readIndex()
		}
	}
	var out []Meta
	for _, item := range items {
		if item.Workspace == "" {
			continue
		}
		metas, err := List(item.Workspace)
		if err != nil {
			continue
		}
		for _, m := range metas {
			if m.ID == item.ID {
				out = append(out, m)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Updated != out[j].Updated {
			return out[i].Updated > out[j].Updated
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func LatestGlobal() (Meta, error) {
	metas, err := ListAll()
	if err != nil {
		return Meta{}, err
	}
	if len(metas) == 0 {
		return Meta{}, fmt.Errorf("no sessions")
	}
	for _, m := range metas {
		if m.Messages > 0 {
			return m, nil
		}
	}
	return metas[0], nil
}

func (m Meta) DisplayName() string {
	if strings.TrimSpace(m.Name) != "" {
		return strings.TrimSpace(m.Name)
	}
	id := m.ID
	if len(id) > 6 {
		id = id[len(id)-6:]
	}
	return id
}

type Todo struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Verify   string `json:"verify,omitempty"`
	Status   string `json:"status"`
	Result   string `json:"result,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
}

type Task struct {
	Goal       string   `json:"goal"`
	Acceptance []string `json:"acceptance,omitempty"`
	Todos      []Todo   `json:"todos"`
	Phase      string   `json:"phase"`
	Created    string   `json:"created"`
}

type State struct {
	// Messages live in messages.jsonl, not state.json. Keeping them out of
	// state.json avoids rewriting the whole history on every save.
	Messages      []llm.Message `json:"-"`
	Usage         UsageTotals   `json:"usage"`
	Provider      string        `json:"provider"`
	Model         string        `json:"model"`
	Approval      string        `json:"approval"`
	ContextWindow int           `json:"context_window"`
	Auto          bool          `json:"auto,omitempty"`
	Task          *Task         `json:"task,omitempty"`
	Summary       string        `json:"summary,omitempty"`
	TokenRatio    float64       `json:"token_ratio,omitempty"`
}

type Store struct {
	Dir     string
	Meta    Meta
	State   State
	written int // messages already persisted to messages.jsonl
}

func New(workspace, provider, model, opencodeSID string, contextWindow int) (*Store, error) {
	id := time.Now().Format("20060102-150405") + "-" + randHex(3)
	dir := filepath.Join(workspace, ".agent", "sessions", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	now := time.Now().Format(time.RFC3339)
	s := &Store{
		Dir: dir,
		Meta: Meta{
			ID:          id,
			Created:     now,
			Updated:     now,
			Workspace:   workspace,
			Provider:    provider,
			Model:       model,
			OpenCodeSID: opencodeSID,
		},
		State: State{
			Provider:      provider,
			Model:         model,
			ContextWindow: contextWindow,
		},
	}
	if err := s.Save(); err != nil {
		return nil, err
	}
	return s, nil
}

func Open(workspace, id string) (*Store, error) {
	dir := filepath.Join(workspace, ".agent", "sessions", id)
	if _, err := os.Stat(dir); err != nil {
		return nil, err
	}
	s := &Store{Dir: dir}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func List(workspace string) ([]Meta, error) {
	base := filepath.Join(workspace, ".agent", "sessions")
	entries, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	type listed struct {
		meta Meta
		mod  time.Time
	}
	var items []listed
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		metaPath := filepath.Join(base, e.Name(), "meta.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var m Meta
		if json.Unmarshal(data, &m) == nil && m.ID != "" {
			if m.Messages == 0 {
				if state, err := os.ReadFile(filepath.Join(base, e.Name(), "state.json")); err == nil {
					var st State
					if json.Unmarshal(state, &st) == nil {
						m.Messages = len(st.Messages)
					}
				}
			}
			fi, _ := os.Stat(metaPath)
			var mod time.Time
			if fi != nil {
				mod = fi.ModTime()
			}
			items = append(items, listed{meta: m, mod: mod})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].mod.Equal(items[j].mod) {
			return items[i].mod.After(items[j].mod)
		}
		return items[i].meta.ID > items[j].meta.ID
	})
	metas := make([]Meta, 0, len(items))
	for _, it := range items {
		metas = append(metas, it.meta)
	}
	return metas, nil
}

func Latest(workspace string) (*Store, error) {
	metas, err := List(workspace)
	if err != nil {
		return nil, err
	}
	if len(metas) == 0 {
		return nil, fmt.Errorf("no sessions")
	}
	for _, m := range metas {
		if m.Messages > 0 {
			return Open(workspace, m.ID)
		}
	}
	return Open(workspace, metas[0].ID)
}

func (s *Store) load() error {
	data, err := os.ReadFile(filepath.Join(s.Dir, "meta.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.Meta); err != nil {
		return err
	}
	data, err = os.ReadFile(filepath.Join(s.Dir, "state.json"))
	if err == nil {
		if err := json.Unmarshal(data, &s.State); err != nil {
			return err
		}
	}
	// messages.jsonl is authoritative. Older state.json files also embedded
	// messages, so fall back to that when the jsonl is missing.
	msgs, mErr := readMessages(filepath.Join(s.Dir, "messages.jsonl"))
	if mErr == nil && len(msgs) > 0 {
		s.State.Messages = msgs
	} else if data != nil {
		var legacy struct {
			Messages []llm.Message `json:"messages"`
		}
		if json.Unmarshal(data, &legacy) == nil && len(legacy.Messages) > 0 {
			s.State.Messages = legacy.Messages
		}
	}
	s.written = len(s.State.Messages)
	return nil
}

func readMessages(path string) ([]llm.Message, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []llm.Message
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 32*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m llm.Message
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue
		}
		out = append(out, m)
	}
	return out, sc.Err()
}

// MoveTo relocates this session directory to another workspace.
func (s *Store) MoveTo(workspace string) error {
	base := filepath.Join(workspace, ".agent", "sessions")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(base, s.Meta.ID)
	if s.Dir != dest {
		if _, err := os.Stat(dest); err == nil {
			return fmt.Errorf("session already exists in target workspace: %s", dest)
		}
		if err := os.Rename(s.Dir, dest); err != nil {
			if err := copyTree(s.Dir, dest); err != nil {
				return err
			}
			_ = os.RemoveAll(s.Dir)
		}
		s.Dir = dest
	}
	s.Meta.Workspace = workspace
	return s.Save()
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}

func (s *Store) Save() error {
	now := time.Now().Format(time.RFC3339)
	s.Meta.Updated = now
	s.Meta.Usage = s.State.Usage
	s.Meta.Messages = len(s.State.Messages)
	if err := writeJSON(filepath.Join(s.Dir, "meta.json"), s.Meta); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(s.Dir, "state.json"), s.State); err != nil {
		return err
	}
	if err := s.syncMessages(); err != nil {
		return err
	}
	updateIndex(s.Meta)
	return nil
}

// syncMessages appends only new messages. A shorter history (compaction)
// triggers a full rewrite.
func (s *Store) syncMessages() error {
	path := filepath.Join(s.Dir, "messages.jsonl")
	if s.written > len(s.State.Messages) {
		return s.rewriteMessages()
	}
	if s.written == len(s.State.Messages) {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, m := range s.State.Messages[s.written:] {
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	s.written = len(s.State.Messages)
	return nil
}

func (s *Store) rewriteMessages() error {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for _, m := range s.State.Messages {
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "messages.jsonl"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	s.written = len(s.State.Messages)
	return nil
}

func (s *Store) AppendUsage(rec UsageRecord) error {
	data, _ := json.Marshal(rec)
	f, err := os.OpenFile(filepath.Join(s.Dir, "usage.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
