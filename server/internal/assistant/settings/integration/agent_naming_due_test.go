package integration_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/agentnaming"
	"github.com/nwverse/persona/server/internal/proto"
)

// migratedNamingPrefs is the test-side equivalent of the root's valid-settings conversion. The cases below use only
// valid limits and intervals, so no validation clamp is needed here.
func migratedNamingPrefs(v assistant.Settings) agentnaming.Prefs {
	on := v.AgentAutoNaming == nil || *v.AgentAutoNaming
	limit, interval := 1, 0
	if v.AgentAutoNamingMax != nil {
		limit = *v.AgentAutoNamingMax
	}
	if v.AgentAutoNamingIntervalHours != nil {
		interval = *v.AgentAutoNamingIntervalHours
	}
	return agentnaming.NewPrefs(on, limit, interval)
}

// TestAgentNameDue moved out of the assistant root unchanged in cases and assertions.
func TestAgentNameDue(t *testing.T) {
	now := time.Now()
	c := proto.Session{SessionID: "s1", Title: "Claude Code", TitleSource: proto.TitleSourcePrompt, Status: proto.StatusWorking, UpdatedAt: now}
	c.SetOutputTokens(100)
	if !agentnaming.Due(migratedNamingPrefs(assistant.Settings{}), agentnaming.Record{}, c, now) {
		t.Fatal("fresh defaults must correct a placeholder")
	}
	r := agentnaming.Record{Changes: 1, NamedAt: now.Add(-25 * time.Hour), NamedOutput: 90}
	if agentnaming.Due(migratedNamingPrefs(assistant.Settings{}), r, c, now) {
		t.Fatal("default one change was exceeded")
	}
	max, interval := 3, 24
	v := assistant.Settings{AgentAutoNamingMax: &max, AgentAutoNamingIntervalHours: &interval}
	if !agentnaming.Due(migratedNamingPrefs(v), r, c, now) {
		t.Fatal("active output did not qualify for daily refresh")
	}
	good := c
	good.Title = "Fix export"
	r.Changes = 0
	if !agentnaming.Due(migratedNamingPrefs(v), r, good, now) {
		t.Fatal("periodic opt-in must refresh an existing meaningful name too")
	}
	r.Changes = 1
	for _, mutate := range []func(*assistant.Settings, *agentnaming.Record, *proto.Session){
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) {
			off := false
			v.AgentAutoNaming = &off
		},
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { r.Changes = 3 },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { c.SetOutputTokens(r.NamedOutput) },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { c.Status = proto.StatusIdle },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) {
			c.UpdatedAt = now.Add(-time.Hour)
		},
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { r.NamedAt = now.Add(-time.Hour) },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { r.Manual = true },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { c.TitleManual = true },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) {
			c.TitleSource = proto.TitleSourceManual
		},
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) {
			c.TitleSource = proto.TitleSourceUnknown
		},
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { c.Assistant = true },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) { c.Archived = true },
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) {
			r.NextAttempt = now.Add(time.Hour)
		},
		func(v *assistant.Settings, r *agentnaming.Record, c *proto.Session) {
			r.Failures = agentnaming.FailureLimit
		},
	} {
		vv, rr, cc := v, r, c
		mutate(&vv, &rr, &cc)
		if agentnaming.Due(migratedNamingPrefs(vv), rr, cc, now) {
			t.Errorf("ineligible state accepted: %+v %+v %+v", vv, rr, cc)
		}
	}
	if agentnaming.Key("a/b", "c") == agentnaming.Key("a", "b/c") {
		t.Fatal("opaque session keys collide")
	}
}
