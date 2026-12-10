package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yafengabc/tinyagent/internal/safe"
)

// spillOutput keeps the model-facing result small and stores the full text in
// .agent/tmp so it can be read back on demand.
func spillOutput(ws *safe.Workspace, toolName, out string, max int) string {
	if max <= 0 || len([]rune(out)) <= max {
		return out
	}
	r := []rune(out)
	headN := max / 2
	tailN := max - headN
	head := string(r[:headN])
	tail := string(r[len(r)-tailN:])
	name := fmt.Sprintf("%d-%s.txt", time.Now().UnixNano(), safeName(toolName))
	full := filepath.Join(ws.TmpDir, name)
	if err := os.WriteFile(full, []byte(out), 0o644); err != nil {
		return string(r[:max]) + fmt.Sprintf("\n…[truncated, original %d chars]", len(r))
	}
	rel := ws.Rel(full)
	return fmt.Sprintf("%s\n…[truncated, original %d chars; full: %s]\n%s", head, len(r), rel, tail)
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "tool"
	}
	return b.String()
}
