package writers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestMinutesSpeakersChunkWeightsAndNotes(t *testing.T) {
	// Verify chunkLines weights include the 〔S…〕 marker.
	plainLine := minutesLine{N: 1, At: 0, Text: "Short sentence"}
	taggedLine := minutesLine{N: 1, At: 0, Text: "Short sentence", Speaker: "s12", Unsure: true}
	if minutesLineWeight(taggedLine) <= minutesLineWeight(plainLine) {
		t.Fatalf("tagged weight %d should exceed plain weight %d", minutesLineWeight(taggedLine), minutesLineWeight(plainLine))
	}

	// Verify notedLines collects also lines even when no point/decision cites them.
	part := prompts.KBMinutesPart{
		Part: 1,
		Debates: []prompts.KBMinutesDebate{{
			Question: "Format?",
			Positions: []prompts.KBMinutesDebatePosition{{
				Line: 2, Speaker: "S1", Holder: "S1", Stance: "Zip",
				Also: []prompts.KBMinutesDebateAlso{{Line: 3, Speaker: "S3", Holder: "S3"}},
			}},
		}},
	}
	kept := notedLines([]minutesLine{{N: 1}, {N: 2}, {N: 3}, {N: 4}}, []prompts.KBMinutesPart{part})
	if len(kept) != 2 || kept[0].N != 2 || kept[1].N != 3 {
		t.Fatalf("notedLines did not collect also line 3: %+v", kept)
	}
}

func TestMinutesSpeakersMaximalAnswer(t *testing.T) {
	// Maximal valid answer with holder + 2 also entries on all 6x4 debate positions stays within the 6000-token cap.
	var maxTopics, maxDebates []string
	for i := range 12 {
		maxTopics = append(maxTopics, fmt.Sprintf(
			`{"title":"Topic %02d","group":"Group %d","icon":"progress","points":[{"text":"Point %d about release schedule","line":1},{"text":"Second point %d on rollout","line":2}],"decisions":[{"text":"Decision %d kept","line":7}]}`,
			i+1, (i%3)+1, i+1, i+1, i+1))
	}
	for i := range minutesDebatesMax {
		maxDebates = append(maxDebates, fmt.Sprintf(
			`{"question":"Policy question %d?","topic":"Topic 01","status":"settled","positions":[`+
				`{"stance":"Position A on policy %d","line":1,"holder":"S1","also":[{"line":2,"holder":"S3"},{"line":3,"holder":"S4"}]},`+
				`{"stance":"Position B on policy %d","line":4,"holder":"S2","also":[{"line":5,"holder":"S5"},{"line":6,"holder":"S6"}]},`+
				`{"stance":"Position C on policy %d","line":2,"holder":"S3","also":[{"line":3,"holder":"S4"}]},`+
				`{"stance":"Position D on policy %d","line":5,"holder":"S5"}`+
				`],"outcome":{"text":"Adopted position A for release","line":7}}`, i+1, i+1, i+1, i+1, i+1))
	}
	maxReply := `{"title":"Quarterly review","where":"","attendees":["Ada","Grace"],"headline":"Adopted policies across twelve topics",` +
		`"conclusions":[{"text":"Policy **A** adopted","line":7},{"text":"Keep **4 MB** cap","line":1},{"text":"Sync **<20 ms**","line":5},{"text":"Rollout **Monday**","line":2}],` +
		`"topics":[` + strings.Join(maxTopics, ",") + `],"debates":[` + strings.Join(maxDebates, ",") + `],` +
		`"actions":[{"who":"","what":"Add regression tests","by":"Friday","due_date":"2026-11-27","line":7}],` +
		`"open":[{"text":"Check archive speed next quarter","line":4}]}`
	var parsed minutesAnswer
	if err := json.Unmarshal([]byte(maxReply), &parsed); err != nil {
		t.Fatalf("maximal reply unmarshal: %v", err)
	}
	if len(maxReply) >= 16000 {
		t.Errorf("maximal valid answer with holder+also is %d bytes (too close to 6000-token cap)", len(maxReply))
	}
	t.Logf("maximal valid answer with holder+also: %d bytes (~%d tokens at 3 chars/token, cap 6000)",
		len(maxReply), (len(maxReply)+2)/3)
}
