package ownerwait

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestGrantOptionExactLabelMatch(t *testing.T) {
	ix := proto.Interaction{Questions: []proto.Question{{Question: "Start?", Options: []proto.QuestionOption{
		{Label: "Read only"},
		{Label: "Start writable", GrantsExecute: true},
	}}}}
	if _, ok := GrantOption(ix, "Start?", "Start writable"); !ok {
		t.Fatal("the exact grant label must grant")
	}
	if _, ok := GrantOption(ix, "Start?", "start writable"); ok {
		t.Fatal("label match is exact after trim, not case-folded")
	}
	if _, ok := GrantOption(ix, "Start?", "I choose Start writable now"); ok {
		t.Fatal("free text containing the label must not grant")
	}
	if _, ok := GrantOption(ix, "Start?", "Read only"); ok {
		t.Fatal("a non-grant option must not grant")
	}
	if _, ok := GrantOption(ix, "Other?", "Start writable"); ok {
		t.Fatal("a grant option under another question must not match")
	}
}

func TestDecisionSourceMessageDeterministic(t *testing.T) {
	created := time.Date(2026, 12, 14, 3, 45, 0, 123456789, time.UTC)
	first := DecisionSourceMessage(created, time.Now())
	second := DecisionSourceMessage(created, time.Now())
	if first != second {
		t.Fatalf("stamp not deterministic: %q vs %q", first, second)
	}
	if !strings.HasPrefix(first, DecisionPrefix) {
		t.Fatalf("source %q lacks prefix %q", first, DecisionPrefix)
	}
	if got := DecisionSourceMessage(time.Time{}, created); !strings.HasPrefix(got, DecisionPrefix) {
		t.Fatalf("zero creation must fall back to the round time: %q", got)
	}
}

func TestGrantRejectionSafetyCombinations(t *testing.T) {
	cases := []struct {
		name        string
		ownerAction string
		whyOwner    string
		scope       string
		want        bool // true = rejected
	}{
		{"owner action spending", "spending", "", "owner", true},
		{"personal unlock", "personal_unlock", "", "owner", true},
		{"visible outward", "", WhyVisibleOthers, "owner", true},
		{"irreversible", "", WhyIrreversible, "owner", true},
		{"internal scope", "", "", ScopeInternal, true},
		{"plain owner acceptance", "", "acceptance", "owner", false},
		{"empty owner context defaults owner-facing", "", "", "owner", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason := GrantRejection(tc.ownerAction, tc.whyOwner, tc.scope)
			if tc.want && reason == "" {
				t.Fatal("unsafe combination was allowed")
			}
			if !tc.want && reason != "" {
				t.Fatalf("safe combination rejected: %s", reason)
			}
			if GrantAllowed(tc.ownerAction, tc.whyOwner, tc.scope) == tc.want {
				t.Fatal("GrantAllowed disagrees with GrantRejection")
			}
		})
	}
}
