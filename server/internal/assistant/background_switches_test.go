package assistant

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestBackgroundSwitchEffectiveValues(t *testing.T) {
	enabled, disabled := true, false
	values := []struct {
		name string
		ptr  *bool
		want bool
	}{
		{name: "true", ptr: &enabled, want: true},
		{name: "false", ptr: &disabled, want: false},
	}
	gates := []struct {
		name    string
		jsonKey string
		nilWant bool
		field   func(*Settings) **bool
	}{
		{
			name: "inbox triage", jsonKey: "inbox_triage_enabled", nilWant: true,
			field: func(v *Settings) **bool { return &v.InboxTriageEnabled },
		},
		{
			name: "inbox translation", jsonKey: "inbox_translate_enabled", nilWant: true,
			field: func(v *Settings) **bool { return &v.InboxTranslateEnabled },
		},
		{
			name: "schedules paused", jsonKey: "schedules_paused", nilWant: false,
			field: func(v *Settings) **bool { return &v.SchedulesPaused },
		},
	}
	for _, gate := range gates {
		t.Run(gate.name+"/nil", func(t *testing.T) {
			assertBackgroundSwitchView(t, gate.jsonKey, Settings{}, gate.nilWant)
		})
		for _, value := range values {
			t.Run(gate.name+"/"+value.name, func(t *testing.T) {
				v := Settings{}
				*gate.field(&v) = value.ptr
				assertBackgroundSwitchView(t, gate.jsonKey, v, value.want)
			})
		}
	}
}

func assertBackgroundSwitchView(t *testing.T, key string, v Settings, want bool) {
	t.Helper()
	out := assistantView{
		Settings:              v,
		InboxTriageEnabled:    inboxTriageEnabledOf(v),
		InboxTranslateEnabled: inboxTranslateEnabledOf(v),
		SchedulesPaused:       schedulesPausedOf(v),
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	valueRaw, ok := fields[key]
	if !ok {
		t.Fatalf("GET view omits %s", key)
	}
	var got bool
	if err := json.Unmarshal(valueRaw, &got); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	if got != want {
		t.Fatalf("%s = %t, want %t", key, got, want)
	}
}

func TestInboxTriageModelAllowed(t *testing.T) {
	disabled := false
	v := Settings{InboxTriageEnabled: &disabled}
	ctx := context.Background()
	if !inboxTriageModelAllowed(ctx, v, purposeTriage) {
		t.Fatal("the shared legacy purpose outside the Inbox must keep working")
	}
	if inboxTriageModelAllowed(withInboxTriageCall(ctx), v, purposeTriage) {
		t.Fatal("an Inbox legacy-purpose call was not blocked")
	}
	if inboxTriageModelAllowed(ctx, v, assistantwire.PurposeInboxTriageGroup) {
		t.Fatal("group triage was not blocked")
	}
	if !inboxTriageModelAllowed(ctx, v, models.PurposeTranslate) || !inboxTriageModelAllowed(ctx, v, purposeDraft) {
		t.Fatal("translation and drafts must not follow the triage switch")
	}
}

func TestInboxTriagePurposeGate(t *testing.T) {
	for _, purpose := range []string{
		purposeTriage,
		purposeJudge,
		assistantwire.PurposeInboxTriageItem,
		assistantwire.PurposeInboxTriageGroup,
		assistantwire.PurposeInboxTriageRecheck,
		assistantwire.PurposeInboxTriagePromise,
		assistantwire.PurposeInboxTriageTitle,
		assistantwire.PurposeInboxTriageRoute,
		"inbox.triage.future-operation",
	} {
		if !inboxTriagePurpose(purpose) {
			t.Errorf("%s is not covered by the triage switch", purpose)
		}
	}
	for _, purpose := range []string{
		models.PurposeTranslate,
		purposeDraft,
		assistantwire.PurposeAgentNaming,
		assistantwire.PurposeOwnerWordsTriage,
		"kb",
	} {
		if inboxTriagePurpose(purpose) {
			t.Errorf("%s must not follow the inbox triage switch", purpose)
		}
	}
}
