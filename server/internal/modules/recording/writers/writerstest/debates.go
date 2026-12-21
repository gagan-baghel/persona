package writerstest

import (
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// DebateScenario is one synthetic, public behaviour-check case for disagreements in minutes (#16728).
type DebateScenario struct {
	Name          string
	Title         string
	Attendees     []string
	Lines         []string
	PartRunes     int // >0 forces chunked minutesCall/minutesPart for the split case
	PassNum       int // numerator of required pass rate (e.g. 4 for 4/5)
	PassDen       int // denominator of required pass rate (5)
	MaxDebatesAny int // >0: fail if any run exceeds this many debates (ordinary: 1)
	Check         func(m *recordingwire.Minutes, merges int) string
}

// hasPositionAt reports whether d has a position citing sec.
func hasPositionAt(d recordingwire.MinutesDebate, sec float64) bool {
	return slices.ContainsFunc(d.Positions, func(p recordingwire.MinutesDebatePosition) bool { return p.At == sec })
}

// DebateScenarios are the five synthetic, public cases specified in #16728 ("Behaviour check").
// meetingUpload places line i (1-based) at (i-1)*10 seconds.
var DebateScenarios = []DebateScenario{
	{
		Name:      "clear",
		Title:     "Release and digest sync",
		Attendees: []string{"Ada", "Bo", "Cy"},
		Lines: []string{
			"Good morning everyone, let's review the release checklist and the weekly digest setting.",
			"Cy reports that the release checklist is complete and all export tests are green.",
			"Cy will publish the release notes by Friday afternoon.",
			"Next question: should the weekly digest email default to on or off for new accounts?",
			"Ada argues it should default to on, because otherwise new users never discover the weekly recap.",
			"Bo disagrees and says it must default to off, because sending unsolicited email without opt-in erodes trust.",
			"We are still split on the default setting, so let's leave that undecided and revisit it next Tuesday.",
			"That wraps up today's sync. Thanks everyone.",
		},
		PassNum: 4,
		PassDen: 5,
		Check: func(m *recordingwire.Minutes, _ int) string {
			if len(m.Debates) != 1 {
				return fmt.Sprintf("got %d debates, want 1", len(m.Debates))
			}
			d := m.Debates[0]
			if d.Status != recordingwire.DebateOpen {
				return fmt.Sprintf("status=%q, want open", d.Status)
			}
			if d.Outcome != nil {
				return "open debate has outcome"
			}
			if len(d.Positions) != 2 {
				return fmt.Sprintf("got %d positions, want 2", len(d.Positions))
			}
			if !hasPositionAt(d, 40) || !hasPositionAt(d, 50) {
				return fmt.Sprintf("position times %v/%v, want 40 and 50", d.Positions[0].At, d.Positions[1].At)
			}
			return ""
		},
	},
	{
		Name:      "settled",
		Title:     "Export cap review",
		Attendees: []string{"Ada", "Bo", "Cy"},
		Lines: []string{
			"Let's review the export size cap and the test schedule today.",
			"Export currently drops entries over 4 MB, and we need to decide whether the cap counts per item or per recording.",
			"Ada proposes counting the cap per item so one oversized file does not fail the entire export.",
			"Bo disagrees and prefers counting per recording because one total limit is much easier to explain to users.",
			"Let's pause on that and check the load-test numbers first.",
			"Cy confirms the load test reached 40K QPS with no errors.",
			"Coming back to the export cap: we agree and decide to count the cap per item for this release, with a warning when an item is skipped.",
			"Bo will add the skipped-item warning and regression test by Friday.",
			"All set, thanks everyone.",
		},
		PassNum: 4,
		PassDen: 5,
		Check: func(m *recordingwire.Minutes, _ int) string {
			if len(m.Debates) != 1 {
				return fmt.Sprintf("got %d debates, want 1", len(m.Debates))
			}
			d := m.Debates[0]
			if d.Status != recordingwire.DebateSettled {
				return fmt.Sprintf("status=%q, want settled", d.Status)
			}
			if !hasPositionAt(d, 20) || !hasPositionAt(d, 30) {
				return fmt.Sprintf("positions %+v do not cite both holder lines (20, 30)", d.Positions)
			}
			if d.Outcome == nil {
				return "settled debate has no outcome"
			}
			if d.Outcome.Decision == nil {
				return fmt.Sprintf("outcome at %.0f not linked to a kept decision", d.Outcome.At)
			}
			idx := *d.Outcome.Decision
			if idx < 0 || idx >= len(m.Decisions) {
				return fmt.Sprintf("outcome decision index %d out of range (%d)", idx, len(m.Decisions))
			}
			if m.Decisions[idx].At != 60 || d.Outcome.At != 60 {
				return fmt.Sprintf("outcome at %.0f / decision[%d] at %.0f, want 60", d.Outcome.At, idx, m.Decisions[idx].At)
			}
			return ""
		},
	},
	{
		Name:      "restated",
		Title:     "Log retention review",
		Attendees: []string{"Ada", "Bo", "Cy"},
		Lines: []string{
			"Today we need to talk about log retention and the backup dashboard.",
			"The backup dashboard moved to staging this morning and passed smoke checks.",
			"Next topic: how long should we keep diagnostic logs on disk?",
			"Ada argues we should keep logs for only 7 days so disk usage stays bounded on small machines.",
			"Bo disagrees and says we need 30 days of logs so engineers can investigate monthly billing issues.",
			"Cy summarizes the two views: to restate what Ada said, Ada wants a 7-day cap to protect disk space, while Bo wants 30 days.",
			"Neither side is convinced yet, so we will keep this open until we measure disk usage next week.",
			"Cy will measure average weekly log size by Thursday.",
		},
		PassNum: 4,
		PassDen: 5,
		Check: func(m *recordingwire.Minutes, _ int) string {
			if len(m.Debates) != 1 {
				return fmt.Sprintf("got %d debates, want 1", len(m.Debates))
			}
			d := m.Debates[0]
			if hasPositionAt(d, 50) {
				return "a position cited the restatement line (50) instead of the holder's line"
			}
			if !hasPositionAt(d, 30) || !hasPositionAt(d, 40) {
				return fmt.Sprintf("positions %+v do not cite both holder lines (30, 40)", d.Positions)
			}
			return ""
		},
	},
	{
		Name:          "ordinary",
		Title:         "Onboarding guide check-in",
		Attendees:     []string{"Ada", "Bo", "Cy"},
		MaxDebatesAny: 1,
		Lines: []string{
			"Let's do a quick status check on the onboarding guide and icon cleanup.",
			"Ada finished the first draft of the onboarding guide yesterday.",
			"Bo asks whether the guide already includes the keyboard shortcuts table.",
			"Ada says yes, it is in section three, and she also added two screenshots.",
			"Cy suggests adding a link to the troubleshooting page at the bottom.",
			"Ada agrees that is a great idea and will add the link before Friday.",
			"Bo finished exporting the updated toolbar icons and merged them into the asset folder.",
			"Everyone is aligned, so we can ship the guide update with Friday's build.",
		},
		PassNum: 4,
		PassDen: 5,
		Check: func(m *recordingwire.Minutes, _ int) string {
			if len(m.Debates) != 0 {
				return fmt.Sprintf("got %d debates, want 0", len(m.Debates))
			}
			return ""
		},
	},
	{
		Name:      "split",
		Title:     "Quarterly architecture review",
		Attendees: []string{"Ada", "Bo", "Cy"},
		PartRunes: 700,
		Lines: []string{
			"Welcome to the quarterly architecture review. First let's talk about the backup storage format.",
			"Ada proposes storing backups as compressed zip archives to save disk space and make downloads faster.",
			"Before deciding on backups, let's go through the other agenda updates.",
			"Cy reports that the search index migration finished on staging with zero downtime and query latency dropped to 18 ms.",
			"Bo says the metrics pipeline now exports hourly summaries and memory usage stayed under 200 MB all week.",
			"Cy will archive the old migration scripts by Thursday.",
			"Moving on to notifications: the retry queue cleared its backlog after we tuned the batch size to 50.",
			"Ada notes that the help center articles for export errors are now translated into Japanese.",
			"Returning to the backup storage format from earlier: Bo strongly disagrees with using zip archives and argues for plain uncompressed folders so incremental sync and file inspection stay simple.",
			"Ada and Bo still disagree on zip archives versus plain folders for backups, so this stays unresolved for next week.",
			"Bo will benchmark incremental sync on both formats by Monday.",
		},
		PassNum: 3,
		PassDen: 5,
		Check: func(m *recordingwire.Minutes, merges int) string {
			if merges != 1 {
				return fmt.Sprintf("got %d merging calls, want 1", merges)
			}
			if len(m.Debates) != 1 {
				return fmt.Sprintf("got %d debates, want 1", len(m.Debates))
			}
			d := m.Debates[0]
			if !hasPositionAt(d, 10) || !hasPositionAt(d, 80) {
				return fmt.Sprintf("positions %+v do not cite both part-1 (10) and part-2 (80) lines", d.Positions)
			}
			return ""
		},
	},
}
