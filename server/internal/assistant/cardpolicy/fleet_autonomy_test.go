package cardpolicy

import (
	"errors"
	"testing"
)

func TestFleetCallerEligibleFailClosed(t *testing.T) {
	base := FleetCallerInput{
		enabled:   true,
		machineID: "box",
		sessionID: "sess-1",
	}
	if !FleetCallerEligible(base) {
		t.Fatal("expected clean confirmed interactive owner call to be eligible")
	}

	cases := []struct {
		name string
		edit func(*FleetCallerInput)
	}{
		{"switch off", func(in *FleetCallerInput) { in.enabled = false }},
		{"empty machine", func(in *FleetCallerInput) { in.machineID = "" }},
		{"empty session", func(in *FleetCallerInput) { in.sessionID = "" }},
		{"pending or unknown trust", func(in *FleetCallerInput) { in.machineTrustErr = errors.New("pending") }},
		{"unattended", func(in *FleetCallerInput) { in.unattended = true }},
		{"guest", func(in *FleetCallerInput) { in.guest = true }},
		{"inbox", func(in *FleetCallerInput) { in.inbox = true }},
		{"aside", func(in *FleetCallerInput) { in.aside = true }},
		{"meeting", func(in *FleetCallerInput) { in.meeting = true }},
		{"health space", func(in *FleetCallerInput) { in.space = "health" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.edit(&in)
			if FleetCallerEligible(in) {
				t.Fatalf("expected %s to fail closed", tc.name)
			}
		})
	}
}

func TestValidFleetTaskDir(t *testing.T) {
	const home = "/home/dev"
	const realHome = "/srv/home/dev"

	allowed := []string{
		"/home/dev/code/project",
		"~/code/project",
		"/tmp/worktree-1",
		"/var/folders/ab/cd/T/work",
		"/home/dev/repo/pkg/.config",
		`C:\Users\dev\code\project`,
	}
	for _, dir := range allowed {
		if !ValidFleetTaskDir(dir, home, realHome) {
			t.Errorf("expected %q to be allowed", dir)
		}
	}

	blocked := []string{
		"",
		"relative/path",
		"/",
		"/etc",
		"/etc/ssh",
		"/proc/1",
		"/sys/kernel",
		"/dev",
		"/root",
		"~",
		"~/.ssh",
		"~/.ssh/keys",
		"~/.persona",
		"~/.persona/managers/assistant",
		"~/.lark-cli",
		"~/.config",
		"~/.config/lark-cli",
		"~/.gnupg",
		"~/.aws",
		"~/.kube",
		"/home/dev/.ssh",
		"/home/dev/.persona/data",
		"/home/dev/.lark-cli/tokens",
		"/home/dev/.config",
		"/home/dev/code/../../dev/.ssh",
		"/srv/home/dev/.config/secret",
		"/Users/dev/.ssh",
		"/Users/dev/.config",
		"/tmp/foo/.persona/state",
		`C:\`,
		`C:\Users\dev\.ssh`,
		`C:\Users\dev\.persona`,
		`C:\Users\dev\.config`,
		`C:\Windows\System32`,
	}
	for _, dir := range blocked {
		if ValidFleetTaskDir(dir, home, realHome) {
			t.Errorf("expected %q to be blocked", dir)
		}
	}
}

func TestInternalScheduleEligible(t *testing.T) {
	base := InternalScheduleInput{
		callerOK:               true,
		targetMachineConfirmed: true,
		push:                   "asked",
		inbox:                  "",
		repeat:                 "interval",
		everyMinutes:           15,
	}
	if !InternalScheduleEligible(base) {
		t.Fatal("expected clean 15m interval schedule to be eligible")
	}
	daily := base
	daily.repeat, daily.everyMinutes = "daily", 0
	if !InternalScheduleEligible(daily) {
		t.Fatal("expected clean daily schedule to be eligible")
	}
	shortWithUntil := base
	shortWithUntil.everyMinutes, shortWithUntil.hasUntil = 5, true
	if !InternalScheduleEligible(shortWithUntil) {
		t.Fatal("expected <15m interval with until to be eligible")
	}
	cronOK := base
	cronOK.repeat, cronOK.everyMinutes, cronOK.cronMinGapMinutes = "cron", 0, 30
	if !InternalScheduleEligible(cronOK) {
		t.Fatal("expected >=15m cron schedule to be eligible")
	}

	denied := []struct {
		name string
		edit func(*InternalScheduleInput)
	}{
		{"caller ineligible", func(in *InternalScheduleInput) { in.callerOK = false }},
		{"unconfirmed target", func(in *InternalScheduleInput) { in.targetMachineConfirmed = false }},
		{"new run_if", func(in *InternalScheduleInput) { in.hasNewOrModifiedRunIf = true }},
		{"prompt selections", func(in *InternalScheduleInput) { in.hasPromptSelections = true }},
		{"caller space", func(in *InternalScheduleInput) { in.callerSpace = "health" }},
		{"task space", func(in *InternalScheduleInput) { in.taskSpace = "health" }},
		{"prev space", func(in *InternalScheduleInput) { in.prevSpace = "health" }},
		{"push every empty", func(in *InternalScheduleInput) { in.push = "" }},
		{"push every", func(in *InternalScheduleInput) { in.push = "every" }},
		{"push always", func(in *InternalScheduleInput) { in.push = "always" }},
		{"inbox always", func(in *InternalScheduleInput) { in.inbox = "always" }},
		{"inbox every", func(in *InternalScheduleInput) { in.inbox = "every" }},
		{"inbox worthy", func(in *InternalScheduleInput) { in.inbox = "worthy" }},
		{"api provider", func(in *InternalScheduleInput) { in.usesAPIProvider = true }},
		{"interval <15m without until", func(in *InternalScheduleInput) { in.everyMinutes = 10; in.hasUntil = false }},
		{"cron <15m without until", func(in *InternalScheduleInput) { in.repeat = "cron"; in.cronMinGapMinutes = 5; in.hasUntil = false }},
		{"unknown repeat", func(in *InternalScheduleInput) { in.repeat = "once" }},
	}
	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.edit(&in)
			if InternalScheduleEligible(in) {
				t.Fatalf("expected %s to be denied", tc.name)
			}
		})
	}
}

func TestInternalWatchEligible(t *testing.T) {
	if !InternalWatchEligible(true, "", "", "notify") {
		t.Fatal("expected notify watch in personal domain to be eligible")
	}
	if !InternalWatchEligible(true, "", "", "wake") {
		t.Fatal("expected wake watch in personal domain to be eligible")
	}
	if InternalWatchEligible(false, "", "", "notify") {
		t.Fatal("expected ineligible caller to be denied")
	}
	if InternalWatchEligible(true, "health", "", "notify") || InternalWatchEligible(true, "", "health", "notify") {
		t.Fatal("expected space watch to be denied")
	}
	if InternalWatchEligible(true, "", "", "webhook") || InternalWatchEligible(true, "", "", "") {
		t.Fatal("expected non-readonly watch action to be denied")
	}
}
