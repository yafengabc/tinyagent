package tkui

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	. "modernc.org/tk9.0"
)

var (
	mdLinkRe   = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	mdCodeRe   = regexp.MustCompile("`([^`]+)`")
	mdBoldRe   = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdItalicRe = regexp.MustCompile(`\*([^*]+)\*`)
	mdStrikeRe = regexp.MustCompile(`~~([^~]+)~~`)
	mdBulletRe = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	mdOrderRe  = regexp.MustCompile(`^(\s*)\d+[.)]\s+(.*)$`)
)

const (
	mdKindLink = iota + 1
	mdKindCode
	mdKindBold
	mdKindItalic
	mdKindStrike
)

type mdMatch struct {
	start int
	end   int
	kind  int
	m     []string
}

// renderMarkdown renders a subset of Markdown into the Tk Text widget using tags.
func (u *ui) renderMarkdown(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return
	}
	u.chat.Configure(State("normal"))
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	inCode := false
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			u.insert(line+"\n", "md_codeblock")
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "### "):
			u.insert(strings.TrimPrefix(line, "### ")+"\n", "md_h3")
		case strings.HasPrefix(line, "## "):
			u.insert(strings.TrimPrefix(line, "## ")+"\n", "md_h2")
		case strings.HasPrefix(line, "# "):
			u.insert(strings.TrimPrefix(line, "# ")+"\n", "md_h1")
		case strings.HasPrefix(line, "> "):
			u.insert("│ "+strings.TrimPrefix(line, "> ")+"\n", "md_quote")
		case mdBulletRe.MatchString(line):
			m := mdBulletRe.FindStringSubmatch(line)
			u.insert("• "+m[2]+"\n", "md_list")
		case mdOrderRe.MatchString(line):
			m := mdOrderRe.FindStringSubmatch(line)
			u.insert(m[1]+m[2]+"\n", "md_list")
		case strings.HasPrefix(trimmed, "|"):
			u.insert(line+"\n", "md_table")
		case isHR(trimmed):
			u.insert(strings.Repeat("─", 36)+"\n", "md_hr")
		case trimmed == "":
			u.insert("\n", "")
		default:
			u.renderInline(line)
			u.insert("\n", "")
		}
	}
	u.chat.Configure(State("disabled"))
	u.chat.See("end")
}

func isHR(s string) bool {
	if len(s) < 3 {
		return false
	}
	for _, c := range []byte{'-', '*', '_'} {
		ok := true
		for i := 0; i < len(s); i++ {
			if s[i] != c {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (u *ui) renderInline(s string) {
	pos := 0
	for pos < len(s) {
		best := u.nextInline(s[pos:])
		if best == nil {
			u.insert(s[pos:], "assistant")
			return
		}
		if best.start > 0 {
			u.insert(s[pos:pos+best.start], "assistant")
		}
		switch best.kind {
		case mdKindLink:
			u.insertLink(best.m[1], best.m[2])
		case mdKindCode:
			u.insert(best.m[1], "md_code")
		case mdKindBold:
			u.insert(best.m[1], "md_bold")
		case mdKindItalic:
			u.insert(best.m[1], "md_italic")
		case mdKindStrike:
			u.insert(best.m[1], "md_strike")
		}
		pos += best.end
	}
}

func (u *ui) nextInline(s string) *mdMatch {
	var best *mdMatch
	consider := func(re *regexp.Regexp, kind int) {
		loc := re.FindStringSubmatchIndex(s)
		if loc == nil || loc[0] < 0 {
			return
		}
		m := &mdMatch{start: loc[0], end: loc[1], kind: kind}
		for i := 0; i+1 < len(loc); i += 2 {
			if loc[i] < 0 {
				m.m = append(m.m, "")
			} else {
				m.m = append(m.m, s[loc[i]:loc[i+1]])
			}
		}
		if best == nil || m.start < best.start || (m.start == best.start && m.end > best.end) {
			best = m
		}
	}
	consider(mdLinkRe, mdKindLink)
	consider(mdCodeRe, mdKindCode)
	consider(mdBoldRe, mdKindBold)
	consider(mdItalicRe, mdKindItalic)
	consider(mdStrikeRe, mdKindStrike)
	return best
}

func (u *ui) insert(text, tag string) {
	if text == "" {
		return
	}
	if tag == "" {
		u.chat.Insert("end", text)
		return
	}
	u.chat.Insert("end", text, tag)
}

func (u *ui) insertLink(label, url string) {
	if !safeURL(url) {
		u.insert(label, "md_link")
		return
	}
	u.mdLinks++
	tag := fmt.Sprintf("md_link_%d", u.mdLinks)
	u.chat.TagConfigure(tag, Foreground("#0969da"), Underline(1))
	u.chat.TagBind(tag, "<Button-1>", Command(func(e *Event) {
		openURL(url)
	}))
	u.insert(label, tag)
}

func safeURL(url string) bool {
	url = strings.TrimSpace(url)
	return strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "mailto:")
}

func openURL(url string) {
	if !safeURL(url) {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
