package source

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/transcript"
)

// What the manager types into an Agent's terminal itself reaches the transcript as a typed line with no id and no
// mark, a long one as a paste: its card answers for a task's Agent are relays and a task leader's supervision message
// is the system's, in every language, never the owner's typing (#24235).
func TestPersonaTypedLinesAreNotTheOwners(t *testing.T) {
	args := i18n.Args{"option": "Ship it behind a flag first\nthen widen it", "decision": "Go ahead", "feedback": "The header is cut off", "leads_to": "a smaller first release"}
	keys := []string{"accept_to_agent", "verdict_to_agent", "verdict_decided_to_agent", "verdict_take_to_agent", "verdict_default_to_agent", "decision_chosen_to_agent"}
	for _, l := range i18n.Langs {
		for _, key := range keys {
			text := i18n.T(l, "assistant-reports."+key, args)
			v := judgeOwnerLine(ownerLine{item: ownerText(1, ownerT0, text), typedTurn: true})
			if v.source != ownerSourceRelay || !strings.Contains(v.why, key) {
				t.Errorf("%s %s: %s (%s)", l, key, v.source, v.why)
			}
		}
	}
	supervise := prompts.RenderWorkerSupervise([]prompts.SuperviseEntry{{Kind: "review", Title: "Fix the login copy", ID: "td_1"}})
	if v := judgeOwnerLine(ownerLine{item: ownerText(1, ownerT0, supervise), typedTurn: true}); v.source != ownerSourceSystem || !strings.Contains(v.why, "worker_supervise") {
		t.Errorf("leader supervision: %s (%s)", v.source, v.why)
	}

	// As Claude Code keeps a long message typed into its terminal.
	take := i18n.T(i18n.Langs[0], "assistant-reports.verdict_take_to_agent", args)
	var m transcript.Meta
	content, _ := json.Marshal("\n\n<pasted_content id=\"ab12\">\n" + take + "\n</pasted_content id=\"ab12\">\n")
	raw := `{"type":"user","uuid":"u1","timestamp":"2026-11-25T09:00:00Z","message":{"role":"user","content":` + string(content) + `}}`
	items := transcript.ParseLine(1, []byte(raw), &m)
	if len(items) != 1 {
		t.Fatalf("parsed %d items", len(items))
	}
	if v := judgeOwnerLine(ownerLine{item: items[0], typedTurn: true}); v.source != ownerSourceRelay {
		t.Errorf("pasted card answer: %s (%s); text %q", v.source, v.why, items[0].Text)
	}

	// The owner's own words that quote one, or a template in a Persona conversation, stay the owner's.
	for _, c := range []struct {
		name string
		line ownerLine
		want string
	}{
		{"quoting a card answer", ownerLine{item: ownerText(1, ownerT0, "Why did it say: "+take), typedTurn: true}, ownerSourceTyped},
		{"in a Persona conversation", ownerLine{item: ownerText(1, ownerT0, take), persona: true, typedTurn: true}, ownerSourceApp},
		{"about supervision", ownerLine{item: ownerText(1, ownerT0, "Persona · supervision: why so many?"), typedTurn: true}, ownerSourceTyped},
	} {
		if v := judgeOwnerLine(c.line); v.source != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, v.source, v.why, c.want)
		}
	}
}
