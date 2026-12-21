package outboundcomposeadapt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

type deadlineCaptureProvider struct {
	id         string
	mu         sync.Mutex
	lastReq    outboundhookwire.PrepareRequest
	lastRemain time.Duration
	res        outboundhookwire.PrepareResult
}

func (p *deadlineCaptureProvider) ID() string { return p.id }

func (p *deadlineCaptureProvider) Prepare(ctx context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	var rem time.Duration
	if dl, ok := ctx.Deadline(); ok {
		rem = time.Until(dl)
	}
	p.mu.Lock()
	p.lastReq = req
	p.lastRemain = rem
	res := p.res
	p.mu.Unlock()
	return res, nil
}

func (p *deadlineCaptureProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error {
	return nil
}

type docBriefCaptureHost struct {
	*docBriefStubHost
	mu    sync.Mutex
	lines []string
}

func (h *docBriefCaptureHost) Logf(format string, args ...any) {
	h.mu.Lock()
	h.lines = append(h.lines, fmt.Sprintf(format, args...))
	h.mu.Unlock()
}

func TestRecordNodeDocWriteDocRefAndCommentSeparation(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	now := t0
	sh := newStubHost(t)
	sh.telemetryDir = t.TempDir()
	host := &docBriefCaptureHost{docBriefStubHost: &docBriefStubHost{stubHost: sh, docBriefMode: outboundcompose.ModeEnforce}}
	comp := New(host, WithClock(func() time.Time { return now }))

	// 1. POST /open-apis/docx/v1/documents with DocRef records newly created doc.
	createParams := json.RawMessage(`{"command":"ex","method":"POST","path":"/open-apis/docx/v1/documents","doc_ref":"doxcnCreated101"}`)
	if !comp.RecordNodeDocWrite(createParams) {
		t.Fatal("expected POST /open-apis/docx/v1/documents with doc_ref to be recorded")
	}
	rec, ok := comp.DocWriteLedger().Lookup("https://team.feishu.cn/docx/doxcnCreated101", "", visiblewrite.PrivacyExternalShared)
	if !ok || !rec.LastWrittenAt().Equal(t0) {
		t.Fatalf("created doc lookup = (%v, %+v), want t0", ok, rec)
	}

	// 2. POST /documents/edit/table with URL DocRef records body write.
	t1 := t0.Add(2 * time.Hour)
	now = t1
	editParams := json.RawMessage(`{"command":"ex","method":"POST","path":"/documents/edit/table","doc_ref":"https://team.feishu.cn/docx/doxcnEdited102"}`)
	if !comp.RecordNodeDocWrite(editParams) {
		t.Fatal("expected POST /documents/edit/table with doc_ref to be recorded")
	}
	if _, ok := comp.DocWriteLedger().Lookup("feishu:docx/doxcnEdited102", "", visiblewrite.PrivacyExternalShared); !ok {
		t.Fatal("edited table doc not found in DocWriteLedger")
	}

	// 3. POST /docs/+create from observe-only lark-cli records with DocRef URL or token.
	cliParams := json.RawMessage(`{"command":"lark-cli","method":"POST","path":"/docs/+create","doc_ref":"https://team.feishu.cn/docx/doxcnCli103"}`)
	if !comp.RecordNodeDocWrite(cliParams) {
		t.Fatal("expected POST /docs/+create with doc_ref to be recorded")
	}
	if _, ok := comp.DocWriteLedger().Lookup("feishu:docx/doxcnCli103", "", visiblewrite.PrivacyExternalShared); !ok {
		t.Fatal("cli created doc not found in DocWriteLedger")
	}

	// 4. Comments MUST NOT update DocWriteLedger last_written_at (prevents resetting 7-day staleness).
	now = t0.Add(10 * 24 * time.Hour)
	for _, raw := range []string{
		`{"command":"ex","method":"POST","path":"/documents/comments","doc_ref":"https://team.feishu.cn/docx/doxcnCreated101"}`,
		`{"command":"ex","method":"POST","path":"/documents/comments/123/replies","doc_ref":"doxcnCreated101"}`,
		`{"command":"ex","method":"POST","path":"/open-apis/docx/v1/documents/doxcnCreated101/comments"}`,
	} {
		if comp.RecordNodeDocWrite(json.RawMessage(raw)) {
			t.Fatalf("comment route must NOT record into DocWriteLedger: %s", raw)
		}
	}
	recAfter, ok := comp.DocWriteLedger().Lookup("https://team.feishu.cn/docx/doxcnCreated101", "", visiblewrite.PrivacyExternalShared)
	if !ok || !recAfter.LastWrittenAt().Equal(t0) {
		t.Fatalf("comment falsely updated last_written_at: got %v, want %v", recAfter.LastWrittenAt(), t0)
	}
	host.mu.Lock()
	joined := strings.Join(host.lines, "\n")
	host.mu.Unlock()
	if !strings.Contains(joined, "doc_comment_observed") {
		t.Fatalf("expected anonymous doc_comment_observed log, got %q", joined)
	}
	if strings.Contains(joined, "doxcnCreated101") || strings.Contains(joined, "comments/123") {
		t.Fatalf("comment log leaked raw reference: %q", joined)
	}

	// 5. Canonical feishu:wiki/ and feishu:docs/ refs from file_token preserve their kind and match URLs.
	for _, tc := range []struct {
		ref string
		url string
	}{
		{"feishu:wiki/wikcnFile08", "https://team.feishu.cn/wiki/wikcnFile08"},
		{"feishu:docs/doccnFile08", "https://team.feishu.cn/docs/doccnFile08"},
	} {
		raw := json.RawMessage(`{"command":"ex","method":"POST","path":"/documents/edit","doc_ref":"` + tc.ref + `"}`)
		if !comp.RecordNodeDocWrite(raw) {
			t.Fatalf("expected %s to be recorded", tc.ref)
		}
		if _, ok := comp.DocWriteLedger().Lookup(tc.url, "", visiblewrite.PrivacyExternalShared); !ok {
			t.Fatalf("expected lookup %s to match %s", tc.url, tc.ref)
		}
	}

	// 6. Traversal, fragment, double-slash, control chars, C1 control in DocRef, and reserved endpoints are rejected.
	for _, raw := range []string{
		`{"command":"lark-cli","method":"POST","path":"/docs/../conversations/c1/messages","doc_ref":"doxcn1"}`,
		`{"command":"lark-cli","method":"POST","path":"/documents/edit/../../im","doc_ref":"doxcn1"}`,
		`{"command":"lark-cli","method":"POST","path":"/open-apis/docx/v1/documents/doxcn1/../../im"}`,
		`{"command":"lark-cli","method":"POST","path":"/docs/%2e%2e/im","doc_ref":"doxcn1"}`,
		`{"command":"lark-cli","method":"POST","path":"/docs/%2e%2e%2fim","doc_ref":"doxcn1"}`,
		`{"command":"lark-cli","method":"POST","path":"/docs/doxcn1#frag"}`,
		`{"command":"lark-cli","method":"POST","path":"/docs//doxcn1"}`,
		`{"command":"lark-cli","method":"POST","path":"/docs/doxcn1\n"}`,
		`{"command":"lark-cli","method":"POST","path":"/open-apis/doc/v1/share","doc_ref":"doccnShare"}`,
		`{"command":"lark-cli","method":"POST","path":"/open-apis/doc/v1/search","doc_ref":"doccnSearch"}`,
		`{"command":"lark-cli","method":"POST","path":"/open-apis/doc/v1/convert","doc_ref":"doccnConv"}`,
		`{"command":"ex","method":"POST","path":"/documents/export","doc_ref":"doxcnExp"}`,
		`{"command":"ex","method":"POST","path":"/documents/permissions","doc_ref":"doxcnPerm"}`,
		`{"command":"ex","method":"POST","path":"/documents/download","doc_ref":"doxcnDl"}`,
		`{"command":"ex","method":"POST","path":"/documents/edit","doc_ref":"doxcn\u0085c1"}`,
	} {
		if comp.RecordNodeDocWrite(json.RawMessage(raw)) {
			t.Fatalf("payload must be rejected: %s", raw)
		}
	}
	// Pattern 2 /open-apis/doc/v1/create with DocRef and /open-apis/doc/v1 with DocRef still record.
	for _, p := range []string{"/open-apis/doc/v1/create", "/open-apis/doc/v1", "/open-apis/doc/v1/documents"} {
		if !comp.RecordNodeDocWrite(json.RawMessage(`{"command":"lark-cli","method":"POST","path":"` + p + `","doc_ref":"doccnCreateOk"}`)) {
			t.Fatalf("expected %s with doc_ref to record", p)
		}
	}
}

func TestDocBriefAudienceRegisterAndTimeout(t *testing.T) {
	// Default register is RegisterExecutive.
	defReq := NewDocBriefRequest("m", "s", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, adaptProposalBody)
	if defReq.AudienceRegister() != visiblewrite.RegisterExecutive {
		t.Fatalf("default register = %s, want executive", defReq.AudienceRegister())
	}
	var zeroReq DocBriefRequest
	if zeroReq.AudienceRegister() != visiblewrite.RegisterExecutive {
		t.Fatalf("zero-value register = %s, want executive", zeroReq.AudienceRegister())
	}

	// Hook route forwards AudienceRegister via hookEnforceAudience, keeps validator on RegisterExecutive
	// (accepting a brief omitting source ASCII symbols like SyncWorker_v2), and passes 30s timeout (not 4s).
	bodyWithSymbols := adaptProposalBody + "\r\n## Internal Notes\r\nRefer to `SyncWorker_v2` and `ReconcileShardLoop` in details.\r\n"
	prov := &deadlineCaptureProvider{
		id:  "proposal-brief",
		res: hookTextResult(outboundcompose.DocBriefMarker + "\n" + adaptValidBrief + "\n\n---\n\n" + bodyWithSymbols),
	}
	src := &hookShadowSource{}
	src.set(prov)
	sh := newStubHost(t)
	host := &docBriefStubHost{stubHost: sh, docBriefMode: outboundcompose.ModeEnforce}
	comp := New(host, WithHookProviders(src))

	engReq := NewDocBriefRequest(
		"m", "s", visiblewrite.PurposeProposalReview, outboundcompose.DocOpNew, bodyWithSymbols,
		WithDocBriefAudienceRegister(visiblewrite.RegisterEngineer),
		WithDocBriefAsk("确认灰度方案"),
	)
	res := comp.RunProposalDecisionBrief(context.Background(), engReq)
	if !res.Inserted() {
		t.Fatalf("engineer-register brief omitting source ASCII symbols should still pass executive validator: kind=%s codes=%v",
			res.Outcome().Kind(), res.Outcome().GuardCodes())
	}
	prov.mu.Lock()
	gotAud := prov.lastReq.Audience
	gotRemain := prov.lastRemain
	prov.mu.Unlock()
	if gotAud != outboundhookwire.AudienceEngineer {
		t.Fatalf("wire audience = %q, want engineer", gotAud)
	}
	if gotRemain < 20*time.Second || gotRemain > 31*time.Second {
		t.Fatalf("doc enforce timeout remaining = %s, want ~30s (not clamped to 4s)", gotRemain)
	}

	// IM EnforcePrepare remains clamped to 4s.
	_ = comp.hook.EnforcePrepare(context.Background(), outboundhookwire.PrepareRequest{
		Surface: outboundhookwire.SurfaceMessage,
		Text:    "hello",
	})
	prov.mu.Lock()
	imRemain := prov.lastRemain
	prov.mu.Unlock()
	if imRemain <= 0 || imRemain > 5*time.Second {
		t.Fatalf("IM enforce timeout remaining = %s, want <= 5s", imRemain)
	}
}

func TestHandleDocBriefPrepareHTTPContract(t *testing.T) {
	kbDir := t.TempDir()
	sh := newStubHost(t)
	sh.telemetryDir = kbDir
	host := &docBriefStubHost{stubHost: sh, docBriefMode: outboundcompose.ModeOff}

	var calls atomic.Int32
	var lastAud outboundhookwire.Audience
	var mu sync.Mutex
	prov := &deadlineCaptureProvider{
		id:  "proposal-brief",
		res: hookTextResult(adaptValidBrief),
	}
	src := &hookShadowSource{}
	src.set(&hookFuncProvider{
		id: "proposal-brief",
		fn: func(ctx context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
			calls.Add(1)
			mu.Lock()
			lastAud = req.Audience
			mu.Unlock()
			return prov.Prepare(ctx, req)
		},
	})
	comp := New(host, WithHookProviders(src))

	var registeredPattern string
	var handler http.HandlerFunc
	RegisterDocBriefRoute(func(pattern string, fn http.HandlerFunc) {
		registeredPattern = pattern
		handler = fn
	}, func() *Component { return comp })
	if registeredPattern != assistantwire.RouteOutboundDocBrief {
		t.Fatalf("registered pattern = %q, want %q", registeredPattern, assistantwire.RouteOutboundDocBrief)
	}

	rawBody := adaptProposalBody
	sumBytes := sha256.Sum256([]byte(rawBody))
	wantRawSHA := hex.EncodeToString(sumBytes[:])

	doPost := func(payload string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/outbound/doc-brief", strings.NewReader(payload))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	bodyJSON, _ := json.Marshal(map[string]any{
		"title":             "Settlement Plan",
		"raw_body":          rawBody,
		"purpose":           "proposal_review",
		"operation":         "new",
		"audience_register": "executive",
		"doc_key":           "https://team.feishu.cn/docx/doxcnHttp01",
		"chat_title":        "Arch",
		"ask":               "确认七天双写灰度方案",
	})

	// 1. mode=off: byte-identical raw_body, same sha256, applied=false, 0 LLM calls, 0 disk writes.
	recOff := doPost(string(bodyJSON), nil)
	if recOff.Code != http.StatusOK {
		t.Fatalf("mode=off status=%d body=%s", recOff.Code, recOff.Body.String())
	}
	var respOff docBriefHTTPResponse
	if err := json.Unmarshal(recOff.Body.Bytes(), &respOff); err != nil {
		t.Fatal(err)
	}
	if respOff.Applied || respOff.Mode != "off" || respOff.FinalDoc != rawBody ||
		respOff.RawBodySHA256 != wantRawSHA || respOff.FinalDocSHA256 != wantRawSHA ||
		respOff.AudienceRegister != "executive" || calls.Load() != 0 {
		t.Fatalf("mode=off mismatch: %+v calls=%d", respOff, calls.Load())
	}
	if entries, err := os.ReadDir(kbDir); err != nil || len(entries) != 0 {
		t.Fatalf("mode=off must perform zero disk writes, got entries=%v err=%v", entries, err)
	}

	// 2. mode=shadow: runs provider, returns raw_body byte-identical, applied=false, mode=shadow.
	host.docBriefMode = outboundcompose.ModeShadow
	recShadow := doPost(string(bodyJSON), nil)
	if recShadow.Code != http.StatusOK {
		t.Fatalf("mode=shadow status=%d body=%s", recShadow.Code, recShadow.Body.String())
	}
	var respShadow docBriefHTTPResponse
	if err := json.Unmarshal(recShadow.Body.Bytes(), &respShadow); err != nil {
		t.Fatal(err)
	}
	if respShadow.Applied || respShadow.Mode != "shadow" || respShadow.FinalDoc != rawBody ||
		respShadow.RawBodySHA256 != wantRawSHA || respShadow.FinalDocSHA256 != wantRawSHA || calls.Load() != 1 {
		t.Fatalf("mode=shadow mismatch: %+v calls=%d", respShadow, calls.Load())
	}

	// 3. mode=enforce with audience_register=engineer: prepends brief above byte-identical raw_body suffix.
	host.docBriefMode = outboundcompose.ModeEnforce
	engPayload := strings.Replace(string(bodyJSON), `"executive"`, `"engineer"`, 1)
	recEnf := doPost(engPayload, nil)
	if recEnf.Code != http.StatusOK {
		t.Fatalf("mode=enforce status=%d body=%s", recEnf.Code, recEnf.Body.String())
	}
	var respEnf docBriefHTTPResponse
	if err := json.Unmarshal(recEnf.Body.Bytes(), &respEnf); err != nil {
		t.Fatal(err)
	}
	if !respEnf.Applied || respEnf.Mode != "enforce" || respEnf.AudienceRegister != "engineer" ||
		respEnf.RawBodySHA256 != wantRawSHA || respEnf.FinalDocSHA256 == wantRawSHA ||
		!strings.HasPrefix(respEnf.FinalDoc, outboundcompose.DocBriefMarker+"\n") ||
		!strings.HasSuffix(respEnf.FinalDoc, "\n\n---\n\n"+rawBody) {
		t.Fatalf("mode=enforce mismatch: %+v", respEnf)
	}
	mu.Lock()
	gotAud := lastAud
	mu.Unlock()
	if gotAud != outboundhookwire.AudienceEngineer {
		t.Fatalf("forwarded audience = %q, want engineer", gotAud)
	}
	// Read-only prepare contract: even in enforce mode, DocWriteLedger is NOT updated and no ledger file is created.
	if _, ok := comp.DocWriteLedger().Lookup("https://team.feishu.cn/docx/doxcnHttp01", "", visiblewrite.PrivacyExternalShared); ok {
		t.Fatal("HandleDocBriefPrepare must not record into DocWriteLedger in enforce mode")
	}
	if _, err := os.Stat(filepath.Join(kbDir, docLedgerFileName)); !os.IsNotExist(err) {
		t.Fatalf("HandleDocBriefPrepare must not create %s on disk, stat err=%v", docLedgerFileName, err)
	}

	// 4. Oversized (> 1 MiB) returns 413.
	big := append([]byte(`{"raw_body":"`), bytes.Repeat([]byte("a"), (1<<20)+16)...)
	big = append(big, []byte(`"}`)...)
	reqBig := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/outbound/doc-brief", bytes.NewReader(big))
	recBig := httptest.NewRecorder()
	handler(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", recBig.Code)
	}

	// 5. Invalid inputs (including removed linked_doc_keys, control chars, and per-field caps) return 400 without echoing input.
	for _, bad := range []string{
		`{bad`,
		`{}`,
		`{"raw_body":"   "}`,
		`{"raw_body":"ok","unknown":1}`,
		`{"raw_body":"ok","linked_doc_keys":["https://team.feishu.cn/docx/doxcnRef01"]}`,
		`{"raw_body":"ok"}{"extra":true}`,
		`{"raw_body":"ok","purpose":"bogus"}`,
		`{"raw_body":"ok","operation":"bogus"}`,
		`{"raw_body":"ok","audience_register":"bogus"}`,
		`{"raw_body":"ok","doc_key":"bad\nkey"}`,
		`{"raw_body":"ok\u0000nul","ask":"SENTINEL_DO_NOT_ECHO"}`,
		`{"raw_body":"ok\u001besc"}`,
		`{"raw_body":"ok\u0085c1"}`,
		`{"raw_body":"ok","ask":"bad\u0000ask"}`,
		`{"raw_body":"ok","title":"line1\nline2"}`,
		`{"raw_body":"ok","title":"line1\rline2"}`,
		`{"raw_body":"ok","chat_title":"chat\nname"}`,
		`{"raw_body":"` + strings.Repeat("a", docBriefHTTPMaxBodyRunes+1) + `"}`,
		`{"raw_body":"ok","ask":"` + strings.Repeat("a", docBriefHTTPMaxAskRunes+1) + `"}`,
		`{"raw_body":"ok","title":"` + strings.Repeat("t", docBriefHTTPMaxHeaderRunes+1) + `"}`,
		`{"raw_body":"ok","chat_title":"` + strings.Repeat("c", docBriefHTTPMaxHeaderRunes+1) + `"}`,
		`{"raw_body":"ok","doc_key":"` + strings.Repeat("k", docBriefHTTPMaxDocKeyBytes+1) + `"}`,
	} {
		rec := doPost(bad, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad input (len=%d): status=%d, want 400", len(bad), rec.Code)
		}
		if strings.Contains(rec.Body.String(), "SENTINEL_DO_NOT_ECHO") {
			t.Fatalf("400 response echoed raw input: %s", rec.Body.String())
		}
	}

	// Whitespace (\n, \r\n, \t), CJK, emoji, and punctuation remain allowed and byte-identical.
	host.docBriefMode = outboundcompose.ModeOff
	richBody := "# 标题\r\n\t- 列表项一，含标点！\n- Item 2 🚀\r\n"
	richPayload, _ := json.Marshal(map[string]any{"raw_body": richBody, "ask": "请看\t这里\n"})
	recRich := doPost(string(richPayload), map[string]string{
		assistantwire.RoleHeader:     "full",
		assistantwire.DeviceIDHeader: "dev_paired_1",
	})
	if recRich.Code != http.StatusOK {
		t.Fatalf("rich valid input status=%d body=%s", recRich.Code, recRich.Body.String())
	}
	var respRich docBriefHTTPResponse
	if err := json.Unmarshal(recRich.Body.Bytes(), &respRich); err != nil || respRich.FinalDoc != richBody {
		t.Fatalf("rich body altered or decode err=%v got=%q", err, respRich.FinalDoc)
	}

	// 6. Wrong method returns 405; non-paired / non-full / extension callers return 403.
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/outbound/doc-brief", nil)
	recGet := httptest.NewRecorder()
	handler(recGet, reqGet)
	if recGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", recGet.Code)
	}
	for _, hdrs := range []map[string]string{
		{assistantwire.RoleHeader: "full"},                                      // missing device ID (jp_ pairing / master style)
		{assistantwire.RoleHeader: "full", assistantwire.DeviceIDHeader: "   "}, // blank device ID
		{assistantwire.RoleHeader: "full", assistantwire.DeviceIDHeader: "dev_1", assistantwire.ExtensionHeader: "ext-1"},
		{assistantwire.ExtensionHeader: "ext-1"},
		{assistantwire.RoleHeader: "answer", assistantwire.DeviceIDHeader: "dev_watch"},
		{assistantwire.RoleHeader: "scoped", assistantwire.DeviceIDHeader: "dev_scoped"},
		{assistantwire.RoleHeader: "read_only", assistantwire.DeviceIDHeader: "dev_ro"},
		{assistantwire.RoleHeader: "readonly", assistantwire.DeviceIDHeader: "dev_ro"},
		{assistantwire.RoleHeader: "peer", assistantwire.DeviceIDHeader: "dev_peer"},
		{assistantwire.RoleHeader: "link", assistantwire.DeviceIDHeader: "dev_link"},
	} {
		if rec := doPost(string(bodyJSON), hdrs); rec.Code != http.StatusForbidden {
			t.Fatalf("headers %v status = %d, want 403", hdrs, rec.Code)
		}
	}
}

type hookFuncProvider struct {
	id string
	fn func(context.Context, outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error)
}

func (p *hookFuncProvider) ID() string { return p.id }
func (p *hookFuncProvider) Prepare(ctx context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	return p.fn(ctx, req)
}
func (p *hookFuncProvider) Observe(context.Context, outboundhookwire.ObserveEvent) error { return nil }
