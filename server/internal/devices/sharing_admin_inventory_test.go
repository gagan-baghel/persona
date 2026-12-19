package devices

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAdminSharingInventoryAuthAndBatch(t *testing.T) {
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

	const issuer = "inv-mgr-authority"
	const subA = "30000000-0000-4000-8000-000000000001"
	const subOther = "30000000-0000-4000-8000-000000000002"
	const machineA = "inv-mgr-box-a"
	const machineB = "inv-mgr-box-b"
	const sessOwned = "inv-mgr-sess-owned"
	const sessUnbound = "inv-mgr-sess-unbound"
	const sessOtherBox = "inv-mgr-sess-b"

	oA, err := store.AttributeSession(ctx, db.SessionShareOwnership{
		Machine: machineA, SessionID: sessOwned, Issuer: issuer,
		Subject: subA, Incarnation: "inc-a", Generation: "gen-a",
	}, "admin-hash", "Attributed for inventory test", "chk-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AttributeSession(ctx, db.SessionShareOwnership{
		Machine: machineB, SessionID: sessOtherBox, Issuer: issuer,
		Subject: subA, Incarnation: "inc-b", Generation: "gen-b",
	}, "admin-hash", "Attributed on box b", "chk-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AttributeSession(ctx, db.SessionShareOwnership{
		Machine: machineA, SessionID: "inv-mgr-sess-foreign", Issuer: "other-authority",
		Subject: subOther, Incarnation: "inc-f", Generation: "gen-f",
	}, "admin-hash", "Other authority", "chk-f"); err != nil {
		t.Fatal(err)
	}

	aA := devicewire.ShareAuthority{Issuer: issuer, Machine: machineA, Generation: "gen-a"}
	aB := devicewire.ShareAuthority{Issuer: issuer, Machine: machineB, Generation: "gen-b"}
	handle := make([]byte, 16)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}

	// Seed one active share, one expired share (stored with active=true, past expires_at), and one revoked share.
	const rawSecretToken = "SYNTHETIC_SECRET_TOKEN_NEVER_EXPOSED_1234567890"
	const secretHash = "1111111111111111111111111111111111111111111111111111111111111111"
	const expiredHash = "2222222222222222222222222222222222222222222222222222222222222222"
	now := time.Now().UTC()
	activeSealed := sealedShare{
		Owner: oA, Authority: aA,
		Meta: shareMetadata{
			ID: "share-active", Revision: 1, ContentVersion: 1,
			Future: true, Tools: false, Created: now.Add(-time.Hour), Updated: now.Add(-time.Hour),
			Expires: now.Add(48 * time.Hour), Status: "active", Publication: "live",
		},
	}
	activeSealed.Meta.Selection.Mode = "all"
	activeSealed.Meta.Selection.Count = 12
	expiredSealed := sealedShare{
		Owner: oA, Authority: aA,
		Meta: shareMetadata{
			ID: "share-expired", Revision: 1, ContentVersion: 1,
			Future: false, Tools: true, Created: now.Add(-72 * time.Hour), Updated: now.Add(-72 * time.Hour),
			Expires: now.Add(-time.Hour), Status: "active", Publication: "live",
		},
	}
	expiredSealed.Meta.Selection.Mode = "individual"
	expiredSealed.Meta.Selection.Count = 3

	if err := store.ShareTransaction(ctx, func(tx *db.ShareTx) error {
		if err := saveSealed(tx, db.ShareRow{ID: "share-active", Issuer: issuer, Subject: subA, Machine: machineA, Session: sessOwned, Hash: secretHash}, activeSealed); err != nil {
			return err
		}
		return saveSealed(tx, db.ShareRow{ID: "share-expired", Issuer: issuer, Subject: subA, Machine: machineA, Session: sessOwned, Hash: expiredHash}, expiredSealed)
	}); err != nil {
		t.Fatal(err)
	}

	d := New(Options{Store: store})
	d.cfg = devicewire.Config{
		ShareAuthorities:   map[string]devicewire.ShareAuthority{machineA: aA, machineB: aB},
		SharePublicOrigin:  "http://share.example.test:18661",
		ShareRoutingHandle: handle,
	}
	mA := &Machine{cfg: MachineConfig{ID: machineA, Name: "Workstation"}}
	mA.setSessions([]proto.Session{
		{MachineID: machineA, SessionID: sessOwned, Title: "Owned session title", Agent: "claude", Status: "idle", UpdatedAt: now.Add(-10 * time.Minute)},
		{MachineID: machineA, SessionID: sessUnbound, Title: "Unbound legacy session", Agent: "codex", Status: "idle", UpdatedAt: now.Add(-5 * time.Minute)},
		{MachineID: machineA, SessionID: "assistant-chat", Title: "Assistant main", Assistant: true, UpdatedAt: now},
	})
	d.mu.Lock()
	d.byID[machineA] = mA
	d.mu.Unlock()

	mux := d.Handler(http.NotFoundHandler())
	reqAs := func(c devicewire.Caller, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r = r.WithContext(devicewire.WithCaller(r.Context(), c))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	// Non-admin callers must be refused.
	for _, caller := range []devicewire.Caller{
		{},
		{Kind: devicewire.CallerKindAnonymous},
		{Kind: devicewire.CallerKindDevice, Issuer: issuer, OwnerSubject: subA, CredentialID: "dev-1", BindingRevision: 1, AdmissionID: "adm-1"},
	} {
		w := reqAs(caller, "/api/v1/admin/sharing/inventory")
		if w.Code != http.StatusForbidden {
			t.Fatalf("caller %+v: got %d, want 403", caller, w.Code)
		}
	}

	// Admin caller gets complete batch inventory without any token/hash leakage.
	adminCaller := devicewire.Caller{Kind: devicewire.CallerKindAdmin, Issuer: issuer, CredentialID: "admin-hash", AdmissionID: "adm-admin"}
	w := reqAs(adminCaller, "/api/v1/admin/sharing/inventory?include_shares=1")
	raw := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("admin inventory: %d %s", w.Code, raw)
	}
	if strings.Contains(raw, secretHash) || strings.Contains(raw, expiredHash) || strings.Contains(raw, rawSecretToken) || strings.Contains(raw, subOther) || strings.Contains(raw, "public_url") {
		t.Fatalf("inventory response leaked secret or foreign data: %s", raw)
	}
	var inv struct {
		Ownerships []struct {
			MachineID    string  `json:"machine_id"`
			SessionID    string  `json:"session_id"`
			Title        string  `json:"title"`
			OwnerSubject *string `json:"owner_subject"`
		} `json:"ownerships"`
		Shares []struct {
			ShareID           string `json:"share_id"`
			OwnerSubject      string `json:"owner_subject"`
			SessionTitle      string `json:"session_title"`
			Status            string `json:"status"`
			PublicationStatus string `json:"publication_status"`
			SelectionCount    int    `json:"selection_count"`
		} `json:"shares"`
	}
	if err := json.Unmarshal([]byte(raw), &inv); err != nil {
		t.Fatalf("decode inventory: %v (%s)", err, raw)
	}
	if len(inv.Ownerships) != 2 {
		t.Fatalf("expected 2 ownerships, got %d: %+v", len(inv.Ownerships), inv.Ownerships)
	}
	var foundOwned bool
	for _, o := range inv.Ownerships {
		if o.SessionID == sessOwned && o.Title == "Owned session title" && o.OwnerSubject != nil && *o.OwnerSubject == subA {
			foundOwned = true
		}
	}
	if !foundOwned {
		t.Fatalf("owned session title not enriched: %+v", inv.Ownerships)
	}
	if len(inv.Shares) != 2 {
		t.Fatalf("expected 2 shares, got %d: %+v", len(inv.Shares), inv.Shares)
	}
	shareByID := map[string]string{}
	for _, sh := range inv.Shares {
		shareByID[sh.ShareID] = sh.Status + "/" + sh.PublicationStatus
		if sh.SessionTitle != "Owned session title" {
			t.Errorf("share %s session_title=%q, want Owned session title", sh.ShareID, sh.SessionTitle)
		}
	}
	if shareByID["share-active"] != "active/live" || shareByID["share-expired"] != "expired/frozen" {
		t.Fatalf("unexpected share status computation: %+v", shareByID)
	}

	// Machine-scoped query omits shares and excludes assistant sessions from live list.
	w = reqAs(adminCaller, "/api/v1/admin/sharing/inventory?machine_id="+machineA+"&include_shares=0")
	if w.Code != http.StatusOK {
		t.Fatalf("machine-scoped inventory: %d %s", w.Code, w.Body.String())
	}
	var mInv struct {
		Ownerships []struct {
			MachineID string `json:"machine_id"`
			SessionID string `json:"session_id"`
		} `json:"ownerships"`
		Sessions []struct {
			SessionID    string  `json:"session_id"`
			Title        string  `json:"title"`
			OwnerSubject *string `json:"owner_subject"`
		} `json:"sessions"`
		Shares []json.RawMessage `json:"shares"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &mInv); err != nil {
		t.Fatalf("decode machine inventory: %v", err)
	}
	if len(mInv.Ownerships) != 1 || mInv.Ownerships[0].SessionID != sessOwned {
		t.Fatalf("machine ownerships filter mismatch: %+v", mInv.Ownerships)
	}
	if len(mInv.Sessions) != 2 {
		t.Fatalf("expected 2 non-assistant sessions on machineA, got %+v", mInv.Sessions)
	}
	if len(mInv.Shares) != 0 {
		t.Fatalf("include_shares=0 should omit shares, got %d", len(mInv.Shares))
	}
}
