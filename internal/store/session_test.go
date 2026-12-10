package store

import (
	"testing"
	"time"

	"github.com/yafengabc/tinyagent/internal/llm"
)

func TestListAndOpen(t *testing.T) {
	dir := t.TempDir()
	s1, err := New(dir, "p", "m", "sid1", 65536)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	s2, err := New(dir, "p", "m", "sid2", 65536)
	if err != nil {
		t.Fatal(err)
	}
	metas, err := List(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 2 {
		t.Fatalf("metas=%d", len(metas))
	}
	if metas[0].ID != s2.Meta.ID {
		t.Fatalf("latest=%s want %s", metas[0].ID, s2.Meta.ID)
	}
	opened, err := Open(dir, s1.Meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Meta.OpenCodeSID != "sid1" {
		t.Fatalf("opened=%+v", opened.Meta)
	}
	if err := Rename(dir, s1.Meta.ID, "my task"); err != nil {
		t.Fatal(err)
	}
	opened, _ = Open(dir, s1.Meta.ID)
	if opened.Meta.Name != "my task" {
		t.Fatalf("name=%q", opened.Meta.Name)
	}
	if err := Delete(dir, s1.Meta.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, s1.Meta.ID); err == nil {
		t.Fatal("deleted session still opens")
	}
}

func TestLatestPrefersNonEmpty(t *testing.T) {
	dir := t.TempDir()
	empty, err := New(dir, "p", "m", "sid1", 65536)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	full, err := New(dir, "p", "m", "sid2", 65536)
	if err != nil {
		t.Fatal(err)
	}
	full.State.Messages = []llm.Message{{Role: "user", Content: "hello"}}
	if err := full.Save(); err != nil {
		t.Fatal(err)
	}
	// Make the empty session newer than the non-empty one.
	if err := empty.Save(); err != nil {
		t.Fatal(err)
	}
	latest, err := Latest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Meta.ID != full.Meta.ID {
		t.Fatalf("latest=%s want non-empty %s", latest.Meta.ID, full.Meta.ID)
	}
}
