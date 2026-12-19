package proposalbrief

import (
	"strings"
	"testing"
)

func TestRenderDocBriefSystem(t *testing.T) {
	tech := renderDocBriefSystem(docBriefSystem{Executive: false})
	for _, want := range []string{
		"single-pass Decision Brief",
		"### Problem",
		"### Status & Done",
		"### Pending Decisions",
		"### Sections you can skip",
		"technical reviewer",
	} {
		if !strings.Contains(tech, want) {
			t.Errorf("technical system prompt missing %q", want)
		}
	}
	if strings.Contains(tech, "executive / management") {
		t.Error("non-executive prompt must use the technical register")
	}

	exec := renderDocBriefSystem(docBriefSystem{Executive: true, HasPrecheckConstraints: true})
	if !strings.Contains(exec, "executive / management") {
		t.Error("executive prompt missing register")
	}
	if !strings.Contains(exec, "PRECHECK_CONSTRAINTS") {
		t.Error("precheck constraints flag must inject the constraint instruction")
	}

	noConstraints := renderDocBriefSystem(docBriefSystem{Executive: true})
	if strings.Contains(noConstraints, "PRECHECK_CONSTRAINTS") {
		t.Error("precheck instruction must be absent when there are no constraints")
	}
}

func TestRenderDocBriefInputIncludesExcerptAndConstraints(t *testing.T) {
	out := renderDocBriefInput(docBriefInput{
		AudienceRegister:    "executive",
		DocTitle:            "Proposal: Migration",
		Ask:                 "Approve the rollout",
		Truncated:           true,
		FlaggedBareIDs:      []string{"100231", "9981"},
		UndefinedCodenames:  []string{"Project Aurora"},
		HasMissingRationale: true,
		StaleAgentDoc:       true,
		Snippets:            []briefSnippet{{Source: "meeting", Text: "rollout is staged"}},
		DocExcerpt:          "The migration moves the engine.",
	})
	for _, want := range []string{
		"AUDIENCE_REGISTER: executive",
		"DOC_TITLE: Proposal: Migration",
		"ASK: Approve the rollout",
		"TRUNCATED: true",
		"PRECHECK_CONSTRAINTS",
		"100231, 9981",
		"Project Aurora",
		"rationale",
		"over a week",
		"CONTEXT_SNIPPETS",
		"1. [meeting] rollout is staged",
		"DOCUMENT_EXCERPT:",
		"The migration moves the engine.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("input prompt missing %q", want)
		}
	}
}

func TestRenderDocBriefInputMinimal(t *testing.T) {
	out := renderDocBriefInput(docBriefInput{
		AudienceRegister: "technical",
		DocExcerpt:       "short body",
	})
	if strings.Contains(out, "PRECHECK_CONSTRAINTS") {
		t.Error("minimal input must not render an empty constraints block")
	}
	if strings.Contains(out, "DOC_TITLE:") || strings.Contains(out, "ASK:") {
		t.Error("optional title/ask lines must be omitted when empty")
	}
	if !strings.HasSuffix(strings.TrimSpace(out), "short body") {
		t.Error("excerpt must be the final section")
	}
}
