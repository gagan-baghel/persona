package availability

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The weekly block's line for a lower tier of the background supervisor's model (setup_suggest_tier.go): the tier
// ladder, the provider's names and the count. The root's setup_suggest_tier_test.go runs the line through the whole
// Service. All models, launchers and ids are placeholders.

// tierNow is a Monday, as the root's setup tests run the block at (their setupNow), and tierLookback the block's
// lookback (the root's setupLookback).
var tierNow = time.Date(2026, 11, 9, 9, 0, 0, 0, time.UTC)

const tierLookback = 30 * 24 * time.Hour

// tierLadder is a provider with three tier models; its own default is the largest of them. The root's tests have
// their own.
func tierLadder() proto.ManagedLauncher {
	return proto.ManagedLauncher{Name: "gw", BaseURL: "https://models.example", Model: "big-model",
		HaikuModel: "small-model", SonnetModel: "mid-model", OpusModel: "big-model"}
}

func TestTierBelowNeedsATierThatIsNotTheSmallest(t *testing.T) {
	for name, c := range map[string]struct {
		l       proto.ManagedLauncher
		current string
		want    string
	}{
		"three tiers, on the largest":               {tierLadder(), "big-model", "mid-model"},
		"the 1M marker aside":                       {proto.ManagedLauncher{HaikuModel: "small-model", SonnetModel: "mid-model[1m]", OpusModel: "big-model"}, "big-model", "mid-model"},
		"four tiers, on the top":                    {proto.ManagedLauncher{HaikuModel: "small-model", SonnetModel: "mid-model", OpusModel: "big-model", FableModel: "top-model"}, "top-model", "big-model"},
		"a tier the launcher does not name":         {proto.ManagedLauncher{HaikuModel: "small-model", SonnetModel: "mid-model", FableModel: "top-model"}, "top-model", "mid-model"},
		"the light tier as the web's form keeps it": {proto.ManagedLauncher{SmallModel: "small-model", SonnetModel: "mid-model", OpusModel: "big-model"}, "big-model", "mid-model"},
		"the Haiku tier over the small model":       {proto.ManagedLauncher{HaikuModel: "mid-model", SmallModel: "small-model", SonnetModel: "mid-model", OpusModel: "big-model"}, "big-model", ""},
		"on the light tier the form keeps":          {proto.ManagedLauncher{SmallModel: "small-model", SonnetModel: "mid-model", OpusModel: "big-model"}, "small-model", ""},
		"on the middle: below is the smallest":      {tierLadder(), "mid-model", ""},
		"on the smallest":                           {tierLadder(), "small-model", ""},
		"two tiers only":                            {proto.ManagedLauncher{SonnetModel: "mid-model", OpusModel: "big-model"}, "big-model", ""},
		"two tiers under one model":                 {proto.ManagedLauncher{HaikuModel: "mid-model", SonnetModel: "mid-model", OpusModel: "big-model"}, "big-model", ""},
		"the model fills two slots":                 {proto.ManagedLauncher{HaikuModel: "small-model", SonnetModel: "big-model", OpusModel: "big-model"}, "big-model", ""},
		"the model fills the slots over a third":    {proto.ManagedLauncher{HaikuModel: "small-model", SonnetModel: "mid-model", OpusModel: "big-model", FableModel: "big-model"}, "big-model", "mid-model"},
		"a model that is no tier model":             {tierLadder(), "other-model", ""},
		"no tier models":                            {proto.ManagedLauncher{Model: "big-model"}, "big-model", ""},
		"no model known":                            {tierLadder(), "", ""},
	} {
		got, ok := tierBelow(c.l, c.current)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: %q %v, want %q", name, got, ok, c.want)
		}
	}
}

// The line names a model as the provider's record does (the root's tests read that in the line), and a model the
// record gives no name by its id.
func TestTierModelNameIsTheProvidersElseTheID(t *testing.T) {
	l := proto.ManagedLauncher{Models: []proto.ProviderModel{{ID: "big-model", Name: "Big"}, {ID: "mid-model[1m]", Name: "Mid"},
		{ID: "small-model"}}}
	for id, want := range map[string]string{"big-model": "Big", "mid-model": "Mid", "small-model": "small-model",
		"other-model": "other-model"} {
		if got := tierModelName(l, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// tierReviews are n acceptances of the background supervisor's on model, one every hour up to firstAgo before now, the
// first reopened of them reopened an hour after they were accepted. Oldest first, as the store returns them. The
// root's tests have their own.
func tierReviews(now time.Time, prefix, role, model string, n, reopened int, firstAgo time.Duration) []db.WorkEvent {
	var out []db.WorkEvent
	for i := n - 1; i >= 0; i-- {
		at := now.Add(-firstAgo - time.Duration(i)*time.Hour)
		todo := fmt.Sprintf("%s%d", prefix, i)
		out = append(out, db.WorkEvent{At: at, Kind: TaskReviewedEvent, Detail: map[string]any{"todo": todo, "verdict": reviewAccepted,
			"conversation": "bg", "role": role, "model": model, "effort": "medium"}})
		if i < reopened {
			out = append(out, db.WorkEvent{At: at.Add(30 * time.Minute), Kind: todoReopenedEvent, Detail: map[string]any{"todo": todo}})
		}
	}
	slices.SortStableFunc(out, func(a, b db.WorkEvent) int { return a.At.Compare(b.At) })
	return out
}

func tierEvents(lists ...[]db.WorkEvent) []db.WorkEvent {
	out := slices.Concat(lists...)
	slices.SortStableFunc(out, func(a, b db.WorkEvent) int { return a.At.Compare(b.At) })
	return out
}

// The share is reopened over the settled acceptances, never over all that were accepted, and only the background
// supervisor's own reviews on the model in question are read.
func TestSetupTierCountIsReopenedOverSettled(t *testing.T) {
	since := tierNow.Add(-tierLookback)
	settled := 2 * SupervisionReopenWithin
	events := tierEvents(
		tierReviews(tierNow, "s", SupervisorBackground, "big-model", 20, 2, settled),
		tierReviews(tierNow, "f", SupervisorBackground, "big-model", 23, 0, time.Hour), // accepted within the last day: not settled
		tierReviews(tierNow, "m", SupervisorMain, "big-model", 40, 0, settled),         // the main conversation's own reviews
		tierReviews(tierNow, "l", SupervisorLeader, "big-model", 40, 0, settled),
		tierReviews(tierNow, "o", SupervisorBackground, "mid-model", 40, 0, settled), // on another model
		tierReviews(tierNow, "x", SupervisorBackground, "big-model", 5, 0, 40*24*time.Hour),
		[]db.WorkEvent{{At: tierNow.Add(-settled), Kind: TaskReviewedEvent, Detail: map[string]any{"todo": "r", "verdict": reviewRework,
			"role": SupervisorBackground, "model": "big-model"}}},
	)
	// 2 of 20 settled is 10 percent; over the 43 accepted it would be under 5 and pass. The root's
	// TestSetupTierThresholds judges these two numbers ("enough, two in twenty").
	if n, reopened := SetupTierCount(events, "big-model", since, tierNow); n != 20 || reopened != 2 {
		t.Fatalf("count: %d settled, %d reopened", n, reopened)
	}
	// A model written with its 1M marker is the same model.
	marked := tierReviews(tierNow, "s", SupervisorBackground, "big-model[1m]", 3, 1, settled)
	if n, reopened := SetupTierCount(marked, "big-model", since, tierNow); n != 3 || reopened != 1 {
		t.Fatalf("1M marker: %d settled, %d reopened", n, reopened)
	}
}
