package store

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/yafengabc/tinyagent/internal/config"
)

type Memory struct {
	Workspace string
	Home      string
}

const projectTemplate = `# Project Context

## Goal

## State

## Decisions

## TODO

## Gotchas

## Session log
`

const globalTemplate = `# Memory

## Preferences

## Environment

## Learned
`

func NewMemory(workspace string) *Memory {
	return &Memory{Workspace: workspace, Home: config.Home()}
}

func (m *Memory) Ensure() error {
	if err := os.MkdirAll(m.Home, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(m.Workspace, ".agent"), 0o755); err != nil {
		return err
	}
	if err := ensureFile(filepath.Join(m.Workspace, ".agent", "context.md"), projectTemplate); err != nil {
		return err
	}
	return ensureFile(filepath.Join(m.Home, "memory.md"), globalTemplate)
}

func ensureFile(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func (m *Memory) ProjectPath() string {
	return filepath.Join(m.Workspace, ".agent", "context.md")
}

func (m *Memory) GlobalPath() string {
	return filepath.Join(m.Home, "memory.md")
}

func (m *Memory) AgentsPath() string {
	return filepath.Join(m.Workspace, "AGENTS.md")
}

func (m *Memory) Read(path string, limit int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s := string(data)
	if limit > 0 && len([]rune(s)) > limit {
		s = string([]rune(s)[:limit]) + "\n…"
	}
	return s
}

func (m *Memory) Load() (global, project, agents string) {
	global = m.Read(m.GlobalPath(), 2000)
	project = m.Read(m.ProjectPath(), 3000)
	agents = m.Read(m.AgentsPath(), 4000)
	return
}

func (m *Memory) Note(scope, section, content string, replace bool) (string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	section = strings.TrimSpace(section)
	if section == "" {
		section = "State"
	}
	var path, template string
	switch scope {
	case "global":
		path, template = m.GlobalPath(), globalTemplate
	case "project", "":
		scope = "project"
		path, template = m.ProjectPath(), projectTemplate
	default:
		scope = "project"
		path, template = m.ProjectPath(), projectTemplate
	}
	if err := ensureFile(path, template); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	updated := updateSection(string(data), section, content, replace)
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func updateSection(doc, section, content string, replace bool) string {
	heading := "## " + section
	lines := strings.Split(strings.ReplaceAll(doc, "\r\n", "\n"), "\n")
	start := -1
	for i, ln := range lines {
		if strings.TrimSpace(ln) == heading {
			start = i
			break
		}
	}
	content = strings.TrimSpace(content)
	if start < 0 {
		out := strings.TrimRight(doc, "\n")
		if out != "" {
			out += "\n\n"
		}
		return out + heading + "\n\n" + content + "\n"
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
			end = i
			break
		}
	}
	body := strings.TrimSpace(strings.Join(lines[start+1:end], "\n"))
	if replace {
		body = content
	} else {
		if body != "" {
			if !strings.HasSuffix(body, "\n") {
				body += "\n"
			}
			body += "- " + content
		} else {
			body = "- " + content
		}
	}
	var out []string
	out = append(out, lines[:start+1]...)
	out = append(out, "")
	out = append(out, strings.Split(body, "\n")...)
	out = append(out, "")
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n")
}
