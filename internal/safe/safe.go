package safe

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Workspace struct {
	Root      string
	AgentDir  string
	BackupDir string
	TmpDir    string
}

func New(root string) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err == nil {
		abs = real
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("workspace is not a directory: %s", abs)
	}
	w := &Workspace{
		Root:      filepath.Clean(abs),
		AgentDir:  filepath.Join(abs, ".agent"),
		BackupDir: filepath.Join(abs, ".agent", "backups"),
		TmpDir:    filepath.Join(abs, ".agent", "tmp"),
	}
	for _, d := range []string{w.AgentDir, w.BackupDir, w.TmpDir, filepath.Join(w.AgentDir, "sessions"), filepath.Join(w.AgentDir, "cache")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	return w, nil
}

// Resolve returns the cleaned absolute path and rejects anything outside the workspace.
func (w *Workspace) Resolve(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"'`)
	p = strings.ReplaceAll(p, "\\", "/")
	if p == "" {
		p = "."
	}
	var full string
	if filepath.IsAbs(p) || (len(p) >= 2 && p[1] == ':') {
		full = filepath.Clean(filepath.FromSlash(p))
	} else {
		full = filepath.Clean(filepath.Join(w.Root, filepath.FromSlash(p)))
	}
	real := full
	if fi, err := os.Lstat(full); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			if r, err := filepath.EvalSymlinks(full); err == nil {
				real = r
			}
		} else if r, err := filepath.EvalSymlinks(full); err == nil {
			real = r
		}
	} else {
		parent := filepath.Dir(full)
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			real = filepath.Join(r, filepath.Base(full))
		}
	}
	rel, err := filepath.Rel(w.Root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("ERR: path outside workspace: %s", p)
	}
	return full, nil
}

func (w *Workspace) Rel(abs string) string {
	rel, err := filepath.Rel(w.Root, abs)
	if err != nil {
		return abs
	}
	return filepath.ToSlash(rel)
}

// Backup copies an existing file. For a new file it records a deletion marker.
func (w *Workspace) Backup(path string) (string, error) {
	rel := w.Rel(path)
	stamp := time.Now().Format("20060102-150405.000000000")
	name := stamp + "-" + strings.ReplaceAll(rel, "/", "_")
	dst := filepath.Join(w.BackupDir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return w.writeLast("NEW:" + path)
		}
		return "", err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(dst+".path", []byte(path), 0o644); err != nil {
		return "", err
	}
	return w.writeLast(dst)
}

func (w *Workspace) writeLast(s string) (string, error) {
	last := filepath.Join(w.BackupDir, "last")
	if err := os.WriteFile(last, []byte(s), 0o644); err != nil {
		return "", err
	}
	return s, nil
}

func (w *Workspace) UndoLast() (string, error) {
	last := filepath.Join(w.BackupDir, "last")
	data, err := os.ReadFile(last)
	if err != nil {
		return "", fmt.Errorf("没有可撤销的操作")
	}
	s := strings.TrimSpace(string(data))
	if strings.HasPrefix(s, "NEW:") {
		p := strings.TrimPrefix(s, "NEW:")
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		_ = os.Remove(last)
		return "已删除新建文件: " + w.Rel(p), nil
	}
	dst := s
	if !filepath.IsAbs(dst) {
		dst = filepath.Join(w.Root, filepath.FromSlash(dst))
	}
	data, err = os.ReadFile(dst)
	if err != nil {
		return "", err
	}
	// The original path is encoded in the backup name only by prefix; store it
	// alongside the backup for reliable undo.
	meta := dst + ".path"
	orig, mErr := os.ReadFile(meta)
	if mErr != nil {
		return "", fmt.Errorf("备份缺少原路径信息: %s", dst)
	}
	p := strings.TrimSpace(string(orig))
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return "", err
	}
	_ = os.Remove(last)
	return "已恢复: " + w.Rel(p), nil
}
