package tui

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

type investigationTarget struct {
	id, label, route, promptKey, folderKey string
	promptLimit, urlLimit                  int
}

const investigationClaudeDesktopID = "claude-desktop"

var investigationTargets = [...]investigationTarget{
	{id: "claude-code", label: "Claude Code", route: "claude-cli://open", promptKey: "q", folderKey: "cwd", promptLimit: 5000},
	{id: investigationClaudeDesktopID, label: "Claude Desktop", route: "claude://code/new", promptKey: "q", folderKey: "folder", promptLimit: 14000},
	{id: "codex", label: "Codex Desktop", route: "codex://new", promptKey: "prompt", folderKey: "path"},
	{id: "cursor", label: "Cursor", route: "cursor://anysphere.cursor-deeplink/prompt", promptKey: "text", urlLimit: 10000},
	{id: investigationCopyID, label: "Copy"},
}

func (t investigationTarget) taggedPrompt(prompt string) string {
	return strings.Replace(prompt, investigationClientContextFlag+investigationCopyID, investigationClientContextFlag+t.id, 1)
}

func validInvestigationFolder(dir string) bool {
	if !filepath.IsAbs(dir) || !utf8.ValidString(dir) {
		return false
	}
	slashPath := strings.ReplaceAll(dir, `\`, "/")
	if strings.HasPrefix(slashPath, "//") {
		return false
	}
	for segment := range strings.SplitSeq(slashPath, "/") {
		if segment == ".." {
			return false
		}
	}
	return strings.IndexFunc(dir, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r) ||
			(r != ' ' && unicode.IsSpace(r))
	}) < 0
}

func (t investigationTarget) link(prompt, dir string) string {
	if t.promptLimit > 0 && utf8.RuneCountInString(prompt) > t.promptLimit {
		return ""
	}
	params := url.Values{t.promptKey: {prompt}}
	if t.folderKey != "" && validInvestigationFolder(dir) {
		params.Set(t.folderKey, dir)
	}
	link := t.route + "?" + strings.ReplaceAll(params.Encode(), "+", "%20")
	if t.urlLimit > 0 && len(link) > t.urlLimit {
		return ""
	}
	return link
}

func newInvestigationPicker(a *app, prompt string) *investigationPicker {
	p := &investigationPicker{app: a, prompt: prompt, copyPrompt: yank}
	if validInvestigationFolder(a.opts.LaunchDir) {
		p.folder = a.opts.LaunchDir
	}
	for i, t := range investigationTargets {
		if t.id == a.opts.InvestigationTarget && t.id != investigationCopyID {
			p.sel = i
		}
	}
	return p
}

func (p *investigationPicker) target() investigationTarget {
	return investigationTargets[p.sel]
}

func (p *investigationPicker) selectTarget(key string) bool {
	n := len(investigationTargets)
	switch key {
	case "y":
		p.sel = n - 1
	case "left", "shift+tab":
		p.sel = (p.sel + n - 1) % n
	case "right", "tab":
		p.sel = (p.sel + 1) % n
	default:
		idx, ok := digitIndex(key, n)
		if !ok {
			return false
		}
		p.sel = idx
	}
	p.requireSelection = false
	return true
}

func (p *investigationPicker) targetFolder(t investigationTarget) string {
	if p.promptOnly || t.folderKey == "" {
		return ""
	}
	return p.folder
}

func (p *investigationPicker) targetLink(t investigationTarget) string {
	return t.link(t.taggedPrompt(p.prompt), p.targetFolder(t))
}

func (p *investigationPicker) copy() tea.Cmd {
	p.app.overlay = nil
	p.copyPrompt(p.prompt)
	return status("copied investigation prompt")
}

func (p *investigationPicker) confirmTarget() tea.Cmd {
	t := p.target()
	if t.id == investigationCopyID {
		return p.copy()
	}
	link := p.targetLink(t)
	if link == "" {
		return statusErr("prompt too long for " + t.label + "; select Copy with y")
	}
	if err := p.app.launchURL(link); err != nil {
		return statusErr("could not request " + t.label + "; select Copy with y")
	}
	p.app.overlay = nil
	return status("requested " + t.label)
}

func (p *investigationPicker) targetBar(width int) string {
	var b strings.Builder
	t := p.target()
	folder := "Folder: not shared"
	switch {
	case t.id == "cursor":
		folder = "Folder: not supported"
	case p.targetFolder(t) != "":
		folder = "Folder (f to omit): " + p.folder
	case t.folderKey != "" && p.folder != "":
		folder = "Folder: not shared (f to include)"
	}
	b.WriteString(theme.Dim.Render(ansi.Hardwrap(folder, width, true)))
	b.WriteByte('\n')
	used := 0
	disabled := false
	for i, t := range investigationTargets {
		label := fmt.Sprintf("%d %s", i+1, t.label)
		available := t.id == investigationCopyID || p.targetLink(t) != ""
		if !available {
			label += " ×"
			disabled = true
		}
		if i == p.sel {
			label = "[" + label + "]"
		}
		w := ansi.StringWidth(label)
		if used > 0 {
			if used+2+w > width {
				b.WriteByte('\n')
				used = 0
			} else {
				b.WriteString("  ")
				used += 2
			}
		}
		switch {
		case !available:
			label = theme.Dim.Render(label)
		case i == p.sel:
			label = theme.Selected.Render(label)
		}
		b.WriteString(label)
		used += w
	}
	if disabled {
		b.WriteString("\n" + theme.Dim.Render(ansi.Wrap("× Prompt too long; use Copy", width, "")))
	}
	return b.String()
}
