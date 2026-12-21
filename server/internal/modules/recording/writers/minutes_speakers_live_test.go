package writers

import (
	"testing"

	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
)

// TestMinutesSpeakersLiveScenariosAreWellFormed runs offline without a model to verify every live scenario's structure
// and that each checker accepts valid output and rejects leaked speaker numbers or wrong holders.
func TestMinutesSpeakersLiveScenariosAreWellFormed(t *testing.T) {
	if len(writerstest.SpeakerLiveScenarios) != 2 {
		t.Fatalf("got %d scenarios, want 2", len(writerstest.SpeakerLiveScenarios))
	}
	goodRestated := &Minutes{
		Title: "Log retention review",
		Debates: []MinutesDebate{{
			Question: "Keep logs 7 or 30 days?", Status: DebateOpen, At: 26,
			Positions: []MinutesDebatePosition{
				{Stance: "Keep logs for 7 days", At: 26, SaidBy: "s1", Speaker: "s1"},
				{Stance: "Keep logs for 30 days", At: 56, SaidBy: "s2", Speaker: "s2"},
			},
		}},
	}
	badRestated := &Minutes{
		Title: "Log retention review",
		Debates: []MinutesDebate{{
			Question: "Keep logs 7 or 30 days?", Status: DebateOpen, At: 56,
			Positions: []MinutesDebatePosition{
				{Stance: "Keep logs for 7 days", At: 86, SaidBy: "s3", Speaker: "s3"},
				{Stance: "Keep logs for 30 days", At: 56, SaidBy: "s2", Speaker: "s2"},
			},
		}},
	}
	if miss := writerstest.SpeakerLiveScenarios[0].Check(goodRestated); miss != "" {
		t.Errorf("restated valid rejected: %s", miss)
	}
	if miss := writerstest.SpeakerLiveScenarios[0].Check(badRestated); miss == "" {
		t.Errorf("restated invalid accepted")
	}

	goodOrdinary := &Minutes{Title: "Onboarding guide check-in", Points: []MinutesPoint{{Text: "Draft finished", At: 26}}}
	badOrdinary := &Minutes{Title: "Onboarding guide check-in", Points: []MinutesPoint{{Text: "S1 finished the draft", At: 26}}}
	if miss := writerstest.SpeakerLiveScenarios[1].Check(goodOrdinary); miss != "" {
		t.Errorf("ordinary valid rejected: %s", miss)
	}
	if miss := writerstest.SpeakerLiveScenarios[1].Check(badOrdinary); miss == "" {
		t.Errorf("ordinary leaked number accepted")
	}
}
