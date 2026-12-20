package supervisequeue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestUSM04LogicalInventory(t *testing.T) {
	for _, tc := range []struct {
		name             string
		err              error
		present, missing bool
	}{
		{"switched", nil, true, false}, {"absent", nil, false, true}, {"offline", apierr.ErrOffline, false, true}, {"unknown", errors.New("temporary"), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := map[string]int{}
			read := func(_ context.Context, node string) ([]proto.Session, error) {
				calls[node]++
				if node != "node-c" {
					return nil, nil
				}
				if tc.present {
					return []proto.Session{{SessionID: "lead-space"}}, nil
				}
				return nil, tc.err
			}
			_, missing := MissingSupervisors(t.Context(), "node-a", []string{"node-a", "node-b"}, []string{"lead-space", "lead-space"}, read, func(s string) string { return s }, func(string) (string, string) { return "node-b", "node-c" })
			if missing["lead-space"] != tc.missing || calls["node-c"] != 1 {
				t.Fatalf("missing=%v calls=%v", missing, calls)
			}
		})
	}
}

func TestUSM07PrivateProgress(t *testing.T) {
	now := time.Now()
	p := assistantwire.LeaderProgressSnapshot{At: now, Doing: "sample work", Reached: "first step", NeedsYou: "choose", Links: []string{"https://example.com"}}
	ev := ProgressEvent(p, i18n.Lang("en"), "lead-space", "space-alpha", "", true)
	if ev.Doing != "" || ev.Reached != "" || ev.NeedsYou != "" || ev.Link != "" || len(ev.Links) != 0 || ev.Text != ev.Kind || ev.Scope != "space" {
		t.Fatal(ev)
	}
	b := prompts.BriefLeader{Open: 2}
	BriefProgress(p, &b, now, time.UTC, true)
	if b.Open != 2 || b.Doing != "" || b.Reached != "" || b.NeedsYou != "" {
		t.Fatal(b)
	}
}

// A direction seat has no slug (#35196): its progress is redacted when it is private all the same, and kept when it is
// not; neither names a space.
func TestDirectionProgressPrivateWithoutSlug(t *testing.T) {
	p := assistantwire.LeaderProgressSnapshot{At: time.Now(), Doing: "sample work", Reached: "first step", NeedsYou: "choose", Links: []string{"https://example.com"}}
	ev := ProgressEvent(p, i18n.Lang("en"), "conv-lead", "", "", true)
	if ev.Doing != "" || ev.Reached != "" || ev.NeedsYou != "" || ev.Link != "" || len(ev.Links) != 0 || ev.Text != ev.Kind || ev.Scope != "" || ev.SpaceSlug != "" {
		t.Fatalf("private direction progress: %+v", ev)
	}
	ev = ProgressEvent(p, i18n.Lang("en"), "conv-lead", "", "", false)
	if ev.Doing != "sample work" || ev.Reached != "first step" || ev.NeedsYou != "choose" || ev.Link != "https://example.com" ||
		!strings.Contains(ev.Text, "sample work") || ev.Scope != "" || ev.SpaceSlug != "" {
		t.Fatalf("public direction progress: %+v", ev)
	}
}
