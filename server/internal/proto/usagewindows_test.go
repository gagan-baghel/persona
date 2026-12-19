package proto

import "testing"

func TestAntigravityModelScopePartner(t *testing.T) {
	for name, want := range map[string]string{"partner": "claude/gpt", "partner models": "claude/gpt", " Partner Models ": "claude/gpt", "gemini": "gemini", "Gemini models": "gemini"} {
		if got := AntigravityModelScope(name); got != want {
			t.Errorf("scope of %q = %q, want %q", name, got, want)
		}
	}
}
