package recapalgo

import (
	"cmp"
	"strings"
)

// RenderDayRecap renders recap.md: the recap with clock times, the meetings and
// what was said outside them apart, then the suggested to-dos; sections without
// anything are left out. Every heading and fixed word arrives through opts.Labels
// already translated. It is a verbatim move of writers.renderDayRecap.
func RenderDayRecap(rc *Recap, opts RenderOptions) string {
	lb := opts.Labels
	clock := opts.Clock
	aside := func(text string) string { return lb.Aside(text) }
	var b strings.Builder
	b.WriteString("# " + lb.Title(rc.Day) + "\n\n")
	if rc.Summary != "" {
		b.WriteString(rc.Summary + "\n\n")
	}
	b.WriteString("- " + lb.Covers(clock(rc.Covers.From), clock(rc.Covers.To)))
	if !rc.Final {
		b.WriteString(lb.SoFar)
	}
	b.WriteByte('\n')
	if len(rc.Gaps) > 0 {
		var gaps []string
		for _, g := range rc.Gaps {
			gaps = append(gaps, lb.Gap(clock(g.From), clock(g.To), lb.GapReason(g.Reason)))
		}
		b.WriteString("- " + lb.NotRecorded(strings.Join(gaps, lb.ListSep)) + "\n")
	}
	section := func(title string, kind EntryKind) {
		first := true
		for _, en := range rc.Timeline {
			if en.Kind != kind {
				continue
			}
			if first {
				b.WriteString("\n## " + title + "\n\n")
				first = false
			}
			b.WriteString("- " + clock(en.From) + "–" + clock(en.To) + " " + en.Title)
			if m := en.Meeting; m != nil && m.Name != "" && m.Name != en.Title {
				b.WriteString(aside(m.Name))
			}
			b.WriteByte('\n')
			for _, p := range en.Points {
				b.WriteString("  - [" + clock(p.At) + "] " + p.Text)
				if p.Who != "" {
					b.WriteString(aside(p.Who))
				}
				b.WriteByte('\n')
			}
		}
	}
	section(lb.Meetings, EntryMeeting)
	section(lb.Outside, EntryOutside)
	if len(rc.Actions) > 0 {
		b.WriteString("\n## " + lb.Actions + "\n\n")
		for _, a := range rc.Actions {
			b.WriteString("- [" + clock(a.At) + "] ")
			if a.Who != "" {
				b.WriteString(lb.Owner(a.Who))
			}
			b.WriteString(a.What)
			if by := cmp.Or(a.By, a.DueDate); by != "" {
				b.WriteString(aside(by))
			}
			b.WriteByte('\n')
		}
	}
	if rc.Partial {
		b.WriteString("\n> " + lb.Partial + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
