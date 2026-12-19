package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

type adminOwnerMemStore struct {
	*adminMemStore
	subjects map[string][]db.OwnerSubject
	bindings map[string]db.OwnerBinding
}

func newAdminOwnerMemStore() *adminOwnerMemStore {
	return &adminOwnerMemStore{
		adminMemStore: newAdminMemStore(),
		subjects:      map[string][]db.OwnerSubject{},
		bindings:      map[string]db.OwnerBinding{},
	}
}

func (s *adminOwnerMemStore) OwnerSubjects(_ context.Context, issuer string) ([]db.OwnerSubject, error) {
	return append([]db.OwnerSubject{}, s.subjects[issuer]...), nil
}

func (s *adminOwnerMemStore) CreateOwnerSubject(_ context.Context, issuer, label, _, _ string) (db.OwnerSubject, error) {
	sub := db.OwnerSubject{Subject: "00000000-0000-4000-8000-000000000101", Label: label, Revision: 1}
	s.subjects[issuer] = append(s.subjects[issuer], sub)
	return sub, nil
}

func (s *adminOwnerMemStore) OwnerBinding(_ context.Context, issuer, id string) (db.OwnerBinding, error) {
	if b, ok := s.bindings[id]; ok && b.Issuer == issuer {
		return b, nil
	}
	return db.OwnerBinding{CredentialID: id}, nil
}

func (s *adminOwnerMemStore) OwnerBindings(_ context.Context, issuer string) ([]db.OwnerBinding, error) {
	out := make([]db.OwnerBinding, 0, len(s.bindings))
	for _, b := range s.bindings {
		row := b
		if row.Issuer != issuer {
			row.Subject = nil
			row.Revision = 0
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *adminOwnerMemStore) EnrollOwner(_ context.Context, issuer, id, subject, _, _ string, expected int64) (db.OwnerBinding, error) {
	b := db.OwnerBinding{CredentialID: id, Subject: &subject, Revision: expected + 1, Issuer: issuer}
	s.bindings[id] = b
	return b, nil
}

func (s *adminOwnerMemStore) WithdrawOwner(_ context.Context, issuer, id, _, _ string, expected int64) (db.OwnerBinding, error) {
	b := s.bindings[id]
	b.Revision = expected + 1
	b.Revoked = true
	b.Issuer = issuer
	s.bindings[id] = b
	return b, nil
}

func (s *adminOwnerMemStore) AdmitOwner(context.Context, string, string) (db.OwnerBinding, func(), error) {
	return db.OwnerBinding{}, func() {}, db.ErrOwnerAdmission
}

func TestAdminDevicesListIncludesSharingOwnerAndPreservesAuth(t *testing.T) {
	h, _, mux := adminTestHub(t)
	store := newAdminOwnerMemStore()
	h.store = store
	h.public.id = "00000000-0000-4000-8000-000000000010"

	subID := "00000000-0000-4000-8000-000000000099"
	foreignSub := "00000000-0000-4000-8000-000000000088"
	revokedAt := time.Now().Add(-time.Hour)
	store.devices = []db.DeviceToken{
		{ID: "dev_enrolled", Name: "iPhone", Kind: "phone", Role: "full"},
		{ID: "dev_eligible", Name: "Browser", Kind: "other", Role: "full"},
		{ID: "dev_watch", Name: "Watch", Kind: "watch", Role: "answer"},
		{ID: "dev_link", Name: "Desktop Link", Kind: "link", Role: "link"},
		{ID: "dev_peer", Name: "Peer Hub", Kind: "peer", Role: "full"},
		{ID: "dev_ext", Name: "Extension", Kind: "extension", Role: "full"},
		{ID: "dev_pair", Name: "Pair", Kind: "pair", Role: "full"},
		{ID: "dev_master", Name: "Master", Kind: "master", Role: "full"},
		{ID: "dev_readonly", Name: "Readonly", Kind: "readonly", Role: "readonly"},
		{ID: "dev_foreign", Name: "Migrated", Kind: "phone", Role: "full"},
		{ID: "dev_revoked", Name: "Lost Phone", Kind: "phone", Role: "full", RevokedAt: &revokedAt},
	}
	store.bindings["dev_enrolled"] = db.OwnerBinding{CredentialID: "dev_enrolled", Subject: &subID, Revision: 1, Issuer: h.public.id}
	store.bindings["dev_foreign"] = db.OwnerBinding{CredentialID: "dev_foreign", Subject: &foreignSub, Revision: 1, Issuer: "other-hub-authority"}

	// Unauthenticated request must still be rejected.
	r := httptest.NewRequest(http.MethodGet, "/api/v1/admin/devices", nil)
	r.RemoteAddr = ip4(192, 168, 1, 20) + ":1"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/v1/admin/devices: got %d, want 401", w.Code)
	}

	// Authenticated admin on center hub gets sharing_owner on every device.
	c := signedIn(t, mux, ip4(192, 168, 1, 20)+":1")
	code, _, rec := c.do(http.MethodGet, "/api/v1/admin/devices", "")
	raw := rec.Body.String()
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/devices: %d %s", code, raw)
	}
	var resp struct {
		Devices []struct {
			ID           string `json:"id"`
			SharingOwner *struct {
				Subject          *string `json:"owner_subject"`
				Revision         int64   `json:"binding_revision"`
				Revoked          bool    `json:"revoked"`
				Enrollable       bool    `json:"enrollable"`
				IneligibleReason string  `json:"ineligible_reason"`
			} `json:"sharing_owner"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, raw)
	}
	byID := map[string]int{}
	for i, d := range resp.Devices {
		byID[d.ID] = i
	}
	check := func(id string, wantSubject string, wantRev int64, wantRevoked, wantEnrollable bool, wantReason string) {
		t.Helper()
		idx, ok := byID[id]
		if !ok {
			t.Fatalf("missing device %s", id)
		}
		got := resp.Devices[idx].SharingOwner
		if got == nil {
			t.Fatalf("%s: sharing_owner is nil", id)
		}
		gotSub := ""
		if got.Subject != nil {
			gotSub = *got.Subject
		}
		if gotSub != wantSubject || got.Revision != wantRev || got.Revoked != wantRevoked || got.Enrollable != wantEnrollable || got.IneligibleReason != wantReason {
			t.Errorf("%s: got {sub=%q rev=%d revoked=%v enrollable=%v reason=%q}, want {sub=%q rev=%d revoked=%v enrollable=%v reason=%q}",
				id, gotSub, got.Revision, got.Revoked, got.Enrollable, got.IneligibleReason,
				wantSubject, wantRev, wantRevoked, wantEnrollable, wantReason)
		}
	}
	check("dev_enrolled", subID, 1, false, false, "")
	check("dev_eligible", "", 0, false, true, "")
	check("dev_watch", "", 0, false, false, "answer_only_credential")
	check("dev_link", "", 0, false, false, "link_credential")
	check("dev_peer", "", 0, false, false, "peer_credential")
	check("dev_ext", "", 0, false, false, "extension_credential")
	check("dev_pair", "", 0, false, false, "pair_credential")
	check("dev_master", "", 0, false, false, "master_credential")
	check("dev_readonly", "", 0, false, false, "restricted_credential")
	check("dev_foreign", "", 0, false, false, "other_authority")
	check("dev_revoked", "", 0, true, false, "revoked")
	if strings.Contains(raw, foreignSub) {
		t.Fatalf("response leaked foreign authority owner_subject")
	}

	// Member hub must still refuse with 409 member_hub.
	setTestMeshView(h, map[string]*viewHub{
		"center-1": {
			reachable: true,
			rec:       &hubRecord{HubID: "center-1", Name: "Primary", Center: "center-1"},
		},
	})
	h.mesh.mu.Lock()
	h.mesh.running = true
	h.mesh.group = meshGroup{Center: "center-1", Term: 1}
	h.mesh.mu.Unlock()
	code, out, _ := c.do(http.MethodGet, "/api/v1/admin/devices", "")
	if code != http.StatusConflict || out["code"] != "member_hub" {
		t.Fatalf("member hub GET /api/v1/admin/devices: got %d %v, want 409 member_hub", code, out)
	}
}

func TestAdminDevicesSharingOwnerRealPostgres(t *testing.T) {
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

	for _, tok := range []db.DeviceToken{
		{ID: "pg_phone", Name: "Phone", Kind: "phone", Role: "full"},
		{ID: "pg_watch", Name: "Watch", Kind: "watch", Role: "answer"},
	} {
		if err := store.CreateDeviceToken(ctx, tok, hashToken(tok.ID+"-tok")); err != nil {
			t.Fatal(err)
		}
	}

	// Create owner subject through admin API (requires CSRF).
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/owner-subjects", strings.NewReader(`{"label":"Me","reason":"Test"}`))
	req.RemoteAddr = ip4(192, 168, 1, 20) + ":1"
	req.Header.Set("Content-Type", "application/json")
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST owner-subjects without CSRF: got %d, want 403", w.Code)
	}

	code, subOut, rec := c.do(http.MethodPost, "/api/v1/admin/owner-subjects", `{"label":"Me","reason":"Created from admin Devices page"}`)
	if code != http.StatusCreated {
		t.Fatalf("POST owner-subjects: %d %s", code, rec.Body.String())
	}
	subID, _ := subOut["owner_subject"].(string)
	if subID == "" {
		t.Fatalf("missing owner_subject: %v", subOut)
	}

	code, _, rec = c.do(http.MethodPut, "/api/v1/admin/devices/pg_phone/owner", `{"owner_subject":"`+subID+`","expected_revision":0,"reason":"Enrolled from admin Devices page"}`)
	if code != http.StatusOK {
		t.Fatalf("PUT device owner: %d %s", code, rec.Body.String())
	}

	code, _, rec = c.do(http.MethodGet, "/api/v1/admin/devices", "")
	raw := rec.Body.String()
	if code != http.StatusOK {
		t.Fatalf("GET devices: %d %s", code, raw)
	}
	if !strings.Contains(raw, `"owner_subject":"`+subID+`"`) || !strings.Contains(raw, `"ineligible_reason":"answer_only_credential"`) {
		t.Fatalf("unexpected devices payload: %s", raw)
	}

	// Withdraw sharing enrollment atomically revokes the credential.
	code, _, rec = c.do(http.MethodDelete, "/api/v1/admin/devices/pg_phone/owner", `{"expected_revision":1,"reason":"Withdrawn from admin Devices page"}`)
	if code != http.StatusOK {
		t.Fatalf("DELETE device owner: %d %s", code, rec.Body.String())
	}
	code, _, rec = c.do(http.MethodGet, "/api/v1/admin/devices", "")
	raw = rec.Body.String()
	if code != http.StatusOK || !strings.Contains(raw, `"revoked":true`) {
		t.Fatalf("expected revoked binding after withdrawal: %d %s", code, raw)
	}
}
