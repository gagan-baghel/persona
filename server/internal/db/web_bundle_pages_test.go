package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func webBundleDevice(t *testing.T, d *DB, name string, enroll bool) devicewire.Caller {
	t.Helper()
	ctx := context.Background()
	const issuer = "fixture-hub"
	owner, err := d.CreateOwnerSubject(ctx, issuer, "Fixture owner", "fixture-admin", "Test enrollment")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CreateDeviceToken(ctx, DeviceToken{ID: name, Name: "Fixture device", Role: "full", Kind: "ios"}, name+"-hash"); err != nil {
		t.Fatal(err)
	}
	c := devicewire.Caller{Kind: devicewire.CallerKindDevice, CredentialID: devicewire.CredentialID(name), Issuer: issuer,
		OwnerSubject: owner.Subject, BindingRevision: 1, AdmissionID: "fixture-admission"}
	if enroll {
		if _, err := d.EnrollOwner(ctx, issuer, name, owner.Subject, "fixture-admin", "Test enrollment", 0); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func webBundleSnapshot(owner, manager string) extwire.PageSnapshot {
	return extwire.PageSnapshot{
		Identity: extwire.PageSnapshotIdentity{PageSnapshotRef: extwire.PageSnapshotRef{
			Owner: owner, Manager: manager, ExtensionID: "sample-extension", PageID: "sample-page",
		}, InstallID: "install-one"},
		Tier: extwire.WebBundlePrivileged, Digest: extwire.PageDigest(strings.Repeat("a", 64)), Entry: "index.html",
		ConsentDigest: extwire.PageDigest(strings.Repeat("e", 64)), Provenance: extwire.WebBundleUnsigned,
		Files:                 []extwire.PageSnapshotFile{{Path: "index.html", SHA256: "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", Bytes: 5}},
		ActionContract:        extwire.NewPageActionContract([]string{"preview"}),
		BackendArtifactDigest: extwire.PageDigest(strings.Repeat("c", 64)),
	}
}

func publishWebBundle(t *testing.T, d *DB, c devicewire.Caller, s extwire.PageSnapshot) extwire.PageSnapshotActivation {
	t.Helper()
	out, err := webBundleCommand(d, c, s, extwire.PageSnapshotActivation{}, extwire.WebBundleQuery)
	if err != nil {
		t.Fatal(err)
	}
	a := extwire.PageSnapshotActivation{PageRevision: out.Status.PageRevision}
	err = d.pool.QueryRow(t.Context(), `SELECT activation_id FROM web_bundle_pages WHERE `+webBundlePageKey, webBundlePageArgs(s.Identity.PageSnapshotRef)...).Scan(&a.ActivationID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func webBundleCommand(d *DB, c devicewire.Caller, s extwire.PageSnapshot, a extwire.PageSnapshotActivation, op extwire.WebBundleOperation) (extwire.WebBundleOwnerReply, error) {
	out, _, err := d.WebBundleOwnerCommand(context.Background(), c, s.Identity.PageSnapshotRef, &s, op, extwire.WebBundleIntent{
		PageRevision: a.PageRevision, Digest: s.Digest,
	})
	return out, err
}

func TestWebBundleSingleOwnerAdmissionRechecked(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	const issuer, device, hash = "personal-hub", "browser-device", "fixture-device-hash"
	if err := d.CreateDeviceToken(ctx, DeviceToken{ID: device, Role: "full", Kind: "web", Name: "Fixture browser"}, hash); err != nil {
		t.Fatal(err)
	}
	caller, err := d.AdmitWebBundleOwner(ctx, issuer, device, hash)
	if err != nil {
		t.Fatal(err)
	}
	master, err := d.AdmitWebBundleOwner(ctx, issuer, "", "")
	if err != nil || caller.OwnerSubject != "hub:"+issuer || master.OwnerSubject != caller.OwnerSubject {
		t.Fatalf("personal subject for both credentials: device %q, master %q, error %v", caller.OwnerSubject, master.OwnerSubject, err)
	}
	s := webBundleSnapshot(caller.OwnerSubject, "assistant")
	a := publishWebBundle(t, d, caller, s)
	o, err := webBundleCommand(d, caller, s, a, extwire.WebBundleAuthorize)
	if err != nil || o.Status.Grant == nil {
		t.Fatalf("authorize: %+v %v", o, err)
	}
	use := extwire.WebBundleUse{Identity: s.Identity, SourceRevision: s.SourceRevision, WebBundleInstance: o.Status.Instance()}
	if err := d.CheckWebBundleUse(ctx, use); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ update, name string }{
		{`UPDATE device_tokens SET kind='link' WHERE id=$1`, "credential kind changed"},
		{`UPDATE device_tokens SET kind='web',expires_at=clock_timestamp() WHERE id=$1`, "credential expired"},
		{`UPDATE device_tokens SET expires_at=NULL,revoked_at=clock_timestamp() WHERE id=$1`, "credential revoked"},
	} {
		if _, err := d.pool.Exec(ctx, tc.update, device); err != nil {
			t.Fatal(err)
		}
		if _, err := webBundleCommand(d, caller, s, a, extwire.WebBundleQuery); !errors.Is(err, ErrOwnerAdmission) {
			t.Fatalf("stale admission after %s: %v", tc.name, err)
		}
	}
	const liveDevice, liveHash = "second-browser", "second-device-hash"
	if err := d.CreateDeviceToken(ctx, DeviceToken{ID: liveDevice, Role: "full", Kind: "web", Name: "Fixture browser"}, liveHash); err != nil {
		t.Fatal(err)
	}
	live, err := d.AdmitWebBundleOwner(ctx, issuer, liveDevice, liveHash)
	if err != nil {
		t.Fatal(err)
	}

	enrollment, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer enrollment.Rollback(ctx)
	if _, err := enrollment.Exec(ctx, `INSERT INTO owner_subjects(issuer,label) VALUES($1,'Fixture owner')`, issuer); err != nil {
		t.Fatal(err)
	}
	// An in-flight first enrollment must serialize with a command holding the prior Hub admission.
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '100ms'`); err != nil {
			return err
		}
		return lockWebBundleOwner(ctx, tx, master, s.Identity.Owner)
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "55P03" {
		t.Fatalf("the command did not wait on enrollment: %v", err)
	}
	if err := enrollment.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, prior := range []devicewire.Caller{live, master} {
		if _, err := webBundleCommand(d, prior, s, a, extwire.WebBundleRevoke); !errors.Is(err, ErrOwnerAdmission) {
			t.Fatalf("personal admission survived enrollment: %v", err)
		}
	}
	if err := d.CheckWebBundleUse(ctx, use); !errors.Is(err, ErrOwnerAdmission) {
		t.Fatalf("personal lease survived enrollment: %v", err)
	}
}

func TestWebBundleGrantIsBoundAndAtomic(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	owner := webBundleDevice(t, d, "owner-device", true)
	unbound := webBundleDevice(t, d, "unbound-device", false)
	unbound.OwnerSubject = owner.OwnerSubject
	other := webBundleDevice(t, d, "other-device", true)
	s := webBundleSnapshot(owner.OwnerSubject, "assistant")
	const legacyContract = `{"allowed_actions":["preview"]}`
	if err := json.Unmarshal([]byte(legacyContract), &s.ActionContract); err != nil {
		t.Fatal(err)
	}
	a := publishWebBundle(t, d, owner, s)
	for _, caller := range []devicewire.Caller{unbound, other} {
		if _, err := webBundleCommand(d, caller, s, a, extwire.WebBundleAuthorize); !errors.Is(err, ErrOwnerAdmission) {
			t.Fatalf("non-owner %s: %v", caller.CredentialID, err)
		}
	}
	status, err := webBundleCommand(d, owner, s, a, extwire.WebBundleQuery)
	if err != nil || status.Status.State != extwire.WebBundlePendingOwner || status.Status.Grant != nil {
		t.Fatalf("page enabled without owner authorization: %+v %v", status.Status, err)
	}
	var wg sync.WaitGroup
	results := make(chan extwire.WebBundleGrantID, 6)
	for range cap(results) {
		wg.Go(func() {
			g, err := webBundleCommand(d, owner, s, a, extwire.WebBundleAuthorize)
			if err != nil || g.Status.State != extwire.WebBundleEnabled || g.Status.Grant == nil {
				t.Errorf("authorize concurrently: %+v %v", g.Status, err)
				return
			}
			results <- g.Status.Grant.ID
		})
	}
	wg.Wait()
	close(results)
	var grant extwire.WebBundleGrantID
	for id := range results {
		if grant != "" && grant != id {
			t.Fatalf("duplicate authorization created %s and %s", grant, id)
		}
		grant = id
	}
	use := extwire.WebBundleUse{Identity: s.Identity, WebBundleInstance: extwire.WebBundleInstance{
		WebBundleIntent: status.Status.WebBundleIntent, ActivationID: status.Status.ActivationID,
		GrantID: grant, BackendArtifactDigest: status.Status.BackendArtifactDigest,
	}}
	if err := d.CheckWebBundleUse(ctx, use); err != nil {
		t.Fatal(err)
	}
	revoked, err := webBundleCommand(d, owner, s, a, extwire.WebBundleRevoke)
	if err != nil || revoked.Status.State != extwire.WebBundlePendingOwner || revoked.Status.PageRevision == a.PageRevision {
		t.Fatalf("revoked state: %+v %v", revoked.Status, err)
	}
	if err := d.CheckWebBundleUse(ctx, use); !errors.Is(err, ErrWebBundleStale) {
		t.Fatalf("old instance/confirmation after revoke: %v", err)
	}
	if _, err := webBundleCommand(d, owner, s, a, extwire.WebBundleAuthorize); !errors.Is(err, ErrWebBundleStale) {
		t.Fatalf("delayed click after revoke: %v", err)
	}
	a.PageRevision = revoked.Status.PageRevision
	newGrant, err := webBundleCommand(d, owner, s, a, extwire.WebBundleAuthorize)
	if err != nil || newGrant.Status.Grant == nil || newGrant.Status.Grant.ID == grant {
		t.Fatalf("fresh authorization: %+v %v", newGrant.Status, err)
	}
	use.PageRevision = a.PageRevision
	if err := d.CheckWebBundleUse(ctx, use); !errors.Is(err, ErrWebBundleStale) {
		t.Fatalf("old confirmation with refreshed revision: %v", err)
	}
}

func TestWebBundleActivationFencesRollbackAndReinstall(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	owner := webBundleDevice(t, d, "owner-device", true)
	s := webBundleSnapshot(owner.OwnerSubject, "assistant")
	a := publishWebBundle(t, d, owner, s)
	o, err := webBundleCommand(d, owner, s, a, extwire.WebBundleAuthorize)
	if err != nil || o.Status.Grant == nil {
		t.Fatalf("initial grant: %+v %v", o, err)
	}
	use := extwire.WebBundleUse{Identity: s.Identity, WebBundleInstance: o.Status.Instance()}
	other := s
	other.Identity.Manager = "other-manager"
	otherActivation := publishWebBundle(t, d, owner, other)
	if got, err := webBundleCommand(d, owner, other, otherActivation, extwire.WebBundleQuery); err != nil || got.Status.Grant != nil {
		t.Fatalf("cross-manager grant: %v", err)
	}
	upgrade := s
	upgrade.Digest = extwire.PageDigest(strings.Repeat("b", 64))
	upgrade.BackendArtifactDigest = extwire.PageDigest(strings.Repeat("d", 64))
	publishWebBundle(t, d, owner, upgrade)
	if err := d.CheckWebBundleUse(ctx, use); !errors.Is(err, ErrWebBundleStale) {
		t.Fatalf("upgrade left an old instance open: %v", err)
	}
	rollback := publishWebBundle(t, d, owner, s)
	if got, err := webBundleCommand(d, owner, s, rollback, extwire.WebBundleQuery); err != nil || got.Status.Grant == nil || got.Status.Grant.ID == use.GrantID {
		t.Fatalf("rollback did not rotate the grant: %+v %v", got.Status, err)
	}
	if _, err := d.PruneWebBundleInstallation(ctx, s.Identity.Manager, extwire.WebBundleInstallation{ExtensionID: s.Identity.ExtensionID}); err != nil {
		t.Fatal(err)
	}
	s.Identity.InstallID = "install-two"
	reinstall := publishWebBundle(t, d, owner, s)
	if got, err := webBundleCommand(d, owner, s, reinstall, extwire.WebBundleQuery); err != nil || got.Status.Grant != nil {
		t.Fatalf("reinstall resurrected a prior grant: %v", err)
	}
	if err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		_, err := retireWebBundlePage(ctx, tx, s.Identity.PageSnapshotRef, rollback.ActivationID)
		return err
	}); !errors.Is(err, ErrWebBundleStale) {
		t.Fatalf("late uninstall affected replacement: %v", err)
	}
	var history int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM web_bundle_grants WHERE id=$1 AND revoked_at IS NOT NULL`, use.GrantID).Scan(&history); err != nil || history != 1 {
		t.Fatalf("historical grant lost: count %d, error %v", history, err)
	}
}
