package ai

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// KnownConnectionEfforts returns exact effort lists for models whose provider and API are known. A relay with
// the same model ID has its own capabilities. The settings page uses this same list as requests and probes.
func KnownConnectionEfforts(base, api string) map[string][]string {
	path := "responses"
	switch api {
	case "chat":
		path = "chat/completions"
	case "responses":
	default:
		return nil
	}
	u, err := url.Parse(apiEndpoint(base, path))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Hostname(), "api.openai.com") ||
		(u.Port() != "" && u.Port() != "443") || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Path != "/v1/"+path {
		return nil
	}
	return map[string][]string{"chat-latest": {"medium"}}
}

// ConnectionReasoningEffort leaves an unsupported saved effort to the provider default. Unknown models keep the
// request as configured so a compatible provider can apply it.
func ConnectionReasoningEffort(base, api, model, effort string) string {
	if supported := KnownConnectionEfforts(base, api)[model]; len(supported) > 0 {
		effort = strings.ToLower(strings.TrimSpace(effort))
		if !slices.Contains(supported, effort) {
			return ""
		}
	}
	return effort
}

// ResponsesRejectsOff checks an explicit Responses parameter error. Omitting a rejected Off is safe before a
// stream begins. Other values, unrelated parameter errors and provider policy errors keep their original result.
func ResponsesRejectsOff(raw []byte, effort string) bool {
	if !ChatNoThinking(effort) || HasRecognizedErrorCode(raw) {
		return false
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Param   string `json:"param"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return false
	}
	problem := envelope.Error
	return responsesOffRejectionDetail(problem.Code, problem.Param, problem.Message)
}

// responsesStreamRejectsOff checks a pre-text Responses SSE error/response.failed payload rejecting
// reasoning.effort="none" so callers can retry once without the reasoning parameter.
func responsesStreamRejectsOff(code, param, message, effort string) bool {
	if !ChatNoThinking(effort) || isRecognizedErrorCode(code) {
		return false
	}
	return responsesOffRejectionDetail(code, param, message)
}

func responsesOffRejectionDetail(code, param, message string) bool {
	msg := strings.ToLower(strings.TrimSpace(message))
	if msg == "" || strings.Contains(msg, "ceiling") {
		return false
	}
	c := strings.ToLower(strings.TrimSpace(code))
	if chatReasoningCeilingCode(c) {
		return false
	}
	p := strings.ToLower(strings.TrimSpace(param))
	if p == "reasoning.effort" {
		return (c == "unsupported_value" || c == "invalid_value" || c == "invalid_request_error") && strings.Contains(msg, "none")
	}
	if p != "" {
		return false
	}
	// Relays and SSE response.failed events often omit param ("reasoning.effort") and send a generic error code.
	// Require an explicit unsupported-value rejection naming "none" alongside supported reasoning tiers or reasoning.
	mentionsNone := strings.Contains(msg, "'none'") || strings.Contains(msg, `"none"`)
	mentionsReasoning := strings.Contains(msg, "reasoning") ||
		strings.Contains(msg, "'low'") || strings.Contains(msg, `"low"`) ||
		strings.Contains(msg, "'medium'") || strings.Contains(msg, `"medium"`)
	return mentionsNone && mentionsReasoning &&
		(strings.Contains(msg, "unsupported value") || strings.Contains(msg, "invalid value") || c == "unsupported_value" || c == "invalid_value") &&
		strings.Contains(msg, "not supported")
}
