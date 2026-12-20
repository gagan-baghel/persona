package inboxrun

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestConfigValidateBoundaries(t *testing.T) {
	good := Config{Enabled: true, Sources: []CommandSource{{
		ID: "s1", Command: "/usr/bin/true", IntervalSeconds: 120, Format: FormatLines, Tier: TierAction,
	}}, Scripts: []Script{{ID: "sc1", Path: "/bin/false", TimeoutSeconds: 10}},
		Rules: []Rule{{ID: "r1", Source: SourceID, Tag: "repo", Value: "o/r", ScriptID: "sc1"}}}
	if err := ValidateConfig(good); err != nil {
		t.Fatalf("good config rejected: %v", err)
	}
	bad := []struct {
		name string
		mut  func(*Config)
	}{
		{"relative command", func(c *Config) { c.Sources[0].Command = "true" }},
		{"short interval", func(c *Config) { c.Sources[0].IntervalSeconds = 1 }},
		{"bad format", func(c *Config) { c.Sources[0].Format = "yaml" }},
		{"bad tier", func(c *Config) { c.Sources[0].Tier = "urgent" }},
		{"duplicate source", func(c *Config) { c.Sources = append(c.Sources, c.Sources[0]) }},
		{"relative script", func(c *Config) { c.Scripts[0].Path = "false" }},
		{"unknown rule script", func(c *Config) { c.Rules[0].ScriptID = "nope" }},
		{"bad rule tag", func(c *Config) { c.Rules[0].Tag = "sender2" }},
		{"empty rule value", func(c *Config) { c.Rules[0].Value = "" }},
	}
	for _, tc := range bad {
		c := good
		tc.mut(&c)
		if err := ValidateConfig(c); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
}

func TestParseLinesAndJSONL(t *testing.T) {
	recs, err := ParseOutput(FormatLines, "one\n\n  two  \n")
	if err != nil || len(recs) != 2 {
		t.Fatalf("lines: recs=%d err=%v", len(recs), err)
	}
	if recs[0].Title != "one" || recs[1].Title != "two" {
		t.Fatalf("unexpected titles: %+v", recs)
	}
	jsonl := `{"id":"a","title":"A title","body":"body A","tags":[{"key":"repo","value":"o/r"}]}
{"key":"k2","preview":"preview two"}
`
	recs, err = ParseOutput(FormatJSONL, jsonl)
	if err != nil || len(recs) != 2 {
		t.Fatalf("jsonl: recs=%d err=%v", len(recs), err)
	}
	if recs[0].Key != "a" || recs[0].Tags[0].Value != "o/r" {
		t.Fatalf("jsonl first record wrong: %+v", recs[0])
	}
	if recs[1].Key != "k2" || recs[1].Title != "preview two" {
		t.Fatalf("jsonl second record wrong: %+v", recs[1])
	}
	if _, err := ParseOutput(FormatJSONL, "{not json}\n"); err == nil {
		t.Fatal("malformed jsonl must error")
	}
	if _, err := ParseOutput("bogus", "x"); err == nil {
		t.Fatal("unknown format must error")
	}
}

func TestParseVerdict(t *testing.T) {
	for _, action := range []string{VerdictDone, VerdictFYI, VerdictEscalate} {
		v, err := ParseVerdict(`{"action":"` + action + `","note":"n"}`)
		if err != nil || v.Action != action {
			t.Fatalf("action %s: v=%+v err=%v", action, v, err)
		}
	}
	if _, err := ParseVerdict(`{"action":"maybe"}`); err == nil {
		t.Fatal("unknown verdict must fail")
	}
	if _, err := ParseVerdict(""); err == nil {
		t.Fatal("empty verdict must fail")
	}
	// A script may print log lines before the JSON object.
	v, err := ParseVerdict("starting...\n{\"action\":\"fyi\",\"note\":\"ok\"}\n")
	if err != nil || v.Action != VerdictFYI {
		t.Fatalf("mixed output: v=%+v err=%v", v, err)
	}
}

func TestMatchRule(t *testing.T) {
	rules := []Rule{{ID: "r1", Source: SourceID, Tag: "repo", Value: "o/r", ScriptID: "s1"}}
	if MatchRule(rules, SourceID, []Tag{{Key: "repo", Value: "o/r"}}) == nil {
		t.Fatal("expected match")
	}
	if MatchRule(rules, SourceID, []Tag{{Key: "repo", Value: "other"}}) != nil {
		t.Fatal("value mismatch must not match")
	}
	if MatchRule(rules, "other", []Tag{{Key: "repo", Value: "o/r"}}) != nil {
		t.Fatal("source mismatch must not match")
	}
}

func TestNextDue(t *testing.T) {
	now := time.Unix(1000, 0)
	if !NextDue(time.Time{}, time.Minute, now) {
		t.Fatal("zero last run is due")
	}
	if NextDue(now.Add(-30*time.Second), time.Minute, now) {
		t.Fatal("not due before interval")
	}
	if !NextDue(now.Add(-time.Minute), time.Minute, now) {
		t.Fatal("due at interval")
	}
}

func TestRunExecutableTimeoutAndCap(t *testing.T) {
	ctx := context.Background()
	// Sleep longer than the timeout: must report timeout, not hang.
	res := RunExecutable(ctx, "/bin/sleep", []string{"5"}, nil, 100*time.Millisecond)
	if !res.TimedOut {
		t.Fatalf("expected timeout, got exit=%d err=%q", res.ExitCode, res.Stderr)
	}
	// Output cap: a command printing more than MaxOutputBytes is truncated.
	res = RunExecutable(ctx, "/bin/sh", []string{"-c", "head -c 1000000 /dev/zero | tr '\\0' 'x'"}, nil, 5*time.Second)
	if res.ExitCode != 0 {
		t.Fatalf("cap command exit=%d stderr=%s", res.ExitCode, res.Stderr)
	}
	if len(res.Stdout) > MaxOutputBytes {
		t.Fatalf("stdout not capped: %d", len(res.Stdout))
	}
	if !res.Truncated {
		t.Fatal("expected truncated flag")
	}
	// Non-zero exit is captured.
	res = RunExecutable(ctx, "/bin/false", nil, nil, time.Second)
	if res.ExitCode != 1 {
		t.Fatalf("expected exit 1, got %d", res.ExitCode)
	}
}

func TestItemIDStableAndDistinct(t *testing.T) {
	a := ItemID("src", "key1")
	b := ItemID("src", "key1")
	c := ItemID("src", "key2")
	if a != b || a == c || !strings.HasPrefix(a, SourceID+":") {
		t.Fatalf("ids: %q %q %q", a, b, c)
	}
}

func TestVerdictThingsRoundTrip(t *testing.T) {
	it := CollectedItem{Thread: "command/k1", Last: "k1", Tags: []Tag{{Key: "repo", Value: "o/r", Name: "o/r"}}}
	done := VerdictThings(it, VerdictDone, "  merged  ")
	if len(done) != 1 || done[0].Done != "read" || done[0].Thread != it.Thread || len(done[0].Tags) != 1 {
		t.Fatalf("done things: %+v", done)
	}
	fyi := VerdictThings(it, VerdictFYI, "note")
	if len(fyi) != 1 || string(fyi[0].Tier) != "fyi" || fyi[0].Why != "note" || len(fyi[0].Tags) != 1 {
		t.Fatalf("fyi things: %+v", fyi)
	}
	if got := VerdictThings(it, VerdictEscalate, ""); got != nil {
		t.Fatalf("escalate must produce no round, got %+v", got)
	}
}
