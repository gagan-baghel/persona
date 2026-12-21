package spaceanchor

import (
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Render turns a valid card into the independently bounded discussion-anchor block. It returns ok=false when even
// the non-negotiable fields and boundaries do not fit; the caller then emits the dirty/oversized diagnostic instead
// of cutting a boundary. All untrusted text is escaped before it reaches the prompt template and every body line is
// indented by the template.
func Render(c Card, otherTitles []string) (string, bool) {
	titles := make([]string, 0, MaxOtherTitles)
	for _, title := range otherTitles {
		if len(titles) == MaxOtherTitles {
			break
		}
		if strings.TrimSpace(title) != "" {
			titles = append(titles, title)
		}
	}
	relationCount := len(c.Relations)
	openCount := len(c.Open)
	try := func(relationMode, openSkip int, showOthers bool) (string, bool) {
		out := prompts.RenderDiscussionAnchor(renderBody(c, titles, relationMode, openSkip, showOthers))
		return out, len(out) <= prompts.DiscussionAnchorBlockMaxBytes
	}
	// The order is part of the contract: drop display names, then relations, then oldest open questions one by
	// one. Other-card titles are optional and go only after those steps; boundaries are never shortened or dropped.
	for _, mode := range []int{2, 1, 0} {
		if relationCount == 0 && mode != 0 {
			continue
		}
		if out, ok := try(mode, 0, true); ok {
			return out, true
		}
	}
	for skip := 1; skip <= openCount; skip++ {
		if out, ok := try(0, skip, true); ok {
			return out, true
		}
	}
	if len(titles) > 0 {
		if out, ok := try(0, openCount, false); ok {
			return out, true
		}
	}
	return "", false
}

// RenderCard is an explicit alias for callers that prefer the noun.
func RenderCard(c Card, otherTitles []string) (string, bool) { return Render(c, otherTitles) }

// RenderNotice is the single actionable line shown instead of an unreadable or unrenderable stored card.
func RenderNotice() string {
	return prompts.RenderDiscussionAnchorNotice("The stored discussion anchor cannot be injected because it is invalid or larger than the read budget. Repair or remove it in this space's anchor settings; none of its text was copied into context.")
}

func renderBody(c Card, otherTitles []string, relationMode, openSkip int, showOthers bool) string {
	var b strings.Builder
	line := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		b.WriteString(label)
		b.WriteString(safeText(value))
		b.WriteByte('\n')
	}
	line("# ", c.Title)
	line("Goal: ", c.Goal)
	if len(c.Projects) > 0 {
		projects := make([]string, 0, len(c.Projects))
		for _, p := range c.Projects {
			projects = append(projects, safeText(p))
		}
		b.WriteString("Projects: ")
		b.WriteString(strings.Join(projects, ", "))
		b.WriteByte('\n')
	}
	if relationMode > 0 {
		for _, r := range c.Relations {
			switch relationMode {
			case 2:
				from, to := r.FromName, r.ToName
				if strings.TrimSpace(from) == "" {
					from = r.From
				}
				if strings.TrimSpace(to) == "" {
					to = r.To
				}
				b.WriteString("Relation: ")
				b.WriteString(safeText(from))
				b.WriteString(" -")
				b.WriteString(safeText(r.Kind))
				b.WriteString("-> ")
				b.WriteString(safeText(to))
				b.WriteString(" [")
				b.WriteString(safeText(r.From))
				b.WriteString(" -> ")
				b.WriteString(safeText(r.To))
				if strings.TrimSpace(r.Basis) != "" {
					b.WriteString("; basis: ")
					b.WriteString(safeText(r.Basis))
				}
				b.WriteString("]\n")
			case 1:
				b.WriteString("Relation: ")
				b.WriteString(safeText(r.From))
				b.WriteString(" -")
				b.WriteString(safeText(r.Kind))
				b.WriteString("-> ")
				b.WriteString(safeText(r.To))
				b.WriteByte('\n')
			}
		}
	}
	for _, boundary := range c.Boundaries {
		b.WriteString("Boundary: ")
		b.WriteString(safeText(boundary.Text))
		b.WriteString(" [source: ")
		b.WriteString(safeText(boundary.Source))
		b.WriteString("]\n")
	}
	if openSkip < len(c.Open) {
		for _, q := range c.Open[openSkip:] {
			b.WriteString("Open: ")
			b.WriteString(safeText(q.Text))
			b.WriteByte('\n')
		}
	}
	if showOthers && len(otherTitles) > 0 {
		titles := make([]string, 0, len(otherTitles))
		for _, title := range otherTitles {
			titles = append(titles, safeText(title))
		}
		b.WriteString("Other anchors: ")
		b.WriteString(strings.Join(titles, "; "))
		b.WriteByte('\n')
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// safeText applies ContextBody first (the shared context-tag guard), then neutralizes every remaining '<' so a
// discussion-anchor closing tag or a forged session-evidence opening tag cannot survive in any field. Newlines are
// kept: the prompt template indents every body line.
func safeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	s = prompts.ContextBody(s)
	return strings.ReplaceAll(s, "<", "&lt;")
}
