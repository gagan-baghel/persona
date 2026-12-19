package assistantwire

import (
	"net/http"
	"testing"
)

func TestValidateSessionStartOrigin(t *testing.T) {
	if origin, ref, status, err := ValidateSessionStartOrigin(false, "", "", "", false); err != nil || origin != "" || ref != "" || status != 0 {
		t.Fatalf("non-extension empty: got (%q, %q, %d, %v)", origin, ref, status, err)
	}
	if _, _, status, err := ValidateSessionStartOrigin(false, "", "lark_agent", "", false); err == nil || status != http.StatusForbidden {
		t.Fatalf("non-extension spoof: got (%d, %v), want 403", status, err)
	}
	if _, _, status, err := ValidateSessionStartOrigin(true, "   ", "lark_agent", "", false); err == nil || status != http.StatusForbidden {
		t.Fatalf("empty extension identity: got (%d, %v), want 403", status, err)
	}
	if _, _, status, err := ValidateSessionStartOrigin(true, "", "", "", false); err == nil || status != http.StatusForbidden {
		t.Fatalf("missing extension identity: got (%d, %v), want 403", status, err)
	}
	if _, _, status, err := ValidateSessionStartOrigin(true, "chat-bridge", "lark_agent", "", true); err == nil || status != http.StatusBadRequest {
		t.Fatalf("extension resume with origin: got (%d, %v), want 400", status, err)
	}
	if origin, ref, status, err := ValidateSessionStartOrigin(true, "chat-bridge", "", "", true); err != nil || origin != "" || ref != "" || status != 0 {
		t.Fatalf("extension resume without origin: got (%q, %q, %d, %v)", origin, ref, status, err)
	}
	for _, bad := range []string{"task", "user", "inbox", "subagent", "custom"} {
		if _, _, status, err := ValidateSessionStartOrigin(true, "chat-bridge", bad, "", false); err == nil || status != http.StatusBadRequest {
			t.Fatalf("bad origin %q: got (%d, %v), want 400", bad, status, err)
		}
	}
	for _, tc := range []struct {
		ext, req, purpose string
		wantOrigin        string
		wantRef           string
	}{
		{"chat-bridge", "", "", "extension", "chat-bridge"},
		{"chat-bridge", "", "lark.agent", "lark_agent", "chat-bridge"},
		{"chat-bridge", "lark_agent", "", "lark_agent", "chat-bridge"},
		{"chat-bridge", "extension", "lark.agent", "extension", "chat-bridge"},
		{"chat-bridge", " channel ", "", "channel", "chat-bridge"},
	} {
		origin, ref, status, err := ValidateSessionStartOrigin(true, tc.ext, tc.req, tc.purpose, false)
		if err != nil || status != 0 || origin != tc.wantOrigin || ref != tc.wantRef {
			t.Fatalf("case %+v: got (%q, %q, %d, %v), want (%q, %q, 0, nil)", tc, origin, ref, status, err, tc.wantOrigin, tc.wantRef)
		}
	}
}

func TestNormalizeSubagentStartValidatesParentFallback(t *testing.T) {
	isSub := true
	ps, pm, orig := "", "", ""
	if _, status, err := NormalizeSubagentStart(true, false, &isSub, &ps, &pm, &orig, "session:m1\u00a0bad/s1\n"); err == nil || status != http.StatusBadRequest {
		t.Fatalf("malformed parent fallback = (%d, %v), want 400", status, err)
	}
	isSub = true
	ps, pm, orig = "", "", ""
	if has, status, err := NormalizeSubagentStart(true, false, &isSub, &ps, &pm, &orig, " session:m1/s1 "); err != nil || !has || status != 0 || pm != "m1" || ps != "s1" {
		t.Fatalf("valid parent fallback = (%v, %d, %v, pm=%q, ps=%q)", has, status, err, pm, ps)
	}
}
