package cliwire

import "encoding/json"

// DiagnosticType is the closed set of source error categories safe for clients.
type DiagnosticType string

const (
	DiagnosticValidation     DiagnosticType = "validation"
	DiagnosticPermission     DiagnosticType = "permission"
	DiagnosticAuthentication DiagnosticType = "authentication"
	DiagnosticRateLimit      DiagnosticType = "rate_limit"
	DiagnosticAPI            DiagnosticType = "api"
)

// Valid reports whether the source category is one of the allowlisted values.
func (t DiagnosticType) Valid() bool {
	switch t {
	case DiagnosticValidation, DiagnosticPermission, DiagnosticAuthentication, DiagnosticRateLimit, DiagnosticAPI:
		return true
	default:
		return false
	}
}

// Diagnostic holds allowlisted metadata, never free-form CLI output.
type Diagnostic struct {
	Code    string         `json:"code,omitempty"`
	Type    DiagnosticType `json:"type,omitempty"`
	Subtype string         `json:"subtype,omitempty"`
	Param   string         `json:"param,omitempty"`
	Reason  string         `json:"reason"`
}

// ParseDiagnostic extracts safe fields from structured failures.
func ParseDiagnostic(streams ...[]byte) *Diagnostic {
	for _, raw := range streams {
		var env struct {
			Code  json.RawMessage `json:"code"`
			Error struct {
				Code    json.RawMessage `json:"code"`
				Type    string          `json:"type"`
				Subtype string          `json:"subtype"`
				Param   string          `json:"param"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		d := &Diagnostic{}
		for _, code := range []json.RawMessage{env.Error.Code, env.Code} {
			var v string
			if json.Unmarshal(code, &v) != nil {
				v = string(code)
			}
			valid := len(v) >= 1 && len(v) <= 12 && v != "0"
			for _, digit := range v {
				if digit < '0' || digit > '9' {
					valid = false
					break
				}
			}
			if valid {
				d.Code = v
				break
			}
		}
		typ := DiagnosticType(env.Error.Type)
		if typ.Valid() {
			d.Type = typ
		}
		switch env.Error.Subtype {
		case "invalid_argument", "missing_scope", "permission_denied", "forbidden", "rate_limited", "too_many_requests", "token_expired", "not_logged_in", "unauthorized":
			d.Subtype = env.Error.Subtype
		}
		switch env.Error.Param {
		case "--text", "--message-id", "--chat-id":
			d.Param = env.Error.Param
		}
		// English protocol explanation; the UI localizes ReasonKey at its boundary.
		d.Reason = "The source application refused the request."
		if d.Type == "validation" {
			d.Reason = "The source application rejected the request before sending."
		}
		if d.Type == "validation" && d.Param == "--text" {
			d.Reason = "The source application rejected the reply text before sending."
		}
		if d.Code != "" || d.Type != "" || d.Subtype != "" {
			return d
		}
	}
	return nil
}

// ReasonKey names the fixed, localized explanation for this safe metadata.
func (d *Diagnostic) ReasonKey() string {
	if d.Type == "validation" && d.Param == "--text" {
		return "inbox-errors.source_text_invalid"
	}
	if d.Type == "validation" {
		return "inbox-errors.source_validation"
	}
	return "inbox-errors.source_refused"
}
