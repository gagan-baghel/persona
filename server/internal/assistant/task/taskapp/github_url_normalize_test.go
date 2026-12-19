package taskapp_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
)

func TestNormalizeGitHubTaskURLTable(t *testing.T) {
	cases := []struct {
		raw      string
		wantURL  string
		wantKind string
		wantOK   bool
	}{
		{
			raw:      "https://github.com/Owner/Repo/pull/123#discussion_r456",
			wantURL:  "https://github.com/owner/repo/pull/123",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "http://www.github.com/Owner/Repo/pull/123/files?w=1#diff-abc).",
			wantURL:  "https://github.com/owner/repo/pull/123",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://github.com/owner/repo/pull/42/commits/abcdef1234",
			wantURL:  "https://github.com/owner/repo/pull/42",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://github.com/Owner/Repo/issues/456/?notification_referrer_id=1#issuecomment-789",
			wantURL:  "https://github.com/owner/repo/issues/456",
			wantKind: "issue",
			wantOK:   true,
		},
		{
			raw:      "https://github.com/%4Fwner/Re%70o/%70ull/%31%32%33",
			wantURL:  "https://github.com/owner/repo/pull/123",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://github.com/owner/repo/%69ssues/456",
			wantURL:  "https://github.com/owner/repo/issues/456",
			wantKind: "issue",
			wantOK:   true,
		},
		{raw: "https://github.com/own%2Fer/repo/pull/123", wantOK: false},
		{raw: "https://github.com/owner/re%00po/pull/123", wantOK: false},
		{raw: "https://github.com/owner/re%ZZpo/pull/123", wantOK: false},
		{raw: "https://github.com/owner/repo/actions/runs/999", wantOK: false},
		{raw: "https://gitlab.example.com/owner/repo/pull/123", wantOK: false},
		{raw: "https://github.com/owner/repo/pull/0", wantOK: false},
	}
	for _, tc := range cases {
		gotURL, gotKind, gotOK := taskapp.NormalizeGitHubTaskURL(tc.raw)
		if gotOK != tc.wantOK || gotURL != tc.wantURL || gotKind != tc.wantKind {
			t.Errorf("NormalizeGitHubTaskURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, gotURL, gotKind, gotOK, tc.wantURL, tc.wantKind, tc.wantOK)
		}
	}
}
