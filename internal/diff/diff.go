package diff

import (
	"fmt"
	"strings"
)

// Unified returns a compact, line-based diff. It is intentionally simple:
// common prefix/suffix are kept, the changed middle is shown as -/+ lines.
func Unified(oldText, newText string, context int) string {
	if oldText == newText {
		return ""
	}
	if context < 0 {
		context = 3
	}
	oldLines := split(oldText)
	newLines := split(newText)
	if len(oldLines) > 4000 || len(newLines) > 4000 {
		return fmt.Sprintf("... diff omitted (old %d lines, new %d lines)\n", len(oldLines), len(newLines))
	}
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	start := prefix - context
	if start < 0 {
		start = 0
	}
	oldEnd := len(oldLines) - suffix + context
	if oldEnd > len(oldLines) {
		oldEnd = len(oldLines)
	}
	newEnd := len(newLines) - suffix + context
	if newEnd > len(newLines) {
		newEnd = len(newLines)
	}
	oldCount := oldEnd - start
	newCount := newEnd - start
	if oldCount < 0 {
		oldCount = 0
	}
	if newCount < 0 {
		newCount = 0
	}
	var b strings.Builder
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", start+1, oldCount, start+1, newCount)
	for i := start; i < prefix; i++ {
		fmt.Fprintf(&b, " %s\n", oldLines[i])
	}
	oldMid := len(oldLines) - suffix
	newMid := len(newLines) - suffix
	for i := prefix; i < oldMid; i++ {
		fmt.Fprintf(&b, "-%s\n", oldLines[i])
	}
	for i := prefix; i < newMid; i++ {
		fmt.Fprintf(&b, "+%s\n", newLines[i])
	}
	for i := oldMid; i < oldEnd; i++ {
		fmt.Fprintf(&b, " %s\n", oldLines[i])
	}
	return b.String()
}

func SplitLines(s string) []string {
	return split(s)
}

func split(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
