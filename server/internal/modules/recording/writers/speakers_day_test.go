package writers

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

// The day recap sees labels only when a chunk has them; the plain line format stays byte for byte unchanged.
func TestRenderDayLinesWithAndWithoutSpeakers(t *testing.T) {
	start := dayClock
	lines := []minutesLine{{N: 7, At: 60, Text: "keep the original text"}}
	if got, want := renderDayLines(lines, start, goldenZone), "[7] 08:01 keep the original text"; got != want {
		t.Fatalf("plain day line = %q, want %q", got, want)
	}
	lines[0].Speaker, lines[0].Unsure = "s2", true
	if got, want := renderDayLines(lines, start, goldenZone), "[7] 08:01 〔S2?〕 keep the original text"; got != want {
		t.Fatalf("labelled day line = %q, want %q", got, want)
	}
}

// The speaker-aware variants keep the existing output-language directive and render for every supported language.
func TestDayRecapSpeakerPromptLanguages(t *testing.T) {
	for _, tc := range []struct{ language, want string }{
		{"English", "都用English写"},
		{"日本語", "都用日本語写"},
		{"", "都用中文写"},
	} {
		owner := prompts.KBOwner{Owner: "Owner", Language: tc.language, Speakers: true, MeSpeaker: "S2"}
		for name, got := range map[string]string{
			"chunk": prompts.RenderKBDayRecap(owner),
			"merge": prompts.RenderKBDayRecapMerge(owner),
		} {
			if !strings.Contains(got, tc.want) || !strings.Contains(got, "〔S2〕是 Owner") {
				t.Errorf("%s/%s: language or owner mapping missing:\n%s", name, tc.language, got)
			}
		}
	}
}

// Stats and names do not change what the recap prompt sees, so they must not invalidate its notes; the me mapping,
// merges, quality and timeline do.
func TestSpeakerContextHashIgnoresStatsAndNames(t *testing.T) {
	m := &Meeting{Speakers: &MeetingSpeakers{
		State: SpeakerStateReady, Quality: SpeakerQualityOk,
		People: []SpeakerPerson{{ID: "s1"}}, Stats: map[SpeakerID]SpeakerStat{},
	}}
	turns := &SpeakerTurnsFile{Turns: []SpeakerTurn{{Start: 0, End: 10, Speaker: "s1"}}, Covered: []SpeakerSpan{{0, 10}}}
	before := speakerContextHash(m, turns)
	if before == "" {
		t.Fatal("a roster without a block must be the only empty hash")
	}
	m.Speakers.Stats["s1"] = SpeakerStat{Seconds: 10, Lines: 1}
	m.Speakers.People[0].Name = "Ada"
	if got := speakerContextHash(m, turns); got != before {
		t.Fatalf("stats or a plain name changed the speaker hash: %s -> %s", before, got)
	}
	m.Speakers.People[0].Me = true
	if got := speakerContextHash(m, turns); got == before {
		t.Fatal("the owner mapping did not change the speaker hash")
	}
}
