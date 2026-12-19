package schedule

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestApiErrorTextRequiresLeadingMarker(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{name: "leading api error", text: "API Error: 503 upstream unavailable", want: true},
		{name: "leading api error after whitespace", text: "\n  API Error: 429 rate limited\n", want: true},
		{name: "leading model selection error", text: "There's an issue with the selected model", want: true},
		{name: "quoted in prose", text: "The report explains that `API Error: 503 upstream unavailable` is transient.", want: false},
		{name: "inline after explanation", text: "The command failed because API Error: 503 was returned by the gateway.", want: false},
		{name: "ordinary report", text: "Completed the routine. Everything is healthy.", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ApiErrorText(tc.text); got != tc.want {
				t.Fatalf("ApiErrorText(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestLastTurnAPIErrorIgnoresQuotedMarkerInFinalReport(t *testing.T) {
	host := &roundTrackingTestHost{}
	c := New(host)
	report := "## Daily report\n\nThe upstream returned `API Error: 503 upstream unavailable` once, then recovered.\n\nAll checks passed."
	host.items = []proto.Item{
		{ID: "a-report", Role: "assistant", Kind: proto.KindText, Text: report},
	}
	if got := c.LastTurnAPIError(t.Context(), "server", "chat-1"); got != "" {
		t.Fatalf("LastTurnAPIError returned quoted report text: %q", got)
	}

	host.items[0].Text = "API Error: 503 upstream unavailable"
	if got := c.LastTurnAPIError(t.Context(), "server", "chat-1"); got == "" {
		t.Fatal("LastTurnAPIError did not detect a real leading API error")
	}
}
