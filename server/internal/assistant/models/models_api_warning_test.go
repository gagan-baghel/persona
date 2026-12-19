package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestClaudeAPIWarningHeuristic(t *testing.T) {
	for _, tc := range []struct {
		name, base, model string
		want              bool
	}{
		{"official renamed", "https://api.anthropic.com/v1", "alias", true},
		{"local subscription proxy", "http://127.0.0.1:12345/v1", "vendor/CLAUDE-opus", true},
		{"private gateway", "http://private-gateway.example.test/v1", "claude-sonnet", true},
		{"remote gateway", "https://gateway.example.com", "claude-haiku", true},
		{"lookalike host", "https://api.anthropic.com.example.com", "other", false},
		{"another model", "http://localhost:12345", "other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				got := claudeAPIWarning(lang, tc.base, tc.model)
				if (got != "") != tc.want {
					t.Fatalf("warning=%q want=%v", got, tc.want)
				}
			}
		})
	}
}
