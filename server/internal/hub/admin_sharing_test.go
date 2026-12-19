package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func (s *adminOwnerMemStore) RenameOwnerSubject(_ context.Context, issuer, subject, label, _, reason string, expected int64) (db.OwnerSubject, error) {
	if strings.TrimSpace(label) == "" || len(label) > 120 || strings.TrimSpace(reason) == "" || len(reason) > 1000 {
		return db.OwnerSubject{}, db.ErrEnrollmentConflict
	}
	list := s.subjects[issuer]
	for i := range list {
		if list[i].Subject == subject {
			if list[i].Revision != expected {
				return db.OwnerSubject{}, db.ErrEnrollmentConflict
			}
			list[i].Label = strings.TrimSpace(label)
			list[i].Revision++
			s.subjects[issuer] = list
			return list[i], nil
		}
	}
	return db.OwnerSubject{}, errors.New("not found")
}

func TestAdminSharingOwnersSessionsAndSecurityBoundaries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	h, _, mux := adminTestHub(t)
	store := newAdminOwnerMemStore()
	h.store = store
	h.public.id = "00000000-0000-4000-8000-000000000020"

	subA := "00000000-0000-4000-8000-000000000201"
	subB := "00000000-0000-4000-8000-000000000202"
	store.subjects[h.public.id] = []db.OwnerSubject{
		{Subject: subA, Label: "Primary Owner", Revision: 1},
		{Subject: subB, Label: "Collaborator", Revision: 1},
	}
	revokedAt := time.Now().UTC().Add(-2 * time.Hour)
	store.devices = []db.DeviceToken{
		{ID: "dev_active", Name: "Phone", Kind: "phone", Role: "full"},
		{ID: "dev_revoked", Name: "Old Laptop", Kind: "other", Role: "full", RevokedAt: &revokedAt},
	}
	store.bindings["dev_active"] = db.OwnerBinding{CredentialID: "dev_active", Subject: &subA, Revision: 1, Issuer: h.public.id}
	store.bindings["dev_revoked"] = db.OwnerBinding{CredentialID: "dev_revoked", Subject: &subA, Revision: 2, Revoked: true, Issuer: h.public.id}

	// Register one local machine with live sessions (including an assistant session that must be filtered out).
	const mid = "workstation"
	now := time.Now().UTC()
	m := &Machine{
		hub: h,
		cfg: MachineConfig{ID: mid, Name: "Workstation", Kind: "local"},
		sessions: []proto.Session{
			{MachineID: mid, SessionID: "sess-owned", Title: "Release notes review", Agent: "claude", Status: "idle", UpdatedAt: now.Add(-5 * time.Minute)},
			{MachineID: mid, SessionID: "sess-pending", Title: "Delegated audit run", Agent: "claude", Status: "idle", UpdatedAt: now.Add(-3 * time.Minute)},
			{MachineID: mid, SessionID: "sess-legacy", Title: "Legacy migration plan", Agent: "codex", Status: "idle", UpdatedAt: now.Add(-1 * time.Minute)},
			{MachineID: mid, SessionID: "sess-assistant", Title: "Main Assistant", Assistant: true, UpdatedAt: now},
		},
	}
	h.cfg.Machines = []MachineConfig{m.cfg}
	h.machines = []*Machine{m}
	h.byID[mid] = m

	// Wire up a synthetic sharing-capable manager on the bus and count RPC calls to verify zero N+1.
	hubIn, managerOut := io.Pipe()
	managerIn, hubOut := io.Pipe()
	hp, mp := rpc.New("test-hub", hubOut), rpc.New("test-manager", managerOut)
	var mu sync.Mutex
	var inventoryCalls int
	var lastInspectMode string
	mp.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		var req assistantwire.HTTPRequest
		if method != assistantwire.MethodHTTP || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("unexpected request")
		}
		if req.Caller == nil || req.Caller.Kind != devicewire.CallerKindAdmin || req.Caller.Issuer != h.public.id || req.Caller.AdmissionID == "" {
			return assistantwire.HTTPResponse{Status: 403, Body: []byte(`{"code":"owner_enrollment_required"}`)}, nil
		}
		if req.Path == "/api/v1/admin/sharing/inventory" {
			mu.Lock()
			inventoryCalls++
			mu.Unlock()
			payload := map[string]any{
				"ownerships": []map[string]any{
					{"machine_id": mid, "session_id": "sess-owned", "title": "Release notes review", "owner_subject": subA, "owner_revision": 1, "attributed_at": now.Add(-time.Hour)},
				},
				"candidates": []map[string]any{
					{"machine_id": mid, "session_id": "sess-pending", "claim_candidate_subject": subA, "claim_recorded_at": now.Add(-3 * time.Minute).UTC().Format(time.RFC3339)},
				},
				"shares": []map[string]any{
					{
						"share_id": "sh-1", "owner_subject": subA, "machine_id": mid, "session_id": "sess-owned",
						"session_title": "Release notes review", "status": "active", "publication_status": "frozen",
						"selection_count": 4, "include_future": false, "show_tools": false,
						"created_at": now.Add(-30 * time.Minute), "expires_at": now.Add(48 * time.Hour),
					},
				},
			}
			b, _ := json.Marshal(payload)
			return assistantwire.HTTPResponse{Status: 200, Body: b}, nil
		}
		if strings.HasSuffix(req.Path, "/ownership-inspection") {
			mu.Lock()
			mode := lastInspectMode
			mu.Unlock()
			if mode == "source_incomplete" {
				return assistantwire.HTTPResponse{Status: 409, Body: []byte(`{"code":"source_incomplete","error":"raw"}`)}, nil
			}
			if mode == "source_unsupported" {
				return assistantwire.HTTPResponse{Status: 409, Body: []byte(`{"code":"source_unsupported","error":"raw"}`)}, nil
			}
		}
		return assistantwire.HTTPResponse{Status: 404, Body: []byte(`{"code":"not_found"}`)}, nil
	}
	go hp.Serve(ctx, hubIn)
	go mp.Serve(ctx, managerIn)
	t.Cleanup(func() {
		cancel()
		hp.Close(io.EOF)
		mp.Close(io.EOF)
		hubIn.Close()
		managerIn.Close()
		hubOut.Close()
		managerOut.Close()
	})
	h.bus.current = map[string]*busConn{
		devicesOwner: {peer: hp, presence: busPresence{Capabilities: []string{devicewire.SharingCapability}}},
	}

	lanAddr := ip4(192, 168, 1, 20) + ":1"
	pubAddr := "198.51.100.10:1234"

	// 1. Unauthenticated requests must be rejected with 401.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/admin/owner-subjects/overview"},
		{http.MethodPut, "/api/v1/admin/owner-subjects/" + subA},
		{http.MethodGet, "/api/v1/admin/sessions?machine_id=" + mid},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		r.RemoteAddr = lanAddr
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauth %s %s: got %d, want 401", tc.method, tc.path, w.Code)
		}
	}

	// 2. Out-of-scope public source falls through (not exposed as admin).
	rOut := httptest.NewRequest(http.MethodGet, "/api/v1/admin/owner-subjects/overview", nil)
	rOut.RemoteAddr = pubAddr
	wOut := httptest.NewRecorder()
	mux.ServeHTTP(wOut, rOut)
	if wOut.Code == http.StatusOK {
		t.Fatalf("out-of-scope request unexpectedly succeeded")
	}

	c := signedIn(t, mux, lanAddr)

	// 3. PUT rename without CSRF must fail with 403 csrf.
	rNoCsrf := httptest.NewRequest(http.MethodPut, "/api/v1/admin/owner-subjects/"+subA, strings.NewReader(`{"label":"Renamed","expected_revision":1,"reason":"Test"}`))
	rNoCsrf.RemoteAddr = lanAddr
	rNoCsrf.Header.Set("Content-Type", "application/json")
	if c.cookie != nil {
		rNoCsrf.AddCookie(c.cookie)
	}
	wNoCsrf := httptest.NewRecorder()
	mux.ServeHTTP(wNoCsrf, rNoCsrf)
	if wNoCsrf.Code != http.StatusForbidden {
		t.Fatalf("PUT rename without CSRF: got %d, want 403", wNoCsrf.Code)
	}

	// 4. PUT rename succeeds, advances revision, rejects stale revision (409), unknown fields (400), and unknown subject (404).
	code, out, rec := c.do(http.MethodPut, "/api/v1/admin/owner-subjects/"+subA, `{"label":"Alice","expected_revision":1,"reason":"Renamed from Sharing page"}`)
	if code != http.StatusOK || out["label"] != "Alice" || out["revision"] != float64(2) {
		t.Fatalf("PUT rename: %d %s", code, rec.Body.String())
	}
	code, out, _ = c.do(http.MethodPut, "/api/v1/admin/owner-subjects/"+subA, `{"label":"Stale","expected_revision":1,"reason":"Stale write"}`)
	if code != http.StatusConflict || out["code"] != "enrollment_conflict" {
		t.Fatalf("stale rename: got %d %v, want 409 enrollment_conflict", code, out)
	}
	code, out, _ = c.do(http.MethodPut, "/api/v1/admin/owner-subjects/"+subA, `{"label":"Bad","expected_revision":2,"reason":"Extra","unknown":true}`)
	if code != http.StatusBadRequest || out["code"] != "invalid_request" {
		t.Fatalf("unknown field rename: got %d %v, want 400 invalid_request", code, out)
	}
	code, _, _ = c.do(http.MethodPut, "/api/v1/admin/owner-subjects/00000000-0000-4000-8000-999999999999", `{"label":"Missing","expected_revision":1,"reason":"Missing"}`)
	if code != http.StatusNotFound {
		t.Fatalf("unknown subject rename: got %d, want 404", code)
	}

	// 5. GET owner-subjects/overview aggregates devices, sessions, and tokenless shares in 1 manager RPC (no N+1).
	mu.Lock()
	inventoryCalls = 0
	mu.Unlock()
	code, _, rec = c.do(http.MethodGet, "/api/v1/admin/owner-subjects/overview", "")
	rawOverview := rec.Body.String()
	if code != http.StatusOK {
		t.Fatalf("GET owner-subjects/overview: %d %s", code, rawOverview)
	}
	mu.Lock()
	calls := inventoryCalls
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("overview should issue 1 manager RPC, got %d", calls)
	}
	if strings.Contains(rawOverview, "token") || strings.Contains(rawOverview, "public_url") {
		t.Fatalf("overview leaked token/url field: %s", rawOverview)
	}
	var ov struct {
		Subjects []struct {
			OwnerSubject string `json:"owner_subject"`
			Label        string `json:"label"`
			Revision     int64  `json:"revision"`
			Devices      []struct {
				CredentialID string `json:"credential_id"`
				Status       string `json:"status"`
			} `json:"devices"`
			Sessions []struct {
				MachineID   string `json:"machine_id"`
				MachineName string `json:"machine_name"`
				SessionID   string `json:"session_id"`
				Title       string `json:"title"`
			} `json:"sessions"`
			Shares []struct {
				ShareID string `json:"share_id"`
				Status  string `json:"status"`
			} `json:"shares"`
		} `json:"subjects"`
	}
	if err := json.Unmarshal([]byte(rawOverview), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(ov.Subjects) != 2 || ov.Subjects[0].Label != "Alice" || len(ov.Subjects[0].Devices) != 2 || len(ov.Subjects[0].Sessions) != 1 || len(ov.Subjects[0].Shares) != 1 {
		t.Fatalf("unexpected overview payload: %+v", ov)
	}
	if ov.Subjects[0].Sessions[0].MachineName != "Workstation" {
		t.Fatalf("expected MachineName=Workstation, got %+v", ov.Subjects[0].Sessions[0])
	}

	// 6. GET admin/sessions lists machine sessions with owner labels in 1 batch RPC, excluding Assistant sessions and supporting search.
	mu.Lock()
	inventoryCalls = 0
	mu.Unlock()
	code, _, rec = c.do(http.MethodGet, "/api/v1/admin/sessions?machine_id="+mid, "")
	if code != http.StatusOK {
		t.Fatalf("GET admin/sessions: %d %s", code, rec.Body.String())
	}
	mu.Lock()
	calls = inventoryCalls
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("admin/sessions should issue 1 manager RPC, got %d", calls)
	}
	var sessResp struct {
		Sessions []struct {
			SessionID             string  `json:"session_id"`
			Title                 string  `json:"title"`
			OwnerSubject          *string `json:"owner_subject"`
			OwnerLabel            string  `json:"owner_label"`
			ClaimCandidateSubject string  `json:"claim_candidate_subject"`
			ClaimCandidateLabel   string  `json:"claim_candidate_label"`
			ClaimRecordedAt       string  `json:"claim_recorded_at"`
		} `json:"sessions"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sessResp); err != nil {
		t.Fatalf("decode admin/sessions: %v", err)
	}
	if sessResp.Total != 3 || len(sessResp.Sessions) != 3 {
		t.Fatalf("expected 3 non-assistant sessions, got %+v", sessResp)
	}
	// Sorted by updated_at descending: sess-legacy (-1m), sess-pending (-3m), sess-owned (-5m).
	if sessResp.Sessions[0].SessionID != "sess-legacy" || sessResp.Sessions[0].OwnerSubject != nil || sessResp.Sessions[0].ClaimCandidateSubject != "" {
		t.Fatalf("expected plain unbound sess-legacy first, got %+v", sessResp.Sessions[0])
	}
	if sessResp.Sessions[1].SessionID != "sess-pending" || sessResp.Sessions[1].OwnerSubject != nil ||
		sessResp.Sessions[1].ClaimCandidateSubject != subA || sessResp.Sessions[1].ClaimCandidateLabel != "Alice" || sessResp.Sessions[1].ClaimRecordedAt == "" {
		t.Fatalf("expected pending-claim sess-pending with candidate label Alice second, got %+v", sessResp.Sessions[1])
	}
	if sessResp.Sessions[2].SessionID != "sess-owned" || sessResp.Sessions[2].OwnerLabel != "Alice" || sessResp.Sessions[2].ClaimCandidateSubject != "" {
		t.Fatalf("expected owned sess-owned with label Alice third, got %+v", sessResp.Sessions[2])
	}

	// Search filter (?q=legacy) narrows results.
	code, _, rec = c.do(http.MethodGet, "/api/v1/admin/sessions?machine_id="+mid+"&q=legacy", "")
	if code != http.StatusOK {
		t.Fatalf("GET admin/sessions?q=legacy: %d %s", code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sessResp); err != nil {
		t.Fatal(err)
	}
	if len(sessResp.Sessions) != 1 || sessResp.Sessions[0].SessionID != "sess-legacy" {
		t.Fatalf("expected search to match only sess-legacy, got %+v", sessResp)
	}

	// 7. shareRelay preserves 409 source_incomplete and source_unsupported on ownership-inspection.
	pgStore := setupTestDB(t)
	h.store = pgStore
	if err := h.initHubID(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pgStore.SaveBusIdentity(ctx, db.BusIdentity{ID: devicesOwner, Role: "manager", Name: "Manager"}, "mgr-hash"); err != nil {
		t.Fatal(err)
	}
	if _, err := pgStore.ShareRouting(ctx, h.hubID(), mid, devicesOwner); err != nil {
		t.Fatal(err)
	}
	c = signedIn(t, mux, lanAddr)
	for _, wantCode := range []string{"source_incomplete", "source_unsupported"} {
		mu.Lock()
		lastInspectMode = wantCode
		mu.Unlock()
		code, out, rec = c.do(http.MethodGet, "/api/v1/admin/sessions/"+mid+"/sess-legacy/ownership-inspection", "")
		if code != http.StatusConflict || out["code"] != wantCode {
			t.Fatalf("inspection %s: got %d %s, want 409 %s", wantCode, code, rec.Body.String(), wantCode)
		}
	}

	// 8. Member hub refuses all new endpoints with 409 member_hub.
	setTestMeshView(h, map[string]*viewHub{
		"center-1": {reachable: true, rec: &hubRecord{HubID: "center-1", Name: "Primary", Center: "center-1"}},
	})
	h.mesh.mu.Lock()
	h.mesh.running = true
	h.mesh.group = meshGroup{Center: "center-1", Term: 1}
	h.mesh.mu.Unlock()
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/admin/owner-subjects/overview", ""},
		{http.MethodPut, "/api/v1/admin/owner-subjects/" + subA, `{"label":"No","expected_revision":2,"reason":"Member test"}`},
		{http.MethodGet, "/api/v1/admin/sessions?machine_id=" + mid, ""},
	} {
		code, out, _ := c.do(tc.method, tc.path, tc.body)
		if code != http.StatusConflict || out["code"] != "member_hub" {
			t.Fatalf("member hub %s %s: got %d %v, want 409 member_hub", tc.method, tc.path, code, out)
		}
	}
}

func TestAdminOwnerSubjectRenameRealPostgres(t *testing.T) {
	ctx := context.Background()
	store := setupTestDB(t)
	h := newTestHub(t)
	h.store = store
	if err := h.initHubID(ctx); err != nil {
		t.Fatal(err)
	}
	h.admin.container = func() bool { return false }
	h.admin.prefixes = func() []ifacePrefix {
		return []ifacePrefix{{prefix: netip.MustParsePrefix(ip4(192, 168, 1, 0) + "/24")}}
	}
	mux := h.routes()
	c := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")

	code, subOut, rec := c.do(http.MethodPost, "/api/v1/admin/owner-subjects", `{"label":"Me","reason":"Create for rename test"}`)
	if code != http.StatusCreated {
		t.Fatalf("POST owner-subjects: %d %s", code, rec.Body.String())
	}
	subID, _ := subOut["owner_subject"].(string)

	code, renamedOut, rec := c.do(http.MethodPut, "/api/v1/admin/owner-subjects/"+subID, `{"label":"Owner One","expected_revision":1,"reason":"Rename in postgres test"}`)
	if code != http.StatusOK || renamedOut["label"] != "Owner One" || renamedOut["revision"] != float64(2) {
		t.Fatalf("PUT rename: %d %s", code, rec.Body.String())
	}

	code, _, rec = c.do(http.MethodGet, "/api/v1/admin/owner-subjects/overview", "")
	if code != http.StatusOK || !strings.Contains(rec.Body.String(), `"label":"Owner One"`) {
		t.Fatalf("GET overview after rename: %d %s", code, rec.Body.String())
	}
}
