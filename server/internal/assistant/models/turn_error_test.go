package models

import (
	"github.com/nwverse/persona/server/internal/proto"
	"strings"
	"testing"
)

const (
	desyncText  = "agent executor error: expected pending tool step at index 7, got status CORTEX_STEP_STATUS_CANCELED"
	doneText    = "agent executor error: expected pending tool step at index 5, got status CORTEX_STEP_STATUS_DONE"
	plannerText = "agent executor error: expected tool step at index 6, got CORTEX_STEP_TYPE_PLANNER_RESPONSE"
)

func apiErrorTurn(id, text string) proto.Session {
	return proto.Session{SessionID: id, Status: proto.StatusDone, TurnError: text}
}

func desyncTurn(id, text string) proto.Session {
	row := apiErrorTurn(id, text)
	row.TurnErrorKind, row.TurnErrorCode = proto.TurnErrorTransient, proto.TurnErrorRuntimeStepDesync
	return row
}

func TestSupervisedProviderFailureClassifiesRuntimeErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{"authentication", "Please run /login · API Error: 403 Forbidden", true},
		{"unsupported model", "The 'example-model' model is not supported when using this account.", true},
		{"unavailable", "API Error: 503 Service Unavailable", true},
		{"quoted error", "I reproduced API Error: 403 Forbidden. May I continue?", false},
		{"genuine question", "Which document should I update?", false},
		{"context limit", "API Error: 400 Prompt is too long", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := proto.Session{Status: proto.StatusBlocked, LastText: tc.text}
			if got := LauncherTurnFailed(row); got != tc.want {
				t.Fatalf("LauncherTurnFailed = %t, want %t", got, tc.want)
			}
			row.PendingInteractions = 1
			if LauncherTurnFailed(row) {
				t.Fatal("provider classification masked a pending interaction")
			}
		})
	}
}

// What a turn's model API error says is wrong, for the card that says what to fix; sign-in, the key and the model are
// the user's (turn_error_kind user), a rate limit is not.
func TestTurnErrorCodes(t *testing.T) {
	for text, want := range map[string]string{
		"Not logged in · Please run /login":                                            proto.TurnErrorNotLoggedIn,
		"Invalid API key · Please run /login":                                          proto.TurnErrorAuthFailed,
		"Failed to authenticate. API Error: 401 invalid x-api-key":                     proto.TurnErrorAuthFailed,
		"OAuth token has expired. Please obtain a new token":                           proto.TurnErrorAuthFailed,
		"There's an issue with the selected model (x). It may not exist.":              proto.TurnErrorModelRoute,
		`API Error: 400 {"error":{"message":"no account match for model speech_o50"}}`: proto.TurnErrorModelRoute,
		"API Error: 429 rate limit exceeded":                                           proto.TurnErrorRateLimited,
		"API Error: 503 no eligible upstream account is currently available":           proto.TurnErrorUpstreamUnavailable,
		"API Error: 503 no eligible upstream account for model claude-sonnet-4-5":      proto.TurnErrorUpstreamUnavailable,
		"API Error: 529 Overloaded":                                                    "",
		"API Error: Connection error.":                                                 "",
	} {
		if got := TurnErrorCode(text); got != want {
			t.Errorf("TurnErrorCode(%q) = %q, want %q", text, got, want)
		}
	}
	if !UserTurnError(proto.TurnErrorNotLoggedIn) || UserTurnError(proto.TurnErrorRateLimited) ||
		UserTurnError(proto.TurnErrorUpstreamUnavailable) || UserTurnError("") {
		t.Error("UserTurnError")
	}
}

// Precedence pins the shared chain order: context sits under tool-search and image classes and over account
// exhaustion and the launcher classifier.
func TestContextTooLongCodePrecedence(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			"under tool search refused",
			"API Error: 400 request is not representable on this edge: ToolSearch is not supported on this endpoint; prompt length 1202961 exceeds max length 1040384",
			proto.TurnErrorToolSearchUnsupported,
		},
		{
			"under image limit",
			"API Error: 400 Request too large (max 32MB); prompt length 1202961 exceeds max length 1040384",
			proto.TurnErrorImagesTooLarge,
		},
		{
			"over account exhausted",
			"prompt length 1202961 exceeds max length 1040384; no eligible upstream account",
			proto.TurnErrorContextTooLong,
		},
		{
			"account exhausted alone still maps upstream",
			"API Error: no eligible upstream account",
			proto.TurnErrorUpstreamUnavailable,
		},
		{
			"command too long is not context overflow",
			"command too long",
			"",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TurnErrorCode(tc.text); got != tc.want {
				t.Fatalf("TurnErrorCode(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}

	// Output-side max_tokens errors must never map to context_too_long; whatever the launcher/rate fallback
	// yields, the new code is excluded.
	if got := TurnErrorCode("API Error: 400 max_tokens 1000000 exceeds the maximum output token limit of 64000"); got == proto.TurnErrorContextTooLong {
		t.Fatalf("output token error classified as context_too_long: %q", got)
	}
}

func TestRuntimeStepDesyncIsTransientOnlyWithItsCode(t *testing.T) {
	withTools := desyncText + " (not run: mcp_github_search, run_command)"
	for _, tc := range []struct {
		name string
		c    proto.Session
		want bool
	}{
		{"structured", desyncTurn("s1", desyncText), true},
		{"structured with tools", desyncTurn("s1", withTools), true},
		{"CANCELLED spelling", desyncTurn("s1", strings.Replace(desyncText, "CANCELED", "CANCELLED", 1)), true},
		{"expected step already done", desyncTurn("s1", doneText), true},
		{"planner response in its place", desyncTurn("s1", plannerText), true},
		{"the collision words without the code", apiErrorTurn("s1", doneText), false},
		{"the same words without the code", apiErrorTurn("s1", desyncText), false},
		{"the code without transient", func() proto.Session { c := desyncTurn("s1", desyncText); c.TurnErrorKind = ""; return c }(), false},
		{"the code on other words", desyncTurn("s1", "Request was canceled by the user"), false},
		{"unrecoverable wins", func() proto.Session {
			c := desyncTurn("s1", desyncText)
			c.TurnErrorKind = proto.TurnErrorUnrecoverable
			return c
		}(), false},
	} {
		if got := TurnErrorTransient(tc.c); got != tc.want {
			t.Errorf("%s: TurnErrorTransient = %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := SessionTurnErrorCode(desyncTurn("s1", withTools)); got != proto.TurnErrorRuntimeStepDesync {
		t.Fatalf("SessionTurnErrorCode = %q, want the structured code kept", got)
	}
	if got := SessionTurnErrorCode(apiErrorTurn("s1", desyncText)); got != "" {
		t.Fatalf("SessionTurnErrorCode without the runtime's code = %q", got)
	}
}

func TestTransientErrors(t *testing.T) {
	for text, want := range map[string]bool{
		"API Error: 503 no eligible upstream account":                                             true,
		"API Error: 529 {\"type\":\"overloaded_error\"}":                                          true,
		"API Error: Connection error.":                                                            true,
		"API Error: Request timed out.":                                                           true,
		"API Error: 429 rate limit exceeded":                                                      true,
		"API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)":          true,
		"API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)":          true,
		"API Error: Can't reach the API server — check your internet or DNS (FailedToOpenSocket)": true,
		"API Error: The API is temporarily unavailable":                                           true,
		"API Error: No response from API (waited 5m)":                                             true,
		"API Error: Unable to connect to API (ECONNREFUSED)":                                      true,
		"API Error: Unable to connect to API: SSL certificate verification failed. See https://docs.claude.com/en/docs/claude-code/network-config": false,
		"Failed to authenticate. API Error: 401 invalid x-api-key":                                                                                 false,
		"OAuth token has expired. Please obtain a new token":                                                                                       false,
		"Invalid API key · Please run /login":                                                                                                      false,
		"There's an issue with the selected model (x). It may not exist":                                                                           false,
		// #3208: what a "Continue" can fix, and what it cannot.
		"API Error: Connection lost mid-response": true,
		"API Error: 502 Bad Gateway":              true,
		"API Error: 504 Gateway Timeout":          true,
		"API Error: 500 {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Internal server error\"}}": true,
		"API Error: read ECONNRESET":                         true,
		"API Error: connect ECONNREFUSED 127.0.0.1:443":      true,
		"API Error: upstream request timed out after 4000ms": true,
		"API Error: 400 {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"bad\"}}": false,
		"API Error: 400 upstream rejected the request":                                                           false,
		"Prompt is too long": false,
		"API Error: input exceeds the context window of this model": false,
		"API Error: 403 {\"error\":\"forbidden\"} from upstream":    false,
		"API Error: Request was aborted.":                           false,
	} {
		if got := TransientError(text); got != want {
			t.Errorf("TransientError(%q) = %v, want %v", text, got, want)
		}
	}
}

// A context overflow (#24951), an image limit (#13045) and a sealed compaction name a cause a "Continue" cannot fix,
// whatever transient words come with them.
func TestTransientErrorKeepsPermanentCauses(t *testing.T) {
	const sealed = "This conversation was compacted natively by <account>: the compaction is sealed (encrypted) to that account and can't go to it now"
	for _, text := range []string{
		"API Error: 400 prompt length 1202961 exceeds max length 1040384",
		"prompt length 1202961 exceeds max length 1040384",
		"input length 500000 exceeds max tokens 200000",
		"context_length_exceeded",
		"This model's maximum context length is 200000 tokens.",
		"context window exceeded by the request",
		"input is too long",
		"Request too large (max 32MB). Accumulated images and attachments in the conversation pushed the request over the limit.",
		"API Error: 413 request_too_large: request body exceeds 32MB",
		"API Error: an image in the conversation could not be processed and was removed.",
		"API Error: 400 At least one of the image dimensions exceed max allowed size for many-image requests: 2000 pixels",
		"resolving message[261] media: mediaresolve: request inline media budget exceeded: request media exceeds limit 25165824",
		"API Error: 503 upstream: resolving message[261] media: mediaresolve: request inline media budget exceeded: request media exceeds limit 25165824",
		sealed, "API Error: 503 upstream: " + sealed, strings.ToUpper(sealed),
	} {
		if TransientError(text) {
			t.Errorf("TransientError(%q) = true, want false", text)
		}
	}
}

func TestMediaBudgetExceededClassification(t *testing.T) {
	const raw = "resolving message[261] media: mediaresolve: request inline media budget exceeded: request media exceeds limit 25165824"
	if got := TurnErrorCode(raw); got != proto.TurnErrorMediaBudgetExceeded {
		t.Fatalf("TurnErrorCode = %q, want %q", got, proto.TurnErrorMediaBudgetExceeded)
	}
	if !UserTurnError(proto.TurnErrorMediaBudgetExceeded) {
		t.Fatal("UserTurnError(media_budget_exceeded) = false, want true")
	}
	row := proto.Session{
		TurnError:     raw,
		TurnErrorKind: proto.TurnErrorTransient, // even if an older runtime mislabels kind, server treats it as non-transient
		TurnErrorCode: proto.TurnErrorMediaBudgetExceeded,
	}
	if TurnErrorTransient(row) {
		t.Fatal("TurnErrorTransient(media_budget_exceeded) = true, want false")
	}
	if !PermanentUserError(raw) {
		t.Fatal("PermanentUserError(media_budget_exceeded) = false, want true")
	}
}

func TestContextStalledRequiresRuntimeEvidence(t *testing.T) {
	row := proto.Session{TurnError: "API error (attempt 1): request failed: stream idle timeout (10m0s): context deadline exceeded"}
	if SessionTurnErrorCode(row) == proto.TurnErrorContextStalled {
		t.Fatal("a single timeout stalled the conversation")
	}
	row.TurnErrorCode, row.TurnErrorKind = proto.TurnErrorContextStalled, proto.TurnErrorUser
	if SessionTurnErrorCode(row) != proto.TurnErrorContextStalled || TurnErrorTransient(row) {
		t.Fatal("a stalled conversation must keep its recovery code and stop automatic retries")
	}
}
