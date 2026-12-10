package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yafengabc/tinyagent/internal/llm"
)

func TestMoveToWorkspace(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	s, err := New(d1, "p", "m", "sid", 65536)
	if err != nil {
		t.Fatal(err)
	}
	s.State.Messages = []llm.Message{{Role: "user", Content: "hello"}}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveTo(d2); err != nil {
		t.Fatal(err)
	}
	if s.Dir != filepath.Join(d2, ".agent", "sessions", s.Meta.ID) {
		t.Fatalf("dir=%s", s.Dir)
	}
	if s.Meta.Workspace != d2 {
		t.Fatalf("workspace=%s", s.Meta.Workspace)
	}
	if _, err := os.Stat(filepath.Join(d1, ".agent", "sessions", s.Meta.ID)); !os.IsNotExist(err) {
		t.Fatal("old session dir still exists")
	}
	opened, err := Open(d2, s.Meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(opened.State.Messages) != 1 || opened.State.Messages[0].Content != "hello" {
		t.Fatalf("history=%+v", opened.State.Messages)
	}
	m, err := Lookup(s.Meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Workspace != d2 {
		t.Fatalf("index workspace=%s", m.Workspace)
	}
}
