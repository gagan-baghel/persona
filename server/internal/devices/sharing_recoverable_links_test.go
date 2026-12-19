package devices

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantshare"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/secretkey"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestShareEncryptedStorageAndOwnerOnlyRecovery(t *testing.T) {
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

	keyPath := filepath.Join(t.TempDir(), "secret.key")
	owner := db.SessionShareOwnership{
		Machine:     "rec-machine-" + t.Name(),
		SessionID:   "rec-session-agent",
		Issuer:      "rec-issuer-" + t.Name(),
		Subject:     "21000000-0000-4000-8000-000000000001",
		Incarnation: "rec-inc",
		Generation:  "rec-gen",
	}
	owner, err = store.AttributeSession(ctx, owner, "rec-admin", "Encrypted share link test", "rec-cp")
	if err != nil {
		t.Fatal(err)
	}
	auth := devicewire.ShareAuthority{Issuer: owner.Issuer, Machine: owner.Machine, Generation: owner.Generation}
	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	cfg := devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{owner.Machine: auth},
		SharePublicOrigin:  "https://share.example.com",
		ShareRoutingHandle: handle,
	}
	d := New(Options{Store: store, SecretKey: keyPath, ManagerID: "assistant"})
	d.cfg = cfg

	caller := devicewire.Caller{
		Kind:            devicewire.CallerKindDevice,
		Issuer:          owner.Issuer,
		OwnerSubject:    owner.Subject,
		CredentialID:    "rec-dev-1",
		BindingRevision: 1,
		AdmissionID:     "rec-adm-1",
	}
	other := caller
	other.OwnerSubject = "21000000-0000-4000-8000-000000000002"
	adminCaller := devicewire.Caller{
		Kind:         devicewire.CallerKindAdmin,
		Issuer:       owner.Issuer,
		CredentialID: "rec-admin-1",
		AdmissionID:  "rec-admin-adm",
	}
	anonCaller := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	asstAuth := devicewire.AssistantShareAuthority{
		Issuer:          wireids.HubID(owner.Issuer),
		Manager:         "assistant",
		OwnerSubject:    devicewire.OwnerSubjectID(owner.Subject),
		BindingRevision: 1,
	}

	snap := shareSnapshot{
		Machine: owner.Machine, Session: owner.SessionID, Owner: owner, Authority: auth,
		Version: "snap-ver-1", Expires: time.Now().Add(5 * time.Minute),
		Projection: devicewire.ShareProjection{
			Complete: true,
			Messages: []devicewire.ShareProjectionMessage{
				{Identity: "m1", Message: devicewire.PublicShareMessage{ID: "sel-1", Role: "user", Text: "Hello"}},
				{Identity: "m2", Message: devicewire.PublicShareMessage{ID: "sel-2", Role: "assistant", Text: "World"}},
			},
		},
	}
	asstSnap := assistantShareSnapshot{
		TargetKind: db.ShareTargetAssistant,
		Machine:    owner.Machine, Session: "rec-session-asst",
		ConversationRole: "ordinary", Title: "Assistant title",
		Owner:     db.SessionShareOwnership{Machine: owner.Machine, SessionID: "rec-session-asst", Issuer: owner.Issuer, Subject: owner.Subject},
		Authority: asstAuth, Version: "asst-snap-ver-1", Expires: time.Now().Add(5 * time.Minute),
		Frontier: assistantshare.Frontier{},
		Messages: []devicewire.ShareProjectionMessage{
			{Identity: "am1", Message: devicewire.PublicShareMessage{ID: "asel-1", Role: "user", Text: "Assistant Q"}},
			{Identity: "am2", Message: devicewire.PublicShareMessage{ID: "asel-2", Role: "assistant", Text: "Assistant A"}},
		},
	}
	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		if err := tx.PutObject("rec-snap", "snapshot", shareActor(caller), snap.Expires, snap); err != nil {
			return err
		}
		return tx.PutObject("rec-asst-snap", "snapshot", assistantShareActor(caller), asstSnap.Expires, asstSnap)
	}); err != nil {
		t.Fatal(err)
	}

	callOn := func(dev *Devices, c devicewire.Caller, aa *devicewire.AssistantShareAuthority, method, path string, body any) (int, map[string]any, string) {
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
		if aa != nil {
			rctx = devicewire.WithAssistantShareAuthority(rctx, *aa)
		}
		r = r.WithContext(rctx)
		w := httptest.NewRecorder()
		dev.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}

	// Create Agent share.
	code, prev, _ := callOn(d, caller, nil, "POST", "/api/v1/sessions/"+owner.Machine+"/"+owner.SessionID+"/share-preview",
		sharePolicy{Operation: "create", SnapshotID: "rec-snap", SnapshotVersion: snap.Version, Selection: &devicewire.ShareSelection{Mode: "all"}, Days: 3})
	if code != 200 {
		t.Fatalf("agent preview: %d %v", code, prev)
	}
	code, created, _ := callOn(d, caller, nil, "POST", "/api/v1/agent-shares", shareCreateRequest{
		RequestID: "21000000-0000-4000-8000-000000000101", Machine: owner.Machine, Session: owner.SessionID,
		SnapshotID: "rec-snap", SnapshotVersion: snap.Version, Selection: devicewire.ShareSelection{Mode: "all"}, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: 1, Preview: prev["preview_id"].(string)},
	})
	if code != 201 {
		t.Fatalf("agent create: %d %v", code, created)
	}
	agentURL := created["public_url"].(string)
	agentToken := strings.TrimPrefix(agentURL, cfg.SharePublicOrigin+"/share/")
	agentID := created["share"].(map[string]any)["share_id"].(string)

	// Create Assistant share.
	code, asstPrev, _ := callOn(d, caller, &asstAuth, "POST", "/api/v1/assistant-shares/conversations/"+owner.Machine+"/rec-session-asst/share-preview",
		sharePolicy{Operation: "create", SnapshotID: "rec-asst-snap", SnapshotVersion: asstSnap.Version, Selection: &devicewire.ShareSelection{Mode: "all"}, Days: 3})
	if code != 200 {
		t.Fatalf("assistant preview: %d %v", code, asstPrev)
	}
	code, asstCreated, _ := callOn(d, caller, &asstAuth, "POST", "/api/v1/assistant-shares", shareCreateRequest{
		RequestID: "21000000-0000-4000-8000-000000000102", Machine: owner.Machine, Session: "rec-session-asst",
		SnapshotID: "rec-asst-snap", SnapshotVersion: asstSnap.Version, Selection: devicewire.ShareSelection{Mode: "all"}, Days: 3,
		Ack: shareAck{Sensitive: true, Policy: 1, Preview: asstPrev["preview_id"].(string)},
	})
	if code != 201 {
		t.Fatalf("assistant create: %d %v", code, asstCreated)
	}
	asstURL := asstCreated["public_url"].(string)
	asstToken := strings.TrimPrefix(asstURL, cfg.SharePublicOrigin+"/share/")
	asstID := asstCreated["share"].(map[string]any)["share_id"].(string)

	// 1. Verify encrypted at-rest storage: no plaintext token in any DB column, decrypts via secret.key.
	for _, tc := range []struct {
		id, token string
	}{
		{agentID, agentToken},
		{asstID, asstToken},
	} {
		var tokenHash, tokenSealed, headerText, bodyText string
		if err := store.QueryRow(ctx,
			`SELECT token_hash, token_sealed, header::text, body::text FROM agent_shares WHERE id = $1`, tc.id,
		).Scan(&tokenHash, &tokenSealed, &headerText, &bodyText); err != nil {
			t.Fatalf("select %s: %v", tc.id, err)
		}
		if tokenSealed == "" {
			t.Fatalf("%s: token_sealed is empty", tc.id)
		}
		if strings.Contains(tokenSealed, tc.token) || strings.Contains(headerText, tc.token) || strings.Contains(bodyText, tc.token) || tokenHash == tc.token || strings.Contains(headerText, "public_url") || strings.Contains(bodyText, "public_url") {
			t.Fatalf("%s: plaintext token or public_url stored in database", tc.id)
		}
		plain, err := secretkey.New(keyPath).Open(tokenSealed)
		if err != nil || plain != tc.token {
			t.Fatalf("%s: sealed token did not decrypt to original token: err=%v match=%v", tc.id, err, plain == tc.token)
		}
	}

	// 2. Verify recovery across restart (fresh Devices instance with same SecretKey) on list, detail, and PATCH.
	restarted := New(Options{Store: store, SecretKey: keyPath, ManagerID: "assistant"})
	restarted.cfg = cfg

	code, listOut, _ := callOn(restarted, caller, nil, "GET", "/api/v1/agent-shares?machine="+owner.Machine+"&session_id="+owner.SessionID, nil)
	if code != 200 {
		t.Fatalf("agent list: %d", code)
	}
	shares := listOut["shares"].([]any)
	if len(shares) != 1 || shares[0].(map[string]any)["public_url"] != agentURL {
		t.Fatalf("agent list did not return expected public_url: %v", listOut)
	}
	code, detailOut, _ := callOn(restarted, caller, nil, "GET", "/api/v1/agent-shares/"+agentID, nil)
	if code != 200 || detailOut["share"].(map[string]any)["public_url"] != agentURL {
		t.Fatalf("agent detail did not return public_url: %d %v", code, detailOut)
	}
	earlier := time.Now().UTC().Add(12 * time.Hour)
	code, patchOut, _ := callOn(restarted, caller, nil, "PATCH", "/api/v1/agent-shares/"+agentID, sharePatchRequest{Revision: 1, Expires: &earlier})
	if code != 200 || patchOut["share"].(map[string]any)["public_url"] != agentURL {
		t.Fatalf("agent patch did not preserve/return public_url: %d %v", code, patchOut)
	}

	// Assistant share list, detail, PATCH.
	code, asstList, _ := callOn(restarted, caller, &asstAuth, "GET", "/api/v1/assistant-shares?machine="+owner.Machine+"&session_id=rec-session-asst", nil)
	if code != 200 {
		t.Fatalf("assistant list: %d", code)
	}
	aShares := asstList["shares"].([]any)
	if len(aShares) != 1 || aShares[0].(map[string]any)["public_url"] != asstURL {
		t.Fatalf("assistant list did not return public_url: %v", asstList)
	}
	code, asstDetail, _ := callOn(restarted, caller, &asstAuth, "GET", "/api/v1/assistant-shares/"+asstID, nil)
	if code != 200 || asstDetail["share"].(map[string]any)["public_url"] != asstURL {
		t.Fatalf("assistant detail did not return public_url: %d %v", code, asstDetail)
	}
	code, asstPatch, _ := callOn(restarted, caller, &asstAuth, "PATCH", "/api/v1/assistant-shares/"+asstID, sharePatchRequest{Revision: 1, Expires: &earlier})
	if code != 200 || asstPatch["share"].(map[string]any)["public_url"] != asstURL {
		t.Fatalf("assistant patch did not return public_url: %d %v", code, asstPatch)
	}

	// 3. Other callers (different owner subject, admin, anonymous, system) cannot retrieve public_url or token.
	for _, tc := range []struct {
		name   string
		caller devicewire.Caller
		aa     *devicewire.AssistantShareAuthority
		method string
		path   string
		want   int
	}{
		{"other-list-agent", other, nil, "GET", "/api/v1/agent-shares", 200},
		{"other-get-agent", other, nil, "GET", "/api/v1/agent-shares/" + agentID, 404},
		{"other-link-agent", other, nil, "POST", "/api/v1/agent-shares/" + agentID + "/link", 404},
		{"other-list-asst", other, nil, "GET", "/api/v1/assistant-shares", 200},
		{"other-get-asst", other, nil, "GET", "/api/v1/assistant-shares/" + asstID, 404},
		{"other-link-asst", other, nil, "POST", "/api/v1/assistant-shares/" + asstID + "/link", 404},
		{"admin-list-agent", adminCaller, nil, "GET", "/api/v1/agent-shares", 403},
		{"admin-get-agent", adminCaller, nil, "GET", "/api/v1/agent-shares/" + agentID, 403},
		{"admin-inventory", adminCaller, nil, "GET", "/api/v1/admin/sharing/inventory", 200},
		{"anon-list-agent", anonCaller, nil, "GET", "/api/v1/agent-shares", 403},
		{"anon-get-agent", anonCaller, nil, "GET", "/api/v1/agent-shares/" + agentID, 403},
		{"system-list-agent", devicewire.Caller{Kind: devicewire.CallerKindSystem}, nil, "GET", "/api/v1/agent-shares", 403},
	} {
		got, _, raw := callOn(restarted, tc.caller, tc.aa, tc.method, tc.path, map[string]any{})
		if got != tc.want {
			t.Fatalf("%s: status = %d, want %d (body=%s)", tc.name, got, tc.want, raw)
		}
		if strings.Contains(raw, agentToken) || strings.Contains(raw, asstToken) || strings.Contains(raw, "public_url") {
			t.Fatalf("%s: leaked token or public_url", tc.name)
		}
	}

	// 4. Revoked share: never returned in list/detail, token_sealed cleared in DB, /link returns 404, public returns 404.
	code, _, _ = callOn(restarted, caller, nil, "DELETE", "/api/v1/agent-shares/"+agentID, map[string]any{"expected_revision": 2})
	if code != 200 {
		t.Fatalf("revoke agent share: %d", code)
	}
	for _, path := range []string{"/api/v1/agent-shares", "/api/v1/agent-shares/" + agentID} {
		code, _, raw := callOn(restarted, caller, nil, "GET", path, nil)
		if code != 200 || strings.Contains(raw, agentToken) || strings.Contains(raw, "public_url") {
			t.Fatalf("revoked agent share exposed URL on %s: %d", path, code)
		}
	}
	if code, _, _ := callOn(restarted, caller, nil, "POST", "/api/v1/agent-shares/"+agentID+"/link", map[string]any{}); code != 404 {
		t.Fatalf("revoked /link status = %d, want 404", code)
	}
	if code, _, _ := callOn(restarted, anonCaller, nil, "GET", "/api/public/agent-shares/"+agentToken, nil); code != 404 {
		t.Fatalf("revoked public status = %d, want 404", code)
	}
	var sealedAfterRevoke string
	if err := store.QueryRow(ctx, `SELECT token_sealed FROM agent_shares WHERE id = $1`, agentID).Scan(&sealedAfterRevoke); err != nil {
		t.Fatal(err)
	}
	if sealedAfterRevoke != "" {
		t.Fatal("token_sealed was not cleared on revoke")
	}

	// 5. Expired share: never returned in list/detail, /link returns 404, public returns 404.
	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		row, s, err := loadSealed(tx, asstID)
		if err != nil {
			return err
		}
		s.Meta.Expires = time.Now().UTC().Add(-time.Minute)
		return saveSealed(tx, row, s)
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/assistant-shares", "/api/v1/assistant-shares/" + asstID} {
		code, _, raw := callOn(restarted, caller, &asstAuth, "GET", path, nil)
		if code != 200 || strings.Contains(raw, asstToken) || strings.Contains(raw, "public_url") {
			t.Fatalf("expired assistant share exposed URL on %s: %d", path, code)
		}
	}
	if code, _, _ := callOn(restarted, caller, &asstAuth, "POST", "/api/v1/assistant-shares/"+asstID+"/link", map[string]any{}); code != 404 {
		t.Fatalf("expired /link status = %d, want 404", code)
	}
	if code, _, _ := callOn(restarted, anonCaller, nil, "GET", "/api/public/agent-shares/"+asstToken, nil); code != 404 {
		t.Fatalf("expired public status = %d, want 404", code)
	}
}

func TestLegacyHashOnlyShareIssuesAdditionalLinkKeepingOldWorking(t *testing.T) {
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

	keyPath := filepath.Join(t.TempDir(), "secret.key")
	owner := db.SessionShareOwnership{
		Machine:     "leg-machine-" + t.Name(),
		SessionID:   "leg-session-agent",
		Issuer:      "leg-issuer-" + t.Name(),
		Subject:     "22000000-0000-4000-8000-000000000001",
		Incarnation: "leg-inc",
		Generation:  "leg-gen",
	}
	owner, err = store.AttributeSession(ctx, owner, "leg-admin", "Legacy share test", "leg-cp")
	if err != nil {
		t.Fatal(err)
	}
	auth := devicewire.ShareAuthority{Issuer: owner.Issuer, Machine: owner.Machine, Generation: owner.Generation}
	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	d := New(Options{Store: store, SecretKey: keyPath, ManagerID: "assistant"})
	d.cfg = devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{owner.Machine: auth},
		SharePublicOrigin:  "https://share.example.com",
		ShareRoutingHandle: handle,
	}

	caller := devicewire.Caller{
		Kind:            devicewire.CallerKindDevice,
		Issuer:          owner.Issuer,
		OwnerSubject:    owner.Subject,
		CredentialID:    "leg-dev-1",
		BindingRevision: 1,
		AdmissionID:     "leg-adm-1",
	}
	other := caller
	other.OwnerSubject = "22000000-0000-4000-8000-000000000002"
	anon := devicewire.Caller{Kind: devicewire.CallerKindAnonymous}
	asstAuth := devicewire.AssistantShareAuthority{
		Issuer:          wireids.HubID(owner.Issuer),
		Manager:         "assistant",
		OwnerSubject:    devicewire.OwnerSubjectID(owner.Subject),
		BindingRevision: 1,
	}

	makeToken := func() string {
		raw := make([]byte, 48)
		copy(raw, handle)
		if _, err := rand.Read(raw[16:]); err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}

	oldAgentToken := makeToken()
	oldAsstToken := makeToken()
	now := time.Now().UTC()
	exp := now.Add(48 * time.Hour)

	agentShare := sealedShare{
		Owner:     owner,
		Authority: auth,
		Excluded:  map[string]bool{},
		Messages:  []devicewire.ShareProjectionMessage{{Identity: "m1", Message: devicewire.PublicShareMessage{ID: "p1", Role: "user", Text: "Legacy agent msg"}}},
		Meta: shareMetadata{
			ID: "legacy-agent-" + t.Name(), Revision: 1, ContentVersion: 1,
			Created: now, Updated: now, Expires: exp, Status: "active", Publication: "frozen",
		},
	}
	agentShare.Meta.Selection.Mode = "all"
	agentShare.Meta.Selection.Count = 1

	asstAuthCopy := asstAuth
	asstShare := sealedShare{
		TargetKind:         db.ShareTargetAssistant,
		ConversationRole:   "ordinary",
		ConversationTitle:  "Legacy assistant",
		AgentLabel:         "Persona",
		Owner:              db.SessionShareOwnership{Machine: owner.Machine, SessionID: "leg-session-asst", Issuer: owner.Issuer, Subject: owner.Subject},
		AssistantAuthority: &asstAuthCopy,
		Excluded:           map[string]bool{},
		Messages:           []devicewire.ShareProjectionMessage{{Identity: "am1", Message: devicewire.PublicShareMessage{ID: "ap1", Role: "user", Text: "Legacy assistant msg"}}},
		Meta: shareMetadata{
			ID: "legacy-asst-" + t.Name(), Revision: 1, ContentVersion: 1,
			Created: now, Updated: now, Expires: exp, Status: "active", Publication: "frozen",
		},
	}
	asstShare.Meta.Selection.Mode = "all"
	asstShare.Meta.Selection.Count = 1

	// Insert both shares with hash only (TokenSealed == "", SecondaryHash == "") simulating pre-change rows.
	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		if err := saveSealed(tx, db.ShareRow{
			ID: agentShare.Meta.ID, Issuer: owner.Issuer, Subject: owner.Subject,
			Machine: owner.Machine, Session: owner.SessionID, Hash: shareHash([]byte(oldAgentToken)),
		}, agentShare); err != nil {
			return err
		}
		return saveSealed(tx, db.ShareRow{
			ID: asstShare.Meta.ID, Issuer: owner.Issuer, Subject: owner.Subject,
			Machine: owner.Machine, Session: "leg-session-asst", Hash: shareHash([]byte(oldAsstToken)),
			TargetKind: db.ShareTargetAssistant,
		}, asstShare)
	}); err != nil {
		t.Fatal(err)
	}

	callOn := func(dev *Devices, c devicewire.Caller, aa *devicewire.AssistantShareAuthority, method, path string, body any) (int, map[string]any, string) {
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
		if aa != nil {
			rctx = devicewire.WithAssistantShareAuthority(rctx, *aa)
		}
		r = r.WithContext(rctx)
		w := httptest.NewRecorder()
		dev.Handler(http.NotFoundHandler()).ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}
	call := func(c devicewire.Caller, aa *devicewire.AssistantShareAuthority, method, path string, body any) (int, map[string]any, string) {
		return callOn(d, c, aa, method, path, body)
	}

	// Legacy shares start with no public_url in list/detail, while old links still read publicly.
	if code, _, raw := call(caller, nil, "GET", "/api/v1/agent-shares", nil); code != 200 || strings.Contains(raw, "public_url") {
		t.Fatalf("legacy agent list unexpectedly had public_url: %d %s", code, raw)
	}
	if code, _, raw := call(caller, &asstAuth, "GET", "/api/v1/assistant-shares", nil); code != 200 || strings.Contains(raw, "public_url") {
		t.Fatalf("legacy assistant list unexpectedly had public_url: %d %s", code, raw)
	}
	if code, _, raw := call(anon, nil, "GET", "/api/public/agent-shares/"+oldAgentToken, nil); code != 200 || !strings.Contains(raw, "Legacy agent msg") {
		t.Fatalf("legacy agent public read failed: %d", code)
	}
	if code, _, raw := call(anon, nil, "GET", "/api/public/agent-shares/"+oldAsstToken, nil); code != 200 || !strings.Contains(raw, "Legacy assistant msg") {
		t.Fatalf("legacy assistant public read failed: %d", code)
	}

	// Non-owner cannot issue a link for legacy shares.
	if code, _, _ := call(other, nil, "POST", "/api/v1/agent-shares/"+agentShare.Meta.ID+"/link", map[string]any{}); code != 404 {
		t.Fatalf("other subject /link agent = %d, want 404", code)
	}
	if code, _, _ := call(other, nil, "POST", "/api/v1/assistant-shares/"+asstShare.Meta.ID+"/link", map[string]any{}); code != 404 {
		t.Fatalf("other subject /link assistant = %d, want 404", code)
	}

	// Owner issues additional copyable links in one call with no prerequisite step.
	code, issuedAgent, _ := call(caller, nil, "POST", "/api/v1/agent-shares/"+agentShare.Meta.ID+"/link", map[string]any{})
	if code != 200 || issuedAgent["preserved_previous"] != true {
		t.Fatalf("issue legacy agent link: %d %v", code, issuedAgent)
	}
	newAgentURL := issuedAgent["public_url"].(string)
	newAgentToken := strings.TrimPrefix(newAgentURL, d.cfg.SharePublicOrigin+"/share/")
	if newAgentToken == oldAgentToken {
		t.Fatal("new agent token unexpectedly matched old token")
	}
	// Second call is idempotent and returns the same link.
	code, issuedAgentAgain, _ := call(caller, nil, "POST", "/api/v1/agent-shares/"+agentShare.Meta.ID+"/link", map[string]any{})
	if code != 200 || issuedAgentAgain["public_url"] != newAgentURL {
		t.Fatalf("idempotent agent /link mismatch: %d %v", code, issuedAgentAgain)
	}

	code, issuedAsst, _ := call(caller, &asstAuth, "POST", "/api/v1/assistant-shares/"+asstShare.Meta.ID+"/link", map[string]any{})
	if code != 200 || issuedAsst["preserved_previous"] != true {
		t.Fatalf("issue legacy assistant link: %d %v", code, issuedAsst)
	}
	newAsstURL := issuedAsst["public_url"].(string)
	newAsstToken := strings.TrimPrefix(newAsstURL, d.cfg.SharePublicOrigin+"/share/")
	code, issuedAsstAgain, _ := call(caller, &asstAuth, "POST", "/api/v1/assistant-shares/"+asstShare.Meta.ID+"/link", map[string]any{})
	if code != http.StatusOK || issuedAsstAgain["public_url"] != newAsstURL {
		t.Fatalf("idempotent assistant /link mismatch: status=%d", code)
	}

	// Both old and new tokens resolve publicly to the same share!
	for _, tok := range []string{oldAgentToken, newAgentToken} {
		if code, _, raw := call(anon, nil, "GET", "/api/public/agent-shares/"+tok, nil); code != 200 || !strings.Contains(raw, "Legacy agent msg") {
			t.Fatalf("public read failed for agent token after issuing additional link: %d", code)
		}
	}
	for _, tok := range []string{oldAsstToken, newAsstToken} {
		if code, _, raw := call(anon, nil, "GET", "/api/public/agent-shares/"+tok, nil); code != 200 || !strings.Contains(raw, "Legacy assistant msg") {
			t.Fatalf("public read failed for assistant token after issuing additional link: %d", code)
		}
	}

	// Owner list & detail now return the new copyable URL.
	if code, _, raw := call(caller, nil, "GET", "/api/v1/agent-shares", nil); code != 200 || !strings.Contains(raw, newAgentURL) {
		t.Fatalf("agent list missing newly issued URL: %d", code)
	}
	if code, _, raw := call(caller, &asstAuth, "GET", "/api/v1/assistant-shares", nil); code != 200 || !strings.Contains(raw, newAsstURL) {
		t.Fatalf("assistant list missing newly issued URL: %d", code)
	}

	changedHandle := bytes.Clone(handle)
	changedHandle[0] ^= 1
	for _, failure := range []struct {
		name, keyPath string
		handle        []byte
	}{
		{"wrong_key", filepath.Join(t.TempDir(), "secret.key"), handle},
		{"changed_handle", keyPath, changedHandle},
	} {
		broken := New(Options{Store: store, SecretKey: failure.keyPath, ManagerID: "assistant"})
		broken.cfg = d.cfg
		broken.cfg.ShareRoutingHandle = failure.handle
		for _, share := range []struct {
			kind, id, oldToken, additionalToken string
			authority                           *devicewire.AssistantShareAuthority
		}{
			{"agent", agentShare.Meta.ID, oldAgentToken, newAgentToken, nil},
			{"assistant", asstShare.Meta.ID, oldAsstToken, newAsstToken, &asstAuth},
		} {
			t.Run(failure.name+"/"+share.kind, func(t *testing.T) {
				readRow := func() db.ShareRow {
					t.Helper()
					var row db.ShareRow
					if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
						var err error
						row, err = tx.Share(share.id)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					return row
				}
				before := readRow()
				if before.SecondaryHash != shareHash([]byte(share.additionalToken)) || before.TokenSealed == "" {
					t.Fatal("missing previously issued link")
				}
				// Restore the fixture if the request mutates it, so each failure mode is independent.
				t.Cleanup(func() {
					if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error { return tx.SaveShare(before) }); err != nil {
						t.Error(err)
					}
				})
				path := "/api/v1/" + share.kind + "-shares/" + share.id
				if status, _, raw := callOn(broken, caller, share.authority, "GET", path, nil); status != http.StatusOK || strings.Contains(raw, "public_url") {
					t.Fatalf("owner detail should omit the unrecoverable URL: status=%d", status)
				}
				status, result, raw := callOn(broken, caller, share.authority, "POST", path+"/link", map[string]any{})
				if status != http.StatusConflict || result["code"] != "share_link_unrecoverable" {
					t.Errorf("issue link: status=%d code=%v preserved_previous=%v", status, result["code"], result["preserved_previous"])
				}
				if strings.Contains(raw, "public_url") || strings.Contains(raw, "preserved_previous") {
					t.Error("conflict returned link issuance fields")
				}
				after := readRow()
				if after.Hash != before.Hash || after.SecondaryHash != before.SecondaryHash || after.TokenSealed != before.TokenSealed {
					t.Error("issue link rewrote stored link credentials")
				}
				// Public reads under the original handle must still work even if owner recovery failed.
				for i, token := range []string{share.oldToken, share.additionalToken} {
					if status, _, _ := call(anon, nil, "GET", "/api/public/agent-shares/"+token, nil); status != http.StatusOK {
						t.Errorf("public read for original token %d: status=%d, want 200", i+1, status)
					}
				}
			})
		}
	}

	// Revoking the Agent share invalidates BOTH the original legacy link and the additional link.
	if code, _, _ := call(caller, nil, "DELETE", "/api/v1/agent-shares/"+agentShare.Meta.ID, map[string]any{"expected_revision": 1}); code != 200 {
		t.Fatalf("revoke legacy agent share: %d", code)
	}
	for _, tok := range []string{oldAgentToken, newAgentToken} {
		if code, _, _ := call(anon, nil, "GET", "/api/public/agent-shares/"+tok, nil); code != 404 {
			t.Fatalf("revoked legacy agent token still served: %d", code)
		}
	}

	// Expiring the Assistant share invalidates BOTH the original legacy link and the additional link.
	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		row, s, err := loadSealed(tx, asstShare.Meta.ID)
		if err != nil {
			return err
		}
		s.Meta.Expires = time.Now().UTC().Add(-time.Minute)
		return saveSealed(tx, row, s)
	}); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{oldAsstToken, newAsstToken} {
		if code, _, _ := call(anon, nil, "GET", "/api/public/agent-shares/"+tok, nil); code != 404 {
			t.Fatalf("expired legacy assistant token still served: %d", code)
		}
	}
}
