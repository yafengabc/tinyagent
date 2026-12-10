package safe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveJail(t *testing.T) {
	dir := t.TempDir()
	ws, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Resolve("a/b.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Resolve("../outside.txt"); err == nil {
		t.Fatal("expected outside path to fail")
	}
	abs := filepath.Join(dir, "ok.txt")
	if _, err := ws.Resolve(abs); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Resolve(filepath.Join(dir, "..", "x")); err == nil {
		t.Fatal("expected .. to fail")
	}
}

func TestBackupUndo(t *testing.T) {
	dir := t.TempDir()
	ws, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Backup(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.UndoLast(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if strings.TrimSpace(string(got)) != "old" {
		t.Fatalf("got %q", got)
	}
}
