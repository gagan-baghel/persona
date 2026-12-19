package github

import (
	"testing"
	"time"
)

func TestNotificationRules(t *testing.T) {
	defaults := NewRules("", nil, nil)
	if defaults.CI() != CIMine || !defaults.Ignored("train/x") || defaults.Ignored("train/x/y") || NewRules("", nil, []string{}).Ignored("train/x") {
		t.Fatal("default and empty ignore patterns changed")
	}
	rules := NewRules(CIOff, []string{"Org/Repo"}, nil)
	for thread, want := range map[string]int{
		"notification:7": LegacyNotification, "ci:org/repo@train/x": IgnoredBranch, "ci:org/repo@main": DisabledCI,
		"org/repo#7": MutedRepo, "org/other#7": Included,
	} {
		if got := rules.Exclusion(thread); got != want {
			t.Errorf("%q: got %d want %d", thread, got, want)
		}
	}
	allowed := func(s string) bool { return s == "Org/Repo" }
	if err := rules.Validate(allowed); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Rules{NewRules("other", nil, nil), NewRules("", []string{"bad"}, nil), NewRules("", nil, []string{""}), NewRules("", nil, []string{"["})} {
		if bad.Validate(allowed) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestCIThreadAndQueries(t *testing.T) {
	const repo, branch = "Org/Repo", "topic/a@b+c"
	for _, status := range []string{"FAILED", "Timed Out", "failure"} {
		run, ok := ParseCI("  Unit tests workflow run, Attempt #2 " + status + " for " + branch + " branch  ")
		if !ok || !run.Failed() || run.Succeeded() || run.Branch() != branch || run.workflow != "Unit tests" {
			t.Errorf("parsed %+v", run)
		}
	}
	if _, ok := ParseCI("missing branch"); ok {
		t.Fatal("accepted malformed title")
	}
	if r, b, ok := SplitCIThread(CIThread(repo, branch)); !ok || r != repo || b != branch {
		t.Errorf("split %q %q", r, b)
	}
	if got := OpenPullsPath(repo, branch); got != "/repos/Org/Repo/pulls?head=Org%3Atopic%2Fa%40b%2Bc&state=open" {
		t.Error(got)
	}
	if got := RunsPath(repo, branch); got != "/repos/Org/Repo/actions/runs?branch=topic%2Fa%40b%2Bc&per_page=20" {
		t.Error(got)
	}
	if got := ActionsURL("https://example.com/r", branch); got != "https://example.com/r/actions?query=branch%3Atopic%2Fa%40b%2Bc" {
		t.Error(got)
	}
}

func TestNewestSettledRun(t *testing.T) {
	now := time.Unix(900, 0)
	runs := []WorkflowRun{
		{Name: "lint", Status: "completed", Conclusion: "success"},
		{Name: "lint", Status: "completed", Conclusion: "failure", UpdatedAt: now.Add(-time.Hour)},
		{Name: "build", Status: "completed", Conclusion: "cancelled"},
		{Name: "build", Status: "completed", Conclusion: "timed_out", UpdatedAt: now},
	}
	if _, _, green := LatestFailure(runs[:3], now, time.Minute); !green {
		t.Fatal("older failure reopened a passing workflow")
	}
	if name, _, green := LatestFailure(runs, now, time.Minute); green || name != "" {
		t.Fatal("unsettled failure should block success but not notify yet")
	}
	if name, at, green := LatestFailure(runs, now.Add(time.Minute), time.Minute); green || name != "build" || !at.Equal(now) {
		t.Errorf("got %q %v green=%t", name, at, green)
	}
}
