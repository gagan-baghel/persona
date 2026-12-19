package ext

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestPreHandlerRouteAbsent(t *testing.T) {
	notFoundJSON := func(text string) []byte {
		return []byte(`{"error":` + jsonString(text) + `,"code":"not_found","retryable":false}`)
	}
	methodJSON := func(text string) []byte {
		return []byte(`{"error":` + jsonString(text) + `,"code":"method_not_allowed","retryable":false}`)
	}

	tests := []struct {
		name   string
		status int
		code   string
		msg    string
		body   []byte
		want   bool
	}{
		{name: "kernel gate 409 by code", status: http.StatusConflict, code: CodeTaskContractsUnavailable, body: []byte(`{"code":"tasks_contracts_unavailable"}`), want: true},
		{name: "kernel gate even without parsed code", status: http.StatusConflict, body: []byte(`{"code":"tasks_contracts_unavailable"}`), want: true},

		// 404 pre-handler shapes.
		{name: "404 non-JSON ServeMux text", status: http.StatusNotFound, body: []byte("404 page not found\n"), want: true},
		{name: "404 empty body", status: http.StatusNotFound, body: nil, want: true},
		{name: "404 empty JSON object", status: http.StatusNotFound, body: []byte(`{}`), want: true},
		{name: "404 bare English status text", status: http.StatusNotFound, code: "not_found", msg: "Not Found", body: notFoundJSON("Not Found"), want: true},
		{name: "404 en catalog text", status: http.StatusNotFound, code: "not_found", msg: "The requested resource was not found.", body: notFoundJSON("The requested resource was not found."), want: true},
		{name: "404 zh-Hans catalog text", status: http.StatusNotFound, code: "not_found", msg: "找不到请求的内容。", body: notFoundJSON("找不到请求的内容。"), want: true},
		{name: "404 ja catalog text", status: http.StatusNotFound, code: "not_found", msg: "要求された内容が見つかりません。", body: notFoundJSON("要求された内容が見つかりません。"), want: true},
		{name: "404 JSON array is not an object", status: http.StatusNotFound, body: []byte(`[]`), want: true},
		{name: "404 JSON null", status: http.StatusNotFound, body: []byte(`null`), want: true},

		// 404 business refusals must NOT look like absence.
		{name: "404 business task_not_found", status: http.StatusNotFound, code: "task_not_found", msg: "task does not exist", body: []byte(`{"code":"task_not_found","error":"task does not exist"}`), want: false},
		{name: "404 not_found code but custom sentence", status: http.StatusNotFound, code: "not_found", msg: "This to-do no longer exists", body: []byte(`{"code":"not_found","error":"This to-do no longer exists"}`), want: false},
		{name: "404 standard text but wrong code", status: http.StatusNotFound, code: "missing", msg: "Not Found", body: notFoundJSON("Not Found"), want: false},

		// 405 shapes.
		{name: "405 non-JSON", status: http.StatusMethodNotAllowed, body: []byte("Method Not Allowed\n"), want: true},
		{name: "405 bare English text", status: http.StatusMethodNotAllowed, code: "method_not_allowed", msg: "Method Not Allowed", body: methodJSON("Method Not Allowed"), want: true},
		{name: "405 en catalog text", status: http.StatusMethodNotAllowed, code: "method_not_allowed", msg: "This operation is not supported.", body: methodJSON("This operation is not supported."), want: true},
		{name: "405 zh-Hans text", status: http.StatusMethodNotAllowed, msg: "当前操作不受支持。", body: methodJSON("当前操作不受支持。"), want: true},
		{name: "405 ja text", status: http.StatusMethodNotAllowed, msg: "この操作はサポートされていません。", body: methodJSON("この操作はサポートされていません。"), want: true},
		{name: "405 JSON custom handler text", status: http.StatusMethodNotAllowed, code: "method_not_allowed", msg: "POST is not allowed on this resource", body: []byte(`{"code":"method_not_allowed","error":"POST is not allowed on this resource"}`), want: false},

		// 501 shapes.
		{name: "501 non-JSON", status: http.StatusNotImplemented, body: []byte("501 Not Implemented\n"), want: true},
		{name: "501 JSON explicit refusal", status: http.StatusNotImplemented, code: "not_implemented", msg: "feature disabled", body: []byte(`{"code":"not_implemented","error":"feature disabled"}`), want: false},

		// Other statuses never qualify.
		{name: "400", status: http.StatusBadRequest, code: "bad_request", msg: "bad", body: []byte(`{"code":"bad_request","error":"bad"}`), want: false},
		{name: "403", status: http.StatusForbidden, code: "forbidden", msg: "no", body: []byte(`{"code":"forbidden","error":"no"}`), want: false},
		{name: "500", status: http.StatusInternalServerError, code: "internal", msg: "boom", body: []byte(`{"code":"internal","error":"boom"}`), want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := PreHandlerRouteAbsent(tc.status, tc.code, tc.msg, tc.body); got != tc.want {
				t.Fatalf("PreHandlerRouteAbsent() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsPreHandlerRouteAbsentHTTPError(t *testing.T) {
	t.Run("hub http error route miss", func(t *testing.T) {
		err := &HubHTTPError{StatusCode: http.StatusNotFound, Code: "not_found", Message: "Not Found", Body: []byte(`{"error":"Not Found","code":"not_found"}`)}
		if !IsPreHandlerRouteAbsent(err) {
			t.Fatal("expected route absence")
		}
	})
	t.Run("wrapped hub http error", func(t *testing.T) {
		err := &HubHTTPError{StatusCode: http.StatusNotFound, Body: []byte("nope")}
		if !IsPreHandlerRouteAbsent(errors.Join(err, errors.New("wrap"))) {
			t.Fatal("expected errors.As to find HubHTTPError")
		}
	})
	t.Run("business 404", func(t *testing.T) {
		err := &HubHTTPError{StatusCode: http.StatusNotFound, Code: "task_not_found", Message: "gone", Body: []byte(`{"code":"task_not_found","error":"gone"}`)}
		if IsPreHandlerRouteAbsent(err) {
			t.Fatal("business 404 must not be route absence")
		}
	})
	t.Run("unrelated error", func(t *testing.T) {
		if IsPreHandlerRouteAbsent(errors.New("network down")) {
			t.Fatal("plain error must not be route absence")
		}
	})
}
