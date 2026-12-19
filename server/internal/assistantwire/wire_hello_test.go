package assistantwire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestHelloPushGradingCardsJSON(t *testing.T) {
	rawOff, err := json.Marshal(Hello{Locale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawOff), "push_grading_cards") || strings.Contains(string(rawOff), "push_grading\"") {
		t.Fatalf("expected push grading fields omitted when nil, got %s", rawOff)
	}

	want := &PushGradingCards{
		SupervisorHold:  false,
		EscalateReasons: []string{"irreversible"},
		HoldConclusions: false,
		HoldAcceptance:  true,
		DecisionLevel:   LevelP1,
		ReportLevel:     LevelP2,
	}
	grading := &PushGradingSnapshot{Effective: DefaultPushGradingEffective(), Base: DefaultPushGradingEffective()}
	grading.Effective.Actions.P0 = PushGradingActionHold
	grading.Effective.NotifyUser.Main = LevelP0
	grading.Effective.By["notify_user.main"] = "base"
	rawOn, err := json.Marshal(Hello{Locale: "en", QuietPush: true, PushGradingCards: want, PushGrading: grading})
	if err != nil {
		t.Fatal(err)
	}
	var decoded Hello
	if err := json.Unmarshal(rawOn, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.QuietPush || !reflect.DeepEqual(decoded.PushGradingCards, want) || !reflect.DeepEqual(decoded.PushGrading, grading) {
		t.Fatalf("decoded = %+v, want QuietPush=true cards=%+v grading=%+v", decoded, want, grading)
	}
}
