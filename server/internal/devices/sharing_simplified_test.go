package devices

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestShareCreateUpdateResumeWithoutPreviewAndHTTPTransportGate(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	store, err := db.Open(ctx, dsn, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const (
		machine   = "synthetic-simple-machine"
		issuer    = "synthetic-simple-authority"
		subject   = "60000000-0000-4000-8000-000000000001"
		gen       = "synthetic-simple-gen"
		sessionID = "agy-e0000000-0000-4000-8000-000000000001"
	)

	owner, err := store.AttributeSession(ctx, db.SessionShareOwnership{
		Machine: machine, SessionID: sessionID, Issuer: issuer, Subject: subject,
		Incarnation: "synthetic-simple-inc-1", Generation: gen,
	}, "synthetic-admin", "Synthetic simplified sharing test", "synthetic-cp-simple")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	rawTranscript := []byte(strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-02-01T00:00:00Z","content":"<USER_REQUEST>\nInspect token=secret-cli-value\n</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-02-01T00:00:01Z","content":"Partial interrupted answer","tool_calls":[{"name":"read_file","args":{"Path":"/workspace/a.txt"}}]}`,
		`{"step_index":2,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-02-01T00:00:10Z","content":"<USER_REQUEST>\nContinue with full output\n</USER_REQUEST>"}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-02-01T00:00:11Z","tool_calls":[{"name":"read_file","args":{"Path":"/workspace/ok.txt","password":"arg-secret"}}]}`,
		`{"step_index":4,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-02-01T00:00:12Z","content":"Clean tool output"}`,
		`{"step_index":5,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-02-01T00:00:13Z","content":"Final answer"}`,
		`{"step_index":6,"source":"SYSTEM","type":"USER_INPUT","status":"DONE","created_at":"2026-02-01T00:00:14Z","content":"Scheduled wake"}`,
	}, "\n") + "\n")

	managerConn, nodeConn := net.Pipe()
	nodePeer := rpc.New("synthetic-simple-node", nodeConn)
	managerPeer := rpc.New("synthetic-simple-mgr", managerConn)
	nodePeer.OnRequest = func(ctx context.Context, _ string, params json.RawMessage) (any, error) {
		var req devicewire.ShareProjectionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		mu.Lock()
		data := append([]byte(nil), rawTranscript...)
		mu.Unlock()
		return transcript.ProjectShareBytes(ctx, data, "source:"+string(req.SessionID), req.Incarnation, req.Previous)
	}
	go nodePeer.Serve(ctx, nodeConn)
	go managerPeer.Serve(ctx, managerConn)
	defer nodePeer.Close(nil)
	defer managerPeer.Close(nil)

	a := devicewire.ShareAuthority{Issuer: issuer, Machine: machine, Generation: gen}
	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	d := New(Options{Store: store})
	d.cfg = devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{machine: a},
		SharePublicOrigin:  "https://share.example.test",
		ShareRoutingHandle: handle,
	}
	d.byID[machine] = &Machine{
		cfg:  MachineConfig{ID: machine},
		d:    d,
		peer: managerPeer,
		info: proto.NodeInfo{Capabilities: []string{devicewire.ProjectionCapability, devicewire.AgyProjectionCapability}},
	}
	caller := devicewire.Caller{
		Kind: devicewire.CallerKindDevice, Issuer: issuer, OwnerSubject: subject,
		CredentialID: "synthetic-simple-device", BindingRevision: 1, AdmissionID: "synthetic-simple-adm",
	}
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	mux := d.Handler(http.NotFoundHandler())
	call := func(c devicewire.Caller, method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, path, reader)
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(devicewire.WithCaller(r.Context(), c))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("invalid json %d: %s", w.Code, w.Body.String())
		}
		return w.Code, out, w.Body.String()
	}

	// 1. HTTPS catalog exposes omission_counts and requires_insecure_transport_ack=false without forcing preview.
	code, cat, rawCat := call(caller, "GET", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-catalog", nil)
	if code != 200 || cat["can_share"] != true || cat["requires_insecure_transport_ack"] != false || cat["transport_warning"] != nil {
		t.Fatalf("https catalog: code=%d body=%s", code, rawCat)
	}
	counts, ok := cat["omission_counts"].(map[string]any)
	if !ok || counts["unattended_turn"] != float64(1) {
		t.Fatalf("expected omission_counts.unattended_turn=1, got %s", rawCat)
	}

	// 2. Create share on HTTPS with NO preview_id and NO acknowledgement succeeds.
	reqID := "61000000-0000-4000-8000-000000000001"
	code, created, rawCreated := call(caller, "POST", "/api/v1/agent-shares", map[string]any{
		"client_request_id": reqID,
		"machine":           machine,
		"session_id":        sessionID,
		"snapshot_id":       cat["snapshot_id"],
		"snapshot_version":  cat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"include_future":    false,
		"show_tools":        false,
		"expires_in_days":   3,
	})
	if code != 201 {
		t.Fatalf("create without preview on HTTPS failed: code=%d body=%s", code, rawCreated)
	}
	shareMeta := created["share"].(map[string]any)
	shareID := shareMeta["share_id"].(string)
	token := strings.TrimPrefix(created["public_url"].(string), "https://share.example.test/share/")

	// Verify creation audit row was persisted.
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var creationCount int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM agent_share_creations WHERE share_id=$1`, shareID).Scan(&creationCount); err != nil {
		t.Fatal(err)
	}
	if creationCount != 1 {
		t.Fatalf("expected 1 agent_share_creations audit row, got %d", creationCount)
	}

	// Verify redaction, omission, and absence of viewer-facing provenance/interrupted flags on public read.
	code, pub, rawPub := call(anon, "GET", "/api/public/agent-shares/"+token, nil)
	if code != 200 {
		t.Fatalf("public read failed: code=%d body=%s", code, rawPub)
	}
	if strings.Contains(rawPub, "secret-cli-value") || strings.Contains(rawPub, "arg-secret") || strings.Contains(rawPub, "Relayed subagent input") {
		t.Fatalf("redaction or omission was bypassed on create without preview: %s", rawPub)
	}
	if strings.Contains(rawPub, `"provenance"`) || strings.Contains(rawPub, `"interrupted"`) {
		t.Fatalf("public payload must not expose provenance or interrupted flags: %s", rawPub)
	}
	pubMsgs := pub["messages"].([]any)
	if len(pubMsgs) != 4 {
		t.Fatalf("expected 4 public messages (2 user + 1 interrupted assistant + 1 final assistant), got %d: %s", len(pubMsgs), rawPub)
	}
	if pubMsgs[0].(map[string]any)["role"] != "user" || pubMsgs[1].(map[string]any)["text"] != "Partial interrupted answer" {
		t.Fatalf("unexpected public messages: %+v", pubMsgs)
	}

	// 3. Widen (enable tools + include_future) WITHOUT preview_id or acknowledgement on HTTPS.
	code, patched, rawPatched := call(caller, "PATCH", "/api/v1/agent-shares/"+shareID, map[string]any{
		"expected_revision": 1,
		"include_future":    true,
		"show_tools":        true,
	})
	if code != 200 || patched["share"].(map[string]any)["include_future"] != true || patched["share"].(map[string]any)["show_tools"] != true {
		t.Fatalf("patch widen without preview failed: code=%d body=%s", code, rawPatched)
	}
	// Verify tools are now exposed and arguments redacted.
	code, _, rawPub = call(anon, "GET", "/api/public/agent-shares/"+token, nil)
	if code != 200 || !strings.Contains(rawPub, "Clean tool output") || strings.Contains(rawPub, "arg-secret") {
		t.Fatalf("public read after tools widen: code=%d body=%s", code, rawPub)
	}

	// 4. Pause via rewind, then resume include_future WITHOUT preview_id or acknowledgement.
	mu.Lock()
	rewound := append(append([]byte(nil), rawTranscript...),
		[]byte(`{"step_index":5,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-02-01T00:01:00Z","content":"Rewound"}`+"\n")...)
	rawTranscript = rewound
	mu.Unlock()
	if err := d.ingestShare(ctx, shareID); err != nil {
		t.Fatal(err)
	}
	code, detail, rawDetail := call(caller, "GET", "/api/v1/agent-shares/"+shareID, nil)
	if code != 200 || detail["share"].(map[string]any)["publication_status"] != "paused" || detail["requires_insecure_transport_ack"] != false {
		t.Fatalf("paused share detail: code=%d body=%s", code, rawDetail)
	}
	code, resumed, rawResumed := call(caller, "PATCH", "/api/v1/agent-shares/"+shareID, map[string]any{
		"expected_revision": int64(detail["share"].(map[string]any)["revision"].(float64)),
		"include_future":    true,
	})
	if code != 200 || resumed["share"].(map[string]any)["publication_status"] != "live" {
		t.Fatalf("resume without preview failed: code=%d body=%s", code, rawResumed)
	}

	// 5. Switch to plain HTTP origin: catalog & detail advertise warning; create/widen require insecure_transport=true (no preview_id).
	d.cfg.SharePublicOrigin = "http://share.example.test:18661"
	code, httpCat, rawHTTPCat := call(caller, "GET", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-catalog", nil)
	if code != 200 || httpCat["requires_insecure_transport_ack"] != true || httpCat["transport_warning"] == nil {
		t.Fatalf("http catalog did not report transport warning: code=%d body=%s", code, rawHTTPCat)
	}
	code, httpDetail, rawHTTPDetail := call(caller, "GET", "/api/v1/agent-shares/"+shareID, nil)
	if code != 200 || httpDetail["requires_insecure_transport_ack"] != true || httpDetail["transport_warning"] == nil {
		t.Fatalf("http share detail did not report transport warning: code=%d body=%s", code, rawHTTPDetail)
	}
	// Missing insecure_transport -> 409 insecure_transport_ack_required.
	code, errOut, _ := call(caller, "POST", "/api/v1/agent-shares", map[string]any{
		"client_request_id": "61000000-0000-4000-8000-000000000002",
		"machine":           machine,
		"session_id":        sessionID,
		"snapshot_id":       httpCat["snapshot_id"],
		"snapshot_version":  httpCat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"expires_in_days":   3,
	})
	if code != 409 || errOut["code"] != "insecure_transport_ack_required" {
		t.Fatalf("http create without transport ack: code=%d body=%+v", code, errOut)
	}
	// With insecure_transport=true only (still no preview_id or sensitive_content) -> 201 Created.
	code, httpCreated, rawHTTPCreated := call(caller, "POST", "/api/v1/agent-shares", map[string]any{
		"client_request_id": "61000000-0000-4000-8000-000000000003",
		"machine":           machine,
		"session_id":        sessionID,
		"snapshot_id":       httpCat["snapshot_id"],
		"snapshot_version":  httpCat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"expires_in_days":   3,
		"acknowledgement":   map[string]any{"insecure_transport": true},
	})
	if code != 201 {
		t.Fatalf("http create with transport_ack only failed: code=%d body=%s", code, rawHTTPCreated)
	}
	httpShareID := httpCreated["share"].(map[string]any)["share_id"].(string)

	// 6. Older-style request with preview_id + sensitive_content=true still works on HTTPS, and invalid preview_id fails with preview_changed.
	d.cfg.SharePublicOrigin = "https://share.example.test"
	code, prev, _ := call(caller, "POST", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-preview", map[string]any{
		"operation":        "create",
		"snapshot_id":      httpCat["snapshot_id"],
		"snapshot_version": httpCat["snapshot_version"],
		"selection":        map[string]any{"mode": "all"},
		"include_future":   false,
		"show_tools":       false,
		"expires_in_days":  3,
	})
	if code != 200 || prev["preview_id"] == "" {
		t.Fatalf("legacy preview create failed: code=%d body=%+v", code, prev)
	}
	code, _, rawLegacy := call(caller, "POST", "/api/v1/agent-shares", map[string]any{
		"client_request_id": "61000000-0000-4000-8000-000000000004",
		"machine":           machine,
		"session_id":        sessionID,
		"snapshot_id":       httpCat["snapshot_id"],
		"snapshot_version":  httpCat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"include_future":    false,
		"show_tools":        false,
		"expires_in_days":   3,
		"acknowledgement": map[string]any{
			"sensitive_content": true,
			"policy_version":    1,
			"preview_id":        prev["preview_id"],
		},
	})
	if code != 201 {
		t.Fatalf("legacy create with preview_id failed: code=%d body=%s", code, rawLegacy)
	}
	code, staleOut, _ := call(caller, "POST", "/api/v1/agent-shares", map[string]any{
		"client_request_id": "61000000-0000-4000-8000-000000000005",
		"machine":           machine,
		"session_id":        sessionID,
		"snapshot_id":       httpCat["snapshot_id"],
		"snapshot_version":  httpCat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"include_future":    false,
		"show_tools":        false,
		"expires_in_days":   3,
		"acknowledgement": map[string]any{
			"sensitive_content": true,
			"policy_version":    1,
			"preview_id":        "nonexistent-preview",
		},
	})
	if code != 409 || staleOut["code"] != "preview_changed" {
		t.Fatalf("stale legacy preview_id: code=%d body=%+v", code, staleOut)
	}
	_ = owner
	_ = httpShareID
}

func TestAssistantShareCreateUpdateResumeWithoutPreview(t *testing.T) {
	store := openAssistantShareTestDB(t)
	const issuer = "hub-asst-simple"
	const managerID = "assistant"
	const subject = "60000000-0000-4000-8000-000000000002"
	const machine = "box-asst-simple"
	const session = "asst-conv-simple-1"

	seedAssistantConversationPage(t, store, machine, session, "gen-simple", "", 0, 2, []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Review password=secret-assistant-pw", TS: time.Unix(100, 0)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Reviewed safely.", TS: time.Unix(101, 0)},
	})

	d, caller, auth, call := setupAssistantShareDevices(t, store, issuer, managerID, subject)

	// 1. HTTPS catalog returns requires_insecure_transport_ack=false.
	code, cat, rawCat, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-catalog", nil)
	if code != http.StatusOK || cat["can_share"] != true || cat["requires_insecure_transport_ack"] != false || cat["transport_warning"] != nil {
		t.Fatalf("assistant https catalog: code=%d body=%s", code, rawCat)
	}

	// 2. Create assistant share WITHOUT preview_id or acknowledgement on HTTPS.
	code, created, rawCreated, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", map[string]any{
		"client_request_id": "62000000-0000-4000-8000-000000000001",
		"machine":           machine,
		"session_id":        session,
		"snapshot_id":       cat["snapshot_id"],
		"snapshot_version":  cat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"include_future":    false,
		"show_tools":        false,
		"expires_in_days":   3,
	})
	if code != http.StatusCreated {
		t.Fatalf("assistant create without preview failed: code=%d body=%s", code, rawCreated)
	}
	shareID := created["share"].(map[string]any)["share_id"].(string)
	token := strings.TrimPrefix(created["public_url"].(string), "https://share.example.test/share/")

	// Redaction still runs on public read.
	code, _, rawPub, _ := call(devicewire.Caller{Kind: devicewire.CallerKindAnonymous}, nil, http.MethodGet, "/api/public/agent-shares/"+token, nil)
	if code != http.StatusOK || strings.Contains(rawPub, "secret-assistant-pw") || !strings.Contains(rawPub, "Reviewed safely.") {
		t.Fatalf("assistant public read: code=%d body=%s", code, rawPub)
	}

	// 3. Widen (include_future=true) WITHOUT preview_id or acknowledgement.
	code, patched, rawPatched, _ := call(caller, &auth, http.MethodPatch, "/api/v1/assistant-shares/"+shareID, map[string]any{
		"expected_revision": 1,
		"include_future":    true,
	})
	if code != http.StatusOK || patched["share"].(map[string]any)["include_future"] != true {
		t.Fatalf("assistant patch without preview failed: code=%d body=%s", code, rawPatched)
	}

	// 4. Plain HTTP origin requires insecure_transport=true (still without preview_id).
	d.cfg.SharePublicOrigin = "http://share.example.test:18661"
	code, httpCat, rawHTTPCat, _ := call(caller, &auth, http.MethodGet, "/api/v1/assistant-shares/conversations/"+machine+"/"+session+"/share-catalog", nil)
	if code != http.StatusOK || httpCat["requires_insecure_transport_ack"] != true || httpCat["transport_warning"] == nil {
		t.Fatalf("assistant http catalog: code=%d body=%s", code, rawHTTPCat)
	}
	code, errOut, _, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", map[string]any{
		"client_request_id": "62000000-0000-4000-8000-000000000002",
		"machine":           machine,
		"session_id":        session,
		"snapshot_id":       httpCat["snapshot_id"],
		"snapshot_version":  httpCat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"expires_in_days":   3,
	})
	if code != http.StatusConflict || errOut["code"] != "insecure_transport_ack_required" {
		t.Fatalf("assistant http create without transport ack: code=%d body=%+v", code, errOut)
	}
	code, _, rawHTTPCreated, _ := call(caller, &auth, http.MethodPost, "/api/v1/assistant-shares", map[string]any{
		"client_request_id": "62000000-0000-4000-8000-000000000003",
		"machine":           machine,
		"session_id":        session,
		"snapshot_id":       httpCat["snapshot_id"],
		"snapshot_version":  httpCat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"expires_in_days":   3,
		"acknowledgement":   map[string]any{"insecure_transport": true},
	})
	if code != http.StatusCreated {
		t.Fatalf("assistant http create with transport ack failed: code=%d body=%s", code, rawHTTPCreated)
	}
}

func TestSingleOwnerAutoBindOnCreateMultiMemberOneClickAndConcurrency(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	store, err := db.Open(ctx, dsn, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	issuer := "issuer-autobind-" + rand.Text()
	machine := "m-autobind-" + rand.Text()
	gen := "gen-autobind-" + rand.Text()
	subjectA := "70000000-0000-4000-8000-000000000001"
	subjectB := "70000000-0000-4000-8000-000000000002"
	auth := devicewire.ShareAuthority{Issuer: issuer, Machine: machine, Generation: gen}

	callerSingle := devicewire.Caller{
		Kind: devicewire.CallerKindDevice, Issuer: issuer, CredentialID: "cred-ab-single",
		OwnerSubject: subjectA, BindingRevision: 1, AdmissionID: "adm-ab-single",
		SingleOwnerSelfClaim: true,
	}
	callerMultiA := devicewire.Caller{
		Kind: devicewire.CallerKindDevice, Issuer: issuer, CredentialID: "cred-ab-a",
		OwnerSubject: subjectA, BindingRevision: 1, AdmissionID: "adm-ab-a",
		SingleOwnerSelfClaim: false,
	}
	callerMultiB := devicewire.Caller{
		Kind: devicewire.CallerKindDevice, Issuer: issuer, CredentialID: "cred-ab-b",
		OwnerSubject: subjectB, BindingRevision: 1, AdmissionID: "adm-ab-b",
		SingleOwnerSelfClaim: false,
	}

	localSID := "agy-70000000-0000-4000-8000-000000000001"
	singleCandSID := "sess-single-cand-" + rand.Text()
	multiLocalSID := "sess-multi-local-" + rand.Text()
	multiCandSID := "sess-multi-cand-" + rand.Text()
	raceSID := "sess-race-autobind-" + rand.Text()

	// Seed assistant-started candidate sessions for single-owner and multi-member flows.
	intentSingle, err := store.BeginSessionCreationCandidate(ctx, machine, callerSingle, auth)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutNodeSession(ctx, machine, singleCandSID, db.NodeSession{
		Launcher: "claude", Cwd: "/work", StartedAt: time.Now().UTC(),
		CreationID: intentSingle.CreationID, Incarnation: intentSingle.Incarnation,
	}); err != nil {
		t.Fatal(err)
	}
	intentMulti, err := store.BeginSessionCreationCandidate(ctx, machine, callerMultiA, auth)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutNodeSession(ctx, machine, multiCandSID, db.NodeSession{
		Launcher: "claude", Cwd: "/work", StartedAt: time.Now().UTC(),
		CreationID: intentMulti.CreationID, Incarnation: intentMulti.Incarnation,
	}); err != nil {
		t.Fatal(err)
	}

	agySample := []byte(strings.Join([]string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-02-01T00:00:00Z","content":"<USER_REQUEST>\nSynthetic prompt\n</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-02-01T00:00:01Z","content":"Synthetic reply"}`,
	}, "\n") + "\n")
	claudeSample := []byte(`{"type":"user","uuid":"u1","message":{"role":"user","content":"Synthetic prompt"}}
{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":"Synthetic reply"}}
{"type":"system","subtype":"turn_duration","uuid":"e1","parentUuid":"a1"}
`)

	mgrConn, nodeConn := net.Pipe()
	mgrPeer := rpc.New("mgr-autobind", mgrConn)
	nodePeer := rpc.New("node-autobind", nodeConn)
	nodePeer.OnRequest = func(ctx context.Context, _ string, params json.RawMessage) (any, error) {
		var req devicewire.ShareProjectionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		raw := claudeSample
		if string(req.SessionID) == localSID {
			raw = agySample
		}
		return transcript.ProjectShareBytes(ctx, raw, "src:"+string(req.SessionID), req.Incarnation, req.Previous)
	}
	go mgrPeer.Serve(ctx, mgrConn)
	go nodePeer.Serve(ctx, nodeConn)
	t.Cleanup(func() {
		mgrPeer.Close(nil)
		nodePeer.Close(nil)
		_ = mgrConn.Close()
		_ = nodeConn.Close()
	})

	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	d := New(Options{Store: store})
	d.cfg = devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{machine: auth},
		SharePublicOrigin:  "https://share.example.test",
		ShareRoutingHandle: handle,
	}
	d.byID[machine] = &Machine{
		cfg:    MachineConfig{ID: machine},
		d:      d,
		peer:   mgrPeer,
		online: true,
		info:   proto.NodeInfo{Capabilities: []string{devicewire.ProjectionCapability, devicewire.AgyProjectionCapability}},
	}
	mux := d.Handler(http.NotFoundHandler())
	call := func(c devicewire.Caller, method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, path, reader)
		r.Header.Set("Content-Type", "application/json")
		rctx := devicewire.WithCaller(r.Context(), c)
		rctx = devicewire.WithShareAuthority(rctx, auth)
		r = r.WithContext(rctx)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("invalid json %d: %s", w.Code, w.Body.String())
		}
		return w.Code, out, w.Body.String()
	}

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	auditCount := func(sid string) int {
		var n int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM session_attribution_audit WHERE machine=$1 AND session_id=$2`, machine, sid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// 1. Single-owner auto-bind on unattributed local session: share-catalog binds and creates share directly (no claim round trip).
	code, cat, rawCat := call(callerSingle, "GET", "/api/v1/sessions/"+machine+"/"+localSID+"/share-catalog", nil)
	if code != 200 || cat["can_share"] != true {
		t.Fatalf("single-owner auto-bind local catalog: code=%d body=%s", code, rawCat)
	}
	code, created, rawCreated := call(callerSingle, "POST", "/api/v1/agent-shares", map[string]any{
		"client_request_id": "71000000-0000-4000-8000-000000000001",
		"machine":           machine,
		"session_id":        localSID,
		"snapshot_id":       cat["snapshot_id"],
		"snapshot_version":  cat["snapshot_version"],
		"selection":         map[string]any{"mode": "all"},
		"expires_in_days":   3,
	})
	if code != 201 {
		t.Fatalf("single-owner create after auto-bind failed: code=%d body=%s", code, rawCreated)
	}
	if auditCount(localSID) != 1 {
		t.Fatalf("expected 1 attribution audit row for %s, got %d", localSID, auditCount(localSID))
	}
	_ = created

	// 2. Single-owner auto-bind ALSO covers assistant-started candidate sessions seamlessly.
	code, candCat, rawCandCat := call(callerSingle, "GET", "/api/v1/sessions/"+machine+"/"+singleCandSID+"/share-catalog", nil)
	if code != 200 || candCat["can_share"] != true {
		t.Fatalf("single-owner auto-bind candidate catalog: code=%d body=%s", code, rawCandCat)
	}
	if auditCount(singleCandSID) != 1 {
		t.Fatalf("expected 1 candidate attribution audit row for %s, got %d", singleCandSID, auditCount(singleCandSID))
	}

	// 3. Multi-member hub: unattributed local session stays refused without claim, and Member B cannot claim Member A's candidate.
	code, multiLocalCat, _ := call(callerMultiA, "GET", "/api/v1/sessions/"+machine+"/"+multiLocalSID+"/share-catalog", nil)
	if code != 200 || multiLocalCat["can_share"] != false || multiLocalCat["reason"] != "ownership_unbound" || multiLocalCat["can_claim"] == true {
		t.Fatalf("multi-member local catalog: code=%d body=%+v", code, multiLocalCat)
	}
	if auditCount(multiLocalSID) != 0 {
		t.Fatalf("multi-member local session unexpectedly auto-bound")
	}
	code, _, _ = call(callerMultiB, "POST", "/api/v1/sessions/"+machine+"/"+multiCandSID+"/ownership-claim", map[string]any{"confirmed": true})
	if code != 404 {
		t.Fatalf("member B one-click claim on member A candidate = %d, want 404", code)
	}

	// 4. Multi-member hub: Member A's candidate offers can_claim=true and binds in ONE click (no GET /ownership-claim preview).
	code, multiCandCat, _ := call(callerMultiA, "GET", "/api/v1/sessions/"+machine+"/"+multiCandSID+"/share-catalog", nil)
	if code != 200 || multiCandCat["can_share"] != false || multiCandCat["can_claim"] != true {
		t.Fatalf("multi-member candidate catalog: code=%d body=%+v", code, multiCandCat)
	}
	code, claimed, rawClaimed := call(callerMultiA, "POST", "/api/v1/sessions/"+machine+"/"+multiCandSID+"/ownership-claim", map[string]any{"confirmed": true})
	if code != 200 || claimed["owner_subject"] != subjectA || claimed["audit_id"] == "" {
		t.Fatalf("multi-member one-click claim failed: code=%d body=%s", code, rawClaimed)
	}
	if auditCount(multiCandSID) != 1 {
		t.Fatalf("expected 1 attribution audit row for %s, got %d", multiCandSID, auditCount(multiCandSID))
	}
	code, afterMultiCat, _ := call(callerMultiA, "GET", "/api/v1/sessions/"+machine+"/"+multiCandSID+"/share-catalog", nil)
	if code != 200 || afterMultiCat["can_share"] != true {
		t.Fatalf("post one-click claim catalog: code=%d body=%+v", code, afterMultiCat)
	}

	// 5. Concurrent single-owner auto-bind creates race cleanly: all succeed, ownership and audit written ONCE.
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cCode, cCat, cRaw := call(callerSingle, "GET", "/api/v1/sessions/"+machine+"/"+raceSID+"/share-catalog", nil)
			if cCode != 200 || cCat["can_share"] != true {
				errs <- "catalog failed: " + cRaw
				return
			}
			reqID := "72000000-0000-4000-8000-00000000000" + string(rune('1'+idx))
			sCode, _, sRaw := call(callerSingle, "POST", "/api/v1/agent-shares", map[string]any{
				"client_request_id": reqID,
				"machine":           machine,
				"session_id":        raceSID,
				"snapshot_id":       cCat["snapshot_id"],
				"snapshot_version":  cCat["snapshot_version"],
				"selection":         map[string]any{"mode": "all"},
				"expires_in_days":   3,
			})
			if sCode != 201 {
				errs <- "create failed: " + sRaw
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	if got := auditCount(raceSID); got != 1 {
		t.Fatalf("concurrent single-owner auto-bind wrote %d attribution audit rows, want 1", got)
	}
	var ownCount int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM session_share_ownership WHERE machine_id=$1 AND session_id=$2`, machine, raceSID).Scan(&ownCount); err != nil {
		t.Fatal(err)
	}
	if ownCount != 1 {
		t.Fatalf("concurrent single-owner auto-bind wrote %d ownership rows, want 1", ownCount)
	}
}

func TestSharePaginationReverseOrderAndCatalogSummary(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	store, err := db.Open(ctx, dsn, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const (
		machine   = "synthetic-page-machine"
		issuer    = "synthetic-page-authority"
		subject   = "62000000-0000-4000-8000-000000000001"
		gen       = "synthetic-page-gen"
		sessionID = "agy-e2000000-0000-4000-8000-000000000001"
	)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	for _, stmt := range []string{
		`DELETE FROM share_objects`,
		`DELETE FROM share_creations`,
		`DELETE FROM share_audits`,
		`DELETE FROM shares`,
		`DELETE FROM session_attribution_audit WHERE machine_id = $1`,
		`DELETE FROM session_share_ownership WHERE machine_id = $1`,
		`DELETE FROM share_machine_authorities WHERE machine_id = $1`,
	} {
		if strings.Contains(stmt, "$1") {
			_, _ = conn.Exec(ctx, stmt, machine)
		} else {
			_, _ = conn.Exec(ctx, stmt)
		}
	}

	const turns = 105 // 210 messages total
	baseTime := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	var lines []string
	for i := 0; i < turns; i++ {
		uTS := baseTime.Add(time.Duration(i*2) * time.Minute).Format(time.RFC3339)
		aTS := baseTime.Add(time.Duration(i*2+1) * time.Minute).Format(time.RFC3339)
		lines = append(lines,
			fmt.Sprintf(`{"step_index":%d,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":%q,"content":"<USER_REQUEST>\nMessage %03d user\n</USER_REQUEST>"}`, i*2, uTS, i*2+1),
			fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":%q,"content":"Message %03d assistant"}`, i*2+1, aTS, i*2+2),
		)
	}
	rawLog := []byte(strings.Join(lines, "\n") + "\n")
	proj, err := transcript.ProjectShareBytes(ctx, rawLog, "synthetic-page-src", "inc-page-1", nil)
	if err != nil || !proj.Complete || len(proj.Messages) != turns*2 {
		t.Fatalf("projection failed: len=%d err=%v", len(proj.Messages), err)
	}

	managerConn, nodeConn := net.Pipe()
	nodePeer := rpc.New("synthetic-page-node", nodeConn)
	managerPeer := rpc.New("synthetic-page-mgr", managerConn)
	nodePeer.OnRequest = func(ctx context.Context, _ string, params json.RawMessage) (any, error) {
		var req devicewire.ShareProjectionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		return transcript.ProjectShareBytes(ctx, rawLog, "source:"+string(req.SessionID), req.Incarnation, req.Previous)
	}
	go nodePeer.Serve(ctx, nodeConn)
	go managerPeer.Serve(ctx, managerConn)
	defer nodePeer.Close(nil)
	defer managerPeer.Close(nil)

	a := devicewire.ShareAuthority{Issuer: issuer, Machine: machine, Generation: gen}
	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	d := New(Options{Store: store})
	d.cfg = devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{machine: a},
		SharePublicOrigin:  "https://share.example.test",
		ShareRoutingHandle: handle,
	}
	d.byID[machine] = &Machine{
		cfg:  MachineConfig{ID: machine},
		d:    d,
		peer: managerPeer,
		info: proto.NodeInfo{Capabilities: []string{devicewire.ProjectionCapability, devicewire.AgyProjectionCapability}},
	}
	if _, err := store.AttributeSession(ctx, db.SessionShareOwnership{
		Machine: machine, SessionID: sessionID, Issuer: issuer, Subject: subject,
		Incarnation: "inc-page-1", Generation: gen,
	}, "synthetic-admin", "Synthetic pagination sharing test", "synthetic-cp-page"); err != nil {
		t.Fatal(err)
	}
	caller := devicewire.Caller{
		Kind: devicewire.CallerKindDevice, Issuer: issuer, OwnerSubject: subject,
		CredentialID: "synthetic-page-device", BindingRevision: 1, AdmissionID: "synthetic-page-adm",
	}
	mux := d.Handler(http.NotFoundHandler())
	call := func(method, path string, body any) (int, map[string]any, string) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(devicewire.WithCaller(req.Context(), caller))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}

	// 1. Catalog returns time range, 3 recent messages, and batched first 25 messages.
	code, cat, raw := call("GET", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-catalog?limit=25", nil)
	if code != 200 || cat["can_share"] != true {
		t.Fatalf("catalog failed: code=%d body=%s", code, raw)
	}
	if int(cat["total_messages"].(float64)) != turns*2 {
		t.Fatalf("total_messages = %v, want %d", cat["total_messages"], turns*2)
	}
	if cat["first_message_at"] != baseTime.Format(time.RFC3339) {
		t.Fatalf("first_message_at = %v, want %s", cat["first_message_at"], baseTime.Format(time.RFC3339))
	}
	wantLast := baseTime.Add(time.Duration((turns-1)*2+1) * time.Minute).Format(time.RFC3339)
	if cat["last_message_at"] != wantLast {
		t.Fatalf("last_message_at = %v, want %s", cat["last_message_at"], wantLast)
	}
	recent := cat["recent_messages"].([]any)
	if len(recent) != 3 {
		t.Fatalf("recent_messages len = %d, want 3", len(recent))
	}
	if recent[0].(map[string]any)["text"] != "Message 208 assistant" || recent[2].(map[string]any)["text"] != "Message 210 assistant" {
		t.Fatalf("recent_messages mismatch: %+v", recent)
	}
	msgs := cat["messages"].([]any)
	if len(msgs) != 25 || cat["next_cursor"] == nil {
		t.Fatalf("catalog batch mismatch: len=%d next=%v", len(msgs), cat["next_cursor"])
	}

	// 2. Preview with order=desc returns newest 25 in chronological order and pages back cleanly to message 1.
	code, prev, raw := call("POST", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-preview?limit=25&order=desc", map[string]any{
		"operation":        "create",
		"snapshot_id":      cat["snapshot_id"],
		"snapshot_version": cat["snapshot_version"],
		"selection":        map[string]any{"mode": "all"},
		"include_future":   false,
		"show_tools":       false,
		"expires_in_days":  3,
	})
	if code != 200 {
		t.Fatalf("reverse preview failed: code=%d body=%s", code, raw)
	}
	previewID := prev["preview_id"].(string)
	firstBatch := prev["messages"].([]any)
	if len(firstBatch) != 25 {
		t.Fatalf("first desc batch len = %d, want 25", len(firstBatch))
	}
	if firstBatch[0].(map[string]any)["text"] != "Message 186 assistant" || firstBatch[24].(map[string]any)["text"] != "Message 210 assistant" {
		t.Fatalf("first desc batch range mismatch: first=%v last=%v", firstBatch[0], firstBatch[24])
	}
	firstCursor := prev["next_cursor"].(string)

	// Cross-order cursor fails closed with share_changed; invalid order returns 400 invalid_request.
	code, wrongOrder, _ := call("GET", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-preview/"+previewID+"?limit=25&order=asc&cursor="+firstCursor, nil)
	if code != 409 || wrongOrder["code"] != "share_changed" {
		t.Fatalf("expected share_changed for cross-order cursor, got code=%d body=%+v", code, wrongOrder)
	}
	code, badOrder, _ := call("GET", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-preview/"+previewID+"?limit=25&order=bogus", nil)
	if code != 400 || badOrder["code"] != "invalid_request" {
		t.Fatalf("expected 400 invalid_request for bogus order, got code=%d body=%+v", code, badOrder)
	}

	// Walk all remaining reverse pages until cursor is nil and verify complete chronological reconstruction.
	assembled := append([]any(nil), firstBatch...)
	cursor := firstCursor
	pages := 1
	for cursor != "" {
		code, page, pRaw := call("GET", "/api/v1/sessions/"+machine+"/"+sessionID+"/share-preview/"+previewID+"?limit=25&order=desc&cursor="+cursor, nil)
		if code != 200 {
			t.Fatalf("desc page %d failed: code=%d body=%s", pages+1, code, pRaw)
		}
		batch := page["messages"].([]any)
		assembled = append(batch, assembled...)
		pages++
		if next, ok := page["next_cursor"].(string); ok {
			cursor = next
		} else {
			cursor = ""
		}
	}
	if len(assembled) != turns*2 || pages != 9 {
		t.Fatalf("assembled len=%d (want %d) across %d pages (want 9)", len(assembled), turns*2, pages)
	}
	if assembled[0].(map[string]any)["text"] != "Message 001 user" || assembled[len(assembled)-1].(map[string]any)["text"] != "Message 210 assistant" {
		t.Fatalf("assembled bounds mismatch: first=%v last=%v", assembled[0], assembled[len(assembled)-1])
	}
}
