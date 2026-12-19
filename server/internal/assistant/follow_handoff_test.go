package assistant

import (
	"testing"
	"time"
)

func TestFollowHandoffIsOffByDefault(t *testing.T) {
	var v Settings
	if v.FollowDefaultsAcrossAgents != nil {
		t.Fatal("follow_defaults_across_agents is set by default")
	}
}

// #30176 review: with conversation segments switched off no handoff ever starts (followHandoff), so Switch all models
// must not make a conversation on another kind of agent follow the defaults either: it would show a launcher and a
// model that never run. The setting alone is not enough; both have to be on.
func TestSwitchAllFollowsAcrossAgentsOnlyWithSegments(t *testing.T) {
	s, _, d, _ := logicalPair(t, "pi")
	ctx := t.Context()
	host := modelsHost{s: s}
	if host.FollowAcrossAgents(ctx) {
		t.Fatal("follows across agents with the setting off")
	}
	if err := d.PutSetting(ctx, settingsKey, map[string]bool{"follow_defaults_across_agents": true}); err != nil {
		t.Fatal(err)
	}
	s.prefs.profile.Replace(nil, time.Time{})
	if !host.FollowAcrossAgents(ctx) {
		t.Fatal("does not follow across agents with the setting and segments on")
	}
	if err := d.PutSetting(ctx, conversationSegmentsKey, map[string]bool{"enabled": false}); err != nil {
		t.Fatal(err)
	}
	if host.FollowAcrossAgents(ctx) {
		t.Fatal("follows across agents with conversation segments off, where no handoff starts")
	}
	if s.followHandoff(ctx, "server", "side-chat", map[string]any{"text": "hi"}) {
		t.Fatal("handed off with conversation segments off")
	}
}
