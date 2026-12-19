package ext

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
)

// CodeTaskContractsUnavailable is the Kernel/relay capability gate code that
// answers before the shared Task handler runs. It is a machine code, not copy.
const CodeTaskContractsUnavailable = "tasks_contracts_unavailable"

// The exact `error` strings the hub's route fallback writes for an unmatched
// route (server/internal/hub/errors.go -> apierr standard status text). The hub
// localizes the standard status text to the request language; the server ships
// en, zh-Hans and ja catalogs, and an unset/unknown language leaves the bare
// Go status text. They must match byte-for-byte so a pre-handler route absence
// is distinguishable from a handler business 404.
//
// These are protocol-matching data, not product copy.
var (
	standardNotFoundTexts = map[string]struct{}{
		"Not Found":                             {},
		"The requested resource was not found.": {},
		"找不到请求的内容。":                             {}, // i18n-ignore: exact server http-status.not_found (zh-Hans)
		"要求された内容が見つかりません。":                      {}, // i18n-ignore: exact server http-status.not_found (ja)
	}
	standardMethodNotAllowedTexts = map[string]struct{}{
		"Method Not Allowed":               {},
		"This operation is not supported.": {},
		"当前操作不受支持。":                        {}, // i18n-ignore: exact server http-status.method_not_allowed (zh-Hans)
		"この操作はサポートされていません。":                {}, // i18n-ignore: exact server http-status.method_not_allowed (ja)
	}
)

type errorBodyShape struct {
	fields  map[string]json.RawMessage
	code    string
	message string
	object  bool
}

// PreHandlerRouteAbsent reports whether an HTTP error proves the request never
// reached a business handler at the target route, i.e. the twin route is absent
// on this hub/manager. It is the strict Go port of the canonical web predicate
// web/src/lib/task-twin.ts isPreHandlerRouteAbsent and must stay byte-for-byte
// aligned with it. A bare status is never enough: a registered handler can
// answer the same status with a business code or its own sentence.
//
//   - the tasks_contracts_unavailable 409 capability gate answers before dispatch;
//   - a non-JSON or empty-object 404 is the net/http ServeMux/proxy fallback;
//   - a JSON 404 is absence only with code "not_found" and the exact localized
//     standard status sentence;
//   - a 405 is absence for a non-JSON body or the exact standard method text;
//   - a 501 is absence only for a non-JSON body.
func PreHandlerRouteAbsent(statusCode int, code, message string, body []byte) bool {
	shape := decodeErrorBodyShape(body)
	if code == "" {
		code = shape.code
	}
	if message == "" {
		message = shape.message
	}
	if code == CodeTaskContractsUnavailable {
		return true
	}
	switch statusCode {
	case http.StatusNotFound:
		if !shape.object || len(shape.fields) == 0 {
			return true
		}
		return code == "not_found" && isStandardText(message, standardNotFoundTexts)
	case http.StatusMethodNotAllowed:
		if !shape.object {
			return true
		}
		return isStandardText(message, standardMethodNotAllowedTexts)
	case http.StatusNotImplemented:
		return !shape.object
	default:
		return false
	}
}

// IsPreHandlerRouteAbsent is the errors.As convenience for *HubHTTPError returned
// by this SDK's client. Callers using another HTTP client can call
// PreHandlerRouteAbsent directly with its status, code, message and raw body.
func IsPreHandlerRouteAbsent(err error) bool {
	var httpErr *HubHTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	return PreHandlerRouteAbsent(httpErr.StatusCode, httpErr.Code, httpErr.Message, httpErr.Body)
}

func isStandardText(text string, set map[string]struct{}) bool {
	_, ok := set[text]
	return ok
}

// decodeErrorBodyShape mirrors the web response parser: only a non-empty JSON
// object counts as a JSON error body; arrays, scalars and null do not.
func decodeErrorBodyShape(body []byte) errorBodyShape {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return errorBodyShape{}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
		return errorBodyShape{}
	}
	shape := errorBodyShape{fields: fields, object: true}
	shape.code = rawString(fields["code"])
	if msg := rawString(fields["error"]); msg != "" {
		shape.message = msg
	} else {
		shape.message = rawString(fields["message"])
	}
	return shape
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}
