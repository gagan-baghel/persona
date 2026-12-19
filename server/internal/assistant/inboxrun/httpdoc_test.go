package inboxrun

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

type docKV struct{ cfg, audit string }

func (k docKV) Setting(_ context.Context, key string, out any) (bool, error) {
	switch key {
	case ConfigKey:
		if k.cfg == "" {
			return false, nil
		}
		*out.(*json.RawMessage) = json.RawMessage(k.cfg)
		return true, nil
	case AuditKey:
		if k.audit == "" {
			return false, nil
		}
		*out.(*AuditLog) = AuditLog{Entries: []AuditEntry{{ID: "a1", Kind: "script_run", OK: true}}}
		return true, nil
	}
	return false, nil
}

func (docKV) PutSetting(context.Context, string, any) error { return nil }

type docCards struct {
	id     string
	status string
	answer *proto.Resolution
	got    json.RawMessage
}

func (c *docCards) CreateAutomationCard(_ context.Context, p json.RawMessage) (string, error) {
	c.got = p
	return c.id, nil
}
func (c *docCards) AutomationCardOutcome(_ context.Context, _ string) (string, *proto.Resolution, error) {
	return c.status, c.answer, nil
}

func validDoc(t *testing.T) string {
	t.Helper()
	raw := `{"enabled":false,"sources":[{"id":"s1","name":"S","enabled":true,"command":"/usr/bin/poll",
"interval_seconds":300,"timeout_seconds":30,"format":"jsonl","tier":"action"}],
"scripts":[{"id":"sc1","name":"Script","enabled":true,"path":"/home/o/scripts/run.py","timeout_seconds":30}],
"rules":[{"id":"r1","source":"command","tag":"repo","value":"o/r","script_id":"sc1"}]}`
	if _, err := DecodeSubmit([]byte(`{"config":` + raw + `}`)); err != nil {
		t.Fatalf("fixture must validate: %v", err)
	}
	return raw
}

func TestDecodeSubmitAcceptsWrappedAndBare(t *testing.T) {
	raw := validDoc(t)
	if _, err := DecodeSubmit([]byte(`{"config":` + raw + `}`)); err != nil {
		t.Fatalf("wrapped: %v", err)
	}
	if _, err := DecodeSubmit([]byte(raw)); err != nil {
		t.Fatalf("bare: %v", err)
	}
	if _, err := DecodeSubmit([]byte(`{"config":{"sources":[{"command":"relative/poll"}]}}`)); err == nil {
		t.Fatal("relative path must be rejected")
	}
}

func TestSameConfigNormalizesEquivalentDocuments(t *testing.T) {
	raw := validDoc(t)
	a, err := DecodeSubmit([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	b, err := DecodeSubmit([]byte(`{"enabled":false,"sources":[{"id":"s1","name":"S","enabled":true,"command":"/usr/bin/poll",
"interval_seconds":300,"timeout_seconds":30,"format":"jsonl","tier":"action"}],"scripts":[{"id":"sc1","name":"Script",
"enabled":true,"path":"/home/o/scripts/run.py","timeout_seconds":30}],"rules":[{"id":"r1","source":"command","tag":"repo",
"value":"o/r","script_id":"sc1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !SameConfig(a, b) {
		t.Fatal("documents differing only by normalization/defaults must compare equal")
	}
}

func TestStatusFromOutcomeMapping(t *testing.T) {
	allow := true
	deny := false
	cases := []struct {
		status string
		allow  *bool
		want   string
	}{
		{"resolved", &allow, "approved"},
		{"resolved", &deny, "declined"},
		{"pending", nil, "pending"},
		{"failed", nil, "failed"},
		{"", nil, ""},
		{"weird", nil, "declined"},
	}
	for _, tc := range cases {
		if got := StatusFromOutcome(tc.status, tc.allow); got != tc.want {
			t.Fatalf("%s/%v = %q, want %q", tc.status, tc.allow, got, tc.want)
		}
	}
}

func TestHTTPGetReturnsConfigAndAuditArray(t *testing.T) {
	h := NewHTTP(docKV{cfg: validDoc(t), audit: "set"}, nil)
	rec := httptest.NewRecorder()
	h.Get(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/inbox-automation", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var doc Document
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Config.Sources) != 1 || len(doc.Audit) != 1 || doc.Audit[0].ID != "a1" {
		t.Fatalf("unexpected document: %+v audit=%+v", doc.Config, doc.Audit)
	}
}

func TestHTTPPostValidatesAndOpensCard(t *testing.T) {
	cards := &docCards{id: CardPrefix + "abc"}
	h := NewHTTP(docKV{}, cards)
	body := strings.NewReader(`{"config":` + validDoc(t) + `}`)
	rec := httptest.NewRecorder()
	h.Post(rec, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/inbox-automation", body))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var receipt map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil || receipt["approval_id"] != cards.id || receipt["status"] != "pending" {
		t.Fatalf("bad receipt %s err=%v", rec.Body.String(), err)
	}
	var proposed Config
	if err := json.Unmarshal(cards.got, &proposed); err != nil || len(proposed.Rules) != 1 {
		t.Fatalf("card proposal missing config: %s err=%v", cards.got, err)
	}
}

func TestHTTPPostInvalidDocumentIs400AndNoCard(t *testing.T) {
	cards := &docCards{}
	h := NewHTTP(docKV{}, cards)
	rec := httptest.NewRecorder()
	h.Post(rec, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/inbox-automation",
		strings.NewReader(`{"config":{"sources":[{"command":"not/absolute"}]}}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d want 400 body=%s", rec.Code, rec.Body.String())
	}
	if cards.got != nil {
		t.Fatal("no card must be created for invalid config")
	}
}

func TestHTTPPostUnchangedReturnsUnchanged(t *testing.T) {
	cards := &docCards{}
	h := NewHTTP(docKV{cfg: validDoc(t)}, cards)
	rec := httptest.NewRecorder()
	h.Post(rec, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/inbox-automation",
		strings.NewReader(`{"config":`+validDoc(t)+`}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unchanged"`) {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if cards.got != nil {
		t.Fatal("unchanged document must not open a card")
	}
}

func TestHTTPApprovalStatusPrefixGuarded(t *testing.T) {
	allow := true
	cards := &docCards{status: "resolved", answer: &proto.Resolution{Allow: &allow}}
	h := NewHTTP(docKV{}, cards)
	rec := httptest.NewRecorder()
	h.Get(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/inbox-automation?approval="+CardPrefix+"x", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"approved"`) {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec2 := httptest.NewRecorder()
	h.Get(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/inbox-automation?approval=ix_outbound_settings_old", nil))
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("foreign card prefix must 404, got %d", rec2.Code)
	}
}

func ptrBool(v bool) *bool { return &v }
