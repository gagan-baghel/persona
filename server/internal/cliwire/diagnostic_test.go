package cliwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDiagnosticPrivacy(t *testing.T) {
	for _, raw := range []string{
		`{"code":123,"msg":"private body","error":{"type":"api","message":"token private"}}`,
		`{"error":{"code":"123","type":"validation","subtype":"invalid_argument","param":"--text","message":"private body"}}`,
	} {
		d := ParseDiagnostic([]byte(raw))
		if d == nil || d.Code != "123" {
			t.Fatalf("diagnosis = %+v", d)
		}
		b, _ := json.Marshal(d)
		if strings.Contains(string(b), "private") {
			t.Fatalf("leaked: %s", b)
		}
	}
	if d := ParseDiagnostic([]byte(`{"error":{"code":"private","type":"private","subtype":"private","param":"private"}}`)); d != nil {
		t.Fatalf("untrusted fields: %+v", d)
	}
}

func TestDiagnosticTypeValid(t *testing.T) {
	for _, typ := range []DiagnosticType{
		DiagnosticValidation, DiagnosticPermission, DiagnosticAuthentication, DiagnosticRateLimit, DiagnosticAPI,
	} {
		if !typ.Valid() {
			t.Errorf("allowlisted type %q is invalid", typ)
		}
	}
	for _, typ := range []DiagnosticType{"", "private", "VALIDATION"} {
		if typ.Valid() {
			t.Errorf("non-closed type %q is valid", typ)
		}
	}
}

func TestDiagnosticCodeBoundaries(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"1", "1"}, {"123456789012", "123456789012"}, {"", ""}, {"0", ""}, {"-1", ""}, {"1.5", ""}, {"1234567890123", ""}, {"private", ""}, {"１２３", ""},
	} {
		t.Run(tc.code, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"error": map[string]string{"type": "api", "code": tc.code}})
			d := ParseDiagnostic(raw)
			if d == nil || d.Code != tc.want {
				t.Fatalf("code %q: %+v, want %q", tc.code, d, tc.want)
			}
		})
	}
}
