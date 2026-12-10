package store

import (
	"testing"
)

func TestGlobalIndex(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	s1, err := New(d1, "p", "m", "sid1", 65536)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := New(d2, "p", "m", "sid2", 65536)
	if err != nil {
		t.Fatal(err)
	}
	if err := SyncWorkspace(d1); err != nil {
		t.Fatal(err)
	}
	if err := SyncWorkspace(d2); err != nil {
		t.Fatal(err)
	}
	all, err := ListAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 2 {
		t.Fatalf("all=%d", len(all))
	}
	m, err := Lookup(s2.Meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Workspace != d2 {
		t.Fatalf("workspace=%q want %q", m.Workspace, d2)
	}
	if s1.Meta.Workspace != d1 {
		t.Fatalf("workspace=%q", s1.Meta.Workspace)
	}
}
