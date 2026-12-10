package diff

import (
	"strings"
	"testing"
)

func TestUnified(t *testing.T) {
	d := Unified("a\nb\nc\n", "a\nB\nc\n", 1)
	if !strings.Contains(d, "-b") || !strings.Contains(d, "+B") {
		t.Fatalf("unexpected diff:\n%s", d)
	}
	if d := Unified("same\n", "same\n", 1); d != "" {
		t.Fatalf("expected empty diff, got %q", d)
	}
}
