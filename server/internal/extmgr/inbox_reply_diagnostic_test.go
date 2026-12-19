package extmgr

import (
	"encoding/json"
	"github.com/nwverse/persona/server/internal/cliwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"strings"
	"testing"
	"time"
)

func TestInboxReplySafeDiagnostic(t *testing.T) {
	h := &Manager{opts: Options{Logf: func(string, ...any) {}}}
	err := h.inboxSendFailure("", "", "", &cliwire.Error{Kind: cliwire.KindOther, Diagnostic: &cliwire.Diagnostic{Code: "230001", Type: "validation", Subtype: "invalid_argument", Param: "--text", Reason: "private body token"}})
	re, ok := err.(*rpc.Error)
	if !ok {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(re)
	if strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "230001") || !strings.Contains(string(raw), "source_error") || re.Message != "The source application rejected the reply text before sending." {
		t.Fatalf("unsafe or missing diagnosis: %s", raw)
	}
}

func TestInboxReplyDiagnosticKeepsRateLimit(t *testing.T) {
	h := &Manager{opts: Options{Logf: func(string, ...any) {}}}
	err := h.inboxSendFailure("", "", "", &cliwire.Error{Kind: cliwire.KindRateLimited, RetryAfter: 3 * time.Second, Diagnostic: &cliwire.Diagnostic{Code: "123", Type: "rate_limit"}}).(*rpc.Error)
	var data struct {
		RetryAfter  int                 `json:"retry_after"`
		SourceError *cliwire.Diagnostic `json:"source_error"`
	}
	if json.Unmarshal(err.Data, &data) != nil || data.RetryAfter != 3 || data.SourceError == nil || err.Message == data.SourceError.Reason {
		t.Fatalf("rate limit changed: %+v", err)
	}
}
