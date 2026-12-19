package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

const responsesNoneRejected = `{"error":{"message":"Unsupported value: 'none' is not supported with the 'chat-latest' model. Supported values are: 'medium'.","param":"reasoning.effort","code":"unsupported_value"}}`

func TestResponsesReasoningEffortCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, base, model, effort, rejection string
		disable, repeatRejection             bool
		want                                 []string
		wantError                            bool
	}{
		{name: "official stored Off", base: "https://api.openai.com/v1", model: "chat-latest", effort: "off", want: []string{""}},
		{name: "official request Off", base: "https://api.openai.com/v1", model: "chat-latest", effort: "medium", disable: true, want: []string{""}},
		{name: "official explicit Medium", base: "https://api.openai.com/v1", model: "chat-latest", effort: "medium", want: []string{"medium"}},
		{name: "compatible alias keeps Off", base: "https://gateway.example/v1", model: "chat-latest", effort: "off", want: []string{"none"}},
		{name: "other official model keeps Off", base: "https://api.openai.com/v1", model: "other-model", effort: "off", want: []string{"none"}},
		{name: "unlisted model rejects Off", base: "https://gateway.example/v1", model: "fixture-model", effort: "off", rejection: responsesNoneRejected, want: []string{"none", ""}},
		{name: "second rejection stays final", base: "https://gateway.example/v1", model: "fixture-model", effort: "off", rejection: responsesNoneRejected, repeatRejection: true, want: []string{"none", ""}, wantError: true},
		{name: "explicit non-Off rejection", base: "https://gateway.example/v1", model: "fixture-model", effort: "high", rejection: strings.Replace(responsesNoneRejected, "'none'", "'high'", 1), want: []string{"high"}, wantError: true},
		{name: "other parameter error", base: "https://gateway.example/v1", model: "fixture-model", effort: "off", rejection: strings.Replace(responsesNoneRejected, "reasoning.effort", "text.format", 1), want: []string{"none"}, wantError: true},
		{name: "policy error", base: "https://gateway.example/v1", model: "fixture-model", effort: "off", rejection: strings.Replace(responsesNoneRejected, "unsupported_value", "reasoning_effort_above_ceiling", 1), want: []string{"none"}, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := NewWith(Config{API: "responses", BaseURL: tc.base, APIKey: "fixture-key", Model: tc.model, ReasoningEffort: tc.effort}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				var body struct {
					Reasoning *struct{ Effort string } `json:"reasoning"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				effort := ""
				if body.Reasoning != nil {
					effort = body.Reasoning.Effort
				}
				calls++
				if calls > len(tc.want) || effort != tc.want[calls-1] || (effort == "" && body.Reasoning != nil) {
					t.Errorf("call %d reasoning = %#v, want sequence %v", calls, body.Reasoning, tc.want)
				}
				rejection := tc.rejection
				if tc.model == "chat-latest" && strings.HasPrefix(tc.base, "https://api.openai.com/") && effort != "medium" {
					rejection = responsesNoneRejected
				}
				if rejection != "" && (body.Reasoning != nil || tc.repeatRejection) {
					return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(rejection)), Request: req}, nil
				}
				return okStreamResponse(req, "responses"), nil
			}))
			reply, err := client.Chat(t.Context(), shortRequest(tc.disable))
			if (err != nil) != tc.wantError || !tc.wantError && reply.Text != "ok" || calls != len(tc.want) {
				t.Errorf("reply = %+v, err = %v, calls = %d, want %d calls (error %v)", reply, err, calls, len(tc.want), tc.wantError)
			}
		})
	}
}

func TestResponsesStreamOffRejectionRetriesOnce(t *testing.T) {
	const sseRejectNone = "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"error":{"code":"invalid_request_error","message":"Unsupported value: 'none' is not supported with the 'fixture-model' model. Supported values are: 'low', 'medium', 'high', 'xhigh', and 'max'."}}}` + "\n\n"
	const sseRejectAfterText = "event: response.output_text.delta\n" +
		`data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n" + sseRejectNone
	const sseRejectCeiling = "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"error":{"code":"reasoning_effort_above_ceiling","param":"reasoning.effort","message":"Unsupported value: 'none' is not supported."}}}` + "\n\n"
	const sseRejectMediumOnly = "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"error":{"code":"unsupported_value","param":"reasoning.effort","message":"Unsupported value: 'none' is not supported with the 'fixture-model' model. Supported values are: 'medium'."}}}` + "\n\n"
	const sseRejectRateLimit = "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","message":"Unsupported value: 'none' is not supported with 'low'."}}}` + "\n\n"
	const http400OmittedParam = `{"error":{"code":"invalid_request_error","message":"Unsupported value: 'none' is not supported with the 'fixture-model' model. Supported values are: 'low', 'medium', 'high'."}}`

	for _, tc := range []struct {
		name            string
		status          int
		body            string
		repeatRejection bool
		wantEfforts     []string
		wantError       bool
	}{
		{name: "sse response.failed retries without reasoning", status: http.StatusOK, body: sseRejectNone, wantEfforts: []string{"none", ""}},
		{name: "sse param reasoning.effort medium-only retries without reasoning", status: http.StatusOK, body: sseRejectMediumOnly, wantEfforts: []string{"none", ""}},
		{name: "http 400 without param retries without reasoning", status: http.StatusBadRequest, body: http400OmittedParam, wantEfforts: []string{"none", ""}},
		{name: "second sse rejection stays final", status: http.StatusOK, body: sseRejectNone, repeatRejection: true, wantEfforts: []string{"none", ""}, wantError: true},
		{name: "sse failure after output delta never retries", status: http.StatusOK, body: sseRejectAfterText, wantEfforts: []string{"none"}, wantError: true},
		{name: "sse ceiling code never retries", status: http.StatusOK, body: sseRejectCeiling, wantEfforts: []string{"none"}, wantError: true},
		{name: "sse recognized limit code never retries", status: http.StatusOK, body: sseRejectRateLimit, wantEfforts: []string{"none"}, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			baseURL := "https://responses-stream-off.example/v1"
			apiKey := "fixture-key-" + tc.name
			t.Cleanup(func() {
				gates.Delete(modelGateID("responses", baseURL, apiKey, "fixture-model"))
				gates.Delete(credentialGateID("responses", baseURL, apiKey))
			})
			client := NewWith(Config{API: "responses", BaseURL: baseURL, APIKey: apiKey, Model: "fixture-model", ReasoningEffort: "medium"}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				var body struct {
					Reasoning *struct{ Effort string } `json:"reasoning"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				effort := ""
				if body.Reasoning != nil {
					effort = body.Reasoning.Effort
				}
				calls++
				if calls > len(tc.wantEfforts) || effort != tc.wantEfforts[calls-1] {
					t.Errorf("call %d effort = %q, want sequence %v", calls, effort, tc.wantEfforts)
				}
				if body.Reasoning != nil || tc.repeatRejection {
					h := make(http.Header)
					if tc.status == http.StatusOK {
						h.Set("Content-Type", "text/event-stream")
					}
					return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body)), Request: req}, nil
				}
				return okStreamResponse(req, "responses"), nil
			}))
			reply, err := client.Chat(t.Context(), shortRequest(true))
			if (err != nil) != tc.wantError || (!tc.wantError && reply.Text != "ok") || calls != len(tc.wantEfforts) {
				t.Errorf("reply = %+v, err = %v, calls = %d, want %d calls (wantError=%v)", reply, err, calls, len(tc.wantEfforts), tc.wantError)
			}
		})
	}
}
