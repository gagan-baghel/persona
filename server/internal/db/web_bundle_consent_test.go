package db

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestWebBundleConsentMigration(t *testing.T) {
	t.Run("before consent", func(t *testing.T) { migrateWebBundleGrants(t, false) })
	t.Run("with revoked consent", func(t *testing.T) { migrateWebBundleGrants(t, true) })
}

func migrateWebBundleGrants(t *testing.T, withConsent bool) {
	ctx := t.Context()
	database, err := Attach(ctx, freshDatabase(t), HubSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.migrateFrom(ctx, buildOf(t, func(version int64) bool { return version < 20261213181023 }, nil)); err != nil {
		t.Fatal(err)
	}
	owner := webBundleDevice(t, database, "owner-device", true)
	page := webBundleSnapshot(owner.OwnerSubject, "assistant")
	id := page.Identity
	_, err = database.pool.Exec(ctx, `INSERT INTO web_bundle_pages VALUES
		($1,$2,$3,$4,'activation','revision',$5,'{"index.html":"hello"}','{"id":"job"}')`,
		id.Owner, id.Manager, id.ExtensionID, id.PageID, page)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.pool.Exec(ctx, `WITH reviews AS (
		INSERT INTO web_bundle_reviews
		SELECT 'receipt-'||page, $1, $2, $3, $4, page, activation, $6, 'privileged', '["preview"]', $7,
			'job-'||page, 'machine', 'session', 'run', 'PASS', 'ok', '[]', '', now()
		FROM (VALUES ($5::text,'activation'), ('disabled','retired')) AS pages(page,activation)
		RETURNING *)
		INSERT INTO web_bundle_grants
		SELECT 'grant-'||page_id,owner,manager,install_id,extension_id,page_id,activation_id,digest_d,receipt_id,
			$8,'revision',now(),CASE WHEN page_id='disabled' THEN now() END FROM reviews`,
		id.Owner, id.Manager, id.InstallID, id.ExtensionID, id.PageID, page.Digest, page.BackendArtifactDigest, owner.CredentialID)
	if err != nil {
		t.Fatal(err)
	}
	if withConsent {
		if err := database.migrateFrom(ctx, buildOf(t, func(version int64) bool { return version <= 20261213181023 }, nil)); err != nil {
			t.Fatal(err)
		}
		var revoked bool
		if err := database.pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM web_bundle_consents WHERE page_id='disabled'`).Scan(&revoked); err != nil || !revoked {
			t.Fatalf("missing pre-cutover revocation: %v", err)
		}
	}
	active, err := webBundleCommand(database, owner, page, extwire.PageSnapshotActivation{}, extwire.WebBundleServe)
	if err != nil || active.Use == nil || active.Use.GrantID != "grant-sample-page" {
		t.Fatalf("missing pre-cutover lease: %+v, %v", active.Use, err)
	}
	unit := RetireWebBundleReviews()
	for range 2 {
		if receipt, err := ApplyControlledMigration(ctx, database, unit, nil); err != nil || receipt.Generation != 2 {
			t.Fatalf("review retirement: %+v, %v", receipt, err)
		}
	}
	if err := database.migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	if err := database.pool.QueryRow(ctx, `SELECT g.revoked_at=c.revoked_at AND to_regclass('web_bundle_reviews') IS NULL
		AND to_regprocedure('reject_web_bundle_review_edit()') IS NULL AND NOT EXISTS (
			SELECT FROM information_schema.columns WHERE table_schema=current_schema() AND
			(table_name,column_name) IN (('web_bundle_grants','receipt_id'),('web_bundle_pages','contents'),('web_bundle_pages','review_job')))
		FROM web_bundle_grants g JOIN web_bundle_consents c USING (owner,manager,install_id,extension_id,page_id)
		WHERE g.id='grant-disabled'`).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("incomplete retirement or lost revocation history: %v", err)
	}
	if err := database.CheckWebBundleUse(ctx, *active.Use); err != nil {
		t.Fatalf("existing grant unusable: %v", err)
	}
	page.Identity.PageID = "disabled"
	page.Provenance = extwire.WebBundleOfficialSigned
	disabled, err := webBundleCommand(database, owner, page, extwire.PageSnapshotActivation{}, extwire.WebBundleQuery)
	if err != nil || !disabled.Status.Revoked || disabled.Status.Grant != nil {
		t.Fatalf("historical revocation not honored: %+v, %v", disabled.Status, err)
	}
	enabled, _, err := database.WebBundleOwnerCommand(ctx, owner, page.Identity.PageSnapshotRef, &page, extwire.WebBundleAuthorize, disabled.Status.WebBundleIntent)
	if err != nil || enabled.Status.Grant == nil || enabled.Status.Revoked {
		t.Fatalf("explicit authorization failed: %+v, %v", enabled.Status, err)
	}
	page.Digest = extwire.PageDigest(strings.Repeat("b", 64))
	updated, err := webBundleCommand(database, owner, page, extwire.PageSnapshotActivation{}, extwire.WebBundleQuery)
	if err != nil || updated.Status.Grant == nil || updated.Status.Grant.ID == enabled.Status.Grant.ID {
		t.Fatalf("upgrade did not rotate the grant: %+v, %v", updated.Status, err)
	}
	if err := database.CheckWebBundleUse(ctx, extwire.WebBundleUse{Identity: page.Identity, WebBundleInstance: updated.Status.Instance()}); err != nil {
		t.Fatalf("upgraded grant unusable: %v", err)
	}
}

func TestWebBundleConsentSurvivesReplacementAndRevocation(t *testing.T) {
	for _, source := range []extwire.WebBundleProvenance{extwire.WebBundleOfficialSigned, extwire.WebBundleThirdPartySigned, extwire.WebBundleUnsigned} {
		t.Run(string(source), func(t *testing.T) {
			database := open(t)
			owner := webBundleDevice(t, database, "owner-device", true)
			page := webBundleSnapshot(owner.OwnerSubject, "assistant")
			page.Provenance = source
			var intent extwire.WebBundleIntent
			command := func(op extwire.WebBundleOperation, want extwire.WebBundleAvailability) extwire.WebBundleStatus {
				t.Helper()
				reply, _, err := database.WebBundleOwnerCommand(t.Context(), owner, page.Identity.PageSnapshotRef, &page, op, intent)
				status := reply.Status
				if err != nil || status.State != want || status.Provenance != page.Provenance || (status.Grant != nil) != (want == extwire.WebBundleEnabled) {
					t.Fatalf("%s: want %s, got %+v, %v", op, want, status, err)
				}
				intent = status.WebBundleIntent
				return status
			}
			if source != extwire.WebBundleOfficialSigned {
				command(extwire.WebBundleQuery, extwire.WebBundlePendingOwner)
				command(extwire.WebBundleAuthorize, extwire.WebBundleEnabled)
			}
			first := command(extwire.WebBundleQuery, extwire.WebBundleEnabled)
			use := extwire.WebBundleUse{Identity: page.Identity, WebBundleInstance: first.Instance()}
			if err := database.CheckWebBundleUse(t.Context(), use); err != nil {
				t.Fatal(err)
			}
			page.Digest = extwire.PageDigest(strings.Repeat("b", 64))
			page.BackendArtifactDigest = extwire.PageDigest(strings.Repeat("d", 64))
			next := command(extwire.WebBundleQuery, extwire.WebBundleEnabled)
			if next.Grant.ID == use.GrantID || next.ActivationID == use.ActivationID || next.PageRevision == use.PageRevision || !errors.Is(database.CheckWebBundleUse(t.Context(), use), ErrWebBundleStale) {
				t.Fatal("an old lease survived a new backend")
			}
			revoked := command(extwire.WebBundleRevoke, extwire.WebBundlePendingOwner)
			if !revoked.Revoked || revoked.PageRevision == next.PageRevision {
				t.Fatal("revoke did not fence stale clicks")
			}
			command(extwire.WebBundleQuery, extwire.WebBundlePendingOwner)
			if _, err := database.PruneWebBundleInstallation(t.Context(), page.Identity.Manager, extwire.WebBundleInstallation{ExtensionID: page.Identity.ExtensionID, InstallID: page.Identity.InstallID}); err != nil {
				t.Fatal(err)
			}
			database = connectTestDB(t)
			page.SourceRevision = "updated"
			if !command(extwire.WebBundleQuery, extwire.WebBundlePendingOwner).Revoked {
				t.Fatal("lost revocation after reopening")
			}
			command(extwire.WebBundleAuthorize, extwire.WebBundleEnabled)
			page.SourceRevision = "updated-again"
			command(extwire.WebBundleQuery, extwire.WebBundleEnabled)
			if source != extwire.WebBundleUnsigned {
				page.Provenance = extwire.WebBundleUnsigned
				command(extwire.WebBundleQuery, extwire.WebBundlePendingOwner)
				command(extwire.WebBundleAuthorize, extwire.WebBundleEnabled)
			}
			page.ConsentDigest = extwire.PageDigest(strings.Repeat("f", 64))
			command(extwire.WebBundleQuery, extwire.WebBundlePendingOwner)
			command(extwire.WebBundleAuthorize, extwire.WebBundleEnabled)
		})
	}
}

func TestWebBundleConcurrentFirstOpen(t *testing.T) {
	database := open(t)
	owner := webBundleDevice(t, database, "owner-device", true)
	page := webBundleSnapshot(owner.OwnerSubject, "assistant")
	page.Provenance = extwire.WebBundleOfficialSigned
	var group sync.WaitGroup
	instances := make(chan extwire.WebBundleInstance, 8)
	for range cap(instances) {
		group.Go(func() {
			reply, err := webBundleCommand(database, owner, page, extwire.PageSnapshotActivation{}, extwire.WebBundleQuery)
			if err != nil || reply.Status.Grant == nil {
				t.Errorf("first open: %+v %v", reply.Status, err)
				return
			}
			instances <- reply.Status.Instance()
		})
	}
	group.Wait()
	close(instances)
	first := <-instances
	for instance := range instances {
		if instance != first {
			t.Fatalf("concurrent open minted a second instance: %+v and %+v", first, instance)
		}
	}
}
