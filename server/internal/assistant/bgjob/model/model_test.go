package model_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/bgjob/model"
)

func TestSupervisedJobsProgressAndReminders(t *testing.T) {
	if model.ParseProgress(false, true, true).Advanced() || !model.ParseProgress(false, true, false).Advanced() {
		t.Fatal("heartbeat policy")
	}
	if model.ParseRoute("main", "other", "main", false).Escalates() {
		t.Fatal("main escalated to itself")
	}
	if route := model.ParseRoute("lead", "space", "main", true); !route.Hidden() || model.EscalationTarget(route) != model.EscalationTarget(model.ParseRoute("lead", "", "space", true)) {
		t.Fatal("skipped parent")
	}
	for n, delay := range []int64{1800, 7200, 21600, 43200, 43200} {
		if model.ParseReminder(n+1, delay-1).Due() || !model.ParseReminder(n+1, delay).Due() {
			t.Fatal(n)
		}
	}

	if !model.ParseResponse(false, true, false, false).Handled() || !model.ParseResponse(false, false, true, false).Handled() {
		t.Fatal("missed recovery")
	}
}
