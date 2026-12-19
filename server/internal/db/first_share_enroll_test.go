package db

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// A single-owner hub lets the owner's own devices share on first use (#26515); a hub with two or more owners keeps
// requiring an administrator's approval for every new device.
func TestAutoEnrollFirstShareDevice(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	issuer := "issuer-firstshare-" + rand.Text()
	device := func(name, kind, role string) (id, hash string) {
		id = "dev-fs-" + rand.Text()
		hash = "hash-" + id
		if err := d.CreateDeviceToken(ctx, DeviceToken{ID: id, Name: name, Kind: kind, Role: role}, hash); err != nil {
			t.Fatal(err)
		}
		return id, hash
	}

	// A fresh hub: the first full browser creates the owner with the default name and is bound to it.
	laptop, laptopHash := device("Laptop browser", "web", "full")
	if _, _, err := d.AdmitOwner(ctx, issuer, laptopHash); !errors.Is(err, ErrOwnerAdmission) {
		t.Fatalf("before first share AdmitOwner err = %v, want ErrOwnerAdmission", err)
	}
	first, err := d.AutoEnrollFirstShareDevice(ctx, issuer, laptopHash, "Owner")
	if err != nil || first == nil || !first.CreatedSubject || first.Binding.Subject == nil || first.Binding.Revision != 1 || first.Binding.CredentialID != laptop {
		t.Fatalf("first share enrollment = (%+v, %v)", first, err)
	}
	owner := *first.Binding.Subject
	subjects, err := d.OwnerSubjects(ctx, issuer)
	if err != nil || len(subjects) != 1 || subjects[0].Subject != owner || subjects[0].Label != "Owner" {
		t.Fatalf("subjects after first share = %+v, %v", subjects, err)
	}
	b, release, err := d.AdmitOwner(ctx, issuer, laptopHash)
	if err != nil || b.Subject == nil || *b.Subject != owner {
		t.Fatalf("AdmitOwner after first share = (%+v, %v)", b, err)
	}
	release()
	if again, err := d.AutoEnrollFirstShareDevice(ctx, issuer, laptopHash, "Owner"); err != nil || again != nil {
		t.Fatalf("second call = (%+v, %v), want (nil, nil)", again, err)
	}

	// Every write is audited by the automatic actor.
	audits, err := d.OwnerEnrollmentAudits(ctx, issuer)
	if err != nil {
		t.Fatal(err)
	}
	var created, enrolled int
	for _, a := range audits {
		if a.Administrator != OwnerEnrollmentActorAuto {
			t.Fatalf("audit by %q, want %q: %+v", a.Administrator, OwnerEnrollmentActorAuto, a)
		}
		switch a.Action {
		case "subject_created":
			created++
		case OwnerEnrollmentActionAutoEnrolled:
			enrolled++
			if a.CredentialID != laptop || a.ApprovingCredentialID != "" || a.Reason == "" {
				t.Fatalf("auto_enrolled audit = %+v", a)
			}
		}
	}
	if created != 1 || enrolled != 1 {
		t.Fatalf("audits: subject_created=%d auto_enrolled=%d, want 1 and 1", created, enrolled)
	}
	if auto, err := d.OwnerAutoEnrollments(ctx, issuer); err != nil || len(auto) != 1 || auto[0].CredentialID != laptop || auto[0].ApprovingCredentialID != "" {
		t.Fatalf("OwnerAutoEnrollments = %+v, %v", auto, err)
	}

	// The same owner's next device joins the existing owner; nothing new is created.
	_, phoneHash := device("Phone", "phone", "full")
	second, err := d.AutoEnrollFirstShareDevice(ctx, issuer, phoneHash, "Owner")
	if err != nil || second == nil || second.CreatedSubject || second.Binding.Subject == nil || *second.Binding.Subject != owner {
		t.Fatalf("second device = (%+v, %v)", second, err)
	}

	// Credentials that can never share are left alone.
	for _, c := range []struct{ name, kind, role string }{
		{"Answer-only watch", "watch", "answer"},
		{"Persona Link", "link", "full"},
		{"Extension", "extension", "full"},
		{"Pairing", "pair", "full"},
	} {
		_, hash := device(c.name, c.kind, c.role)
		if got, err := d.AutoEnrollFirstShareDevice(ctx, issuer, hash, "Owner"); err != nil || got != nil {
			t.Fatalf("%s: = (%+v, %v), want (nil, nil)", c.name, got, err)
		}
	}
	revokedID, revokedHash := device("Lost tablet", "web", "full")
	if _, err := d.pool.Exec(ctx, `UPDATE device_tokens SET revoked_at=now() WHERE id=$1`, revokedID); err != nil {
		t.Fatal(err)
	}
	if got, err := d.AutoEnrollFirstShareDevice(ctx, issuer, revokedHash, "Owner"); err != nil || got != nil {
		t.Fatalf("revoked credential = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := d.AutoEnrollFirstShareDevice(ctx, issuer, "hash-unknown-"+rand.Text(), "Owner"); err != nil || got != nil {
		t.Fatalf("unknown credential = (%+v, %v), want (nil, nil)", got, err)
	}

	// Once a second person exists, new devices need an administrator again.
	if _, err := d.CreateOwnerSubject(ctx, issuer, "Second person", "admin-1", "a second member"); err != nil {
		t.Fatal(err)
	}
	_, memberHash := device("Member browser", "web", "full")
	if got, err := d.AutoEnrollFirstShareDevice(ctx, issuer, memberHash, "Owner"); err != nil || got != nil {
		t.Fatalf("multi-owner hub = (%+v, %v), want (nil, nil)", got, err)
	}
	if _, _, err := d.AdmitOwner(ctx, issuer, memberHash); !errors.Is(err, ErrOwnerAdmission) {
		t.Fatalf("multi-owner AdmitOwner err = %v, want ErrOwnerAdmission", err)
	}
}

// Concurrent first shares on a fresh hub create exactly one owner and bind every device to it.
func TestAutoEnrollFirstShareDeviceConcurrent(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	issuer := "issuer-firstshare-race-" + rand.Text()
	const n = 6
	hashes := make([]string, n)
	for i := range hashes {
		id := "dev-fsr-" + rand.Text()
		hashes[i] = "hash-" + id
		if err := d.CreateDeviceToken(ctx, DeviceToken{ID: id, Name: "Browser", Kind: "web", Role: "full"}, hashes[i]); err != nil {
			t.Fatal(err)
		}
	}
	results := make([]*OwnerFirstShareEnrollment, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range hashes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = d.AutoEnrollFirstShareDevice(ctx, issuer, hashes[i], "Owner")
		}(i)
	}
	wg.Wait()
	subjects, err := d.OwnerSubjects(ctx, issuer)
	if err != nil || len(subjects) != 1 {
		t.Fatalf("owner subjects after concurrent first shares = %+v, %v; want exactly one", subjects, err)
	}
	createdCount := 0
	for i := range results {
		if errs[i] != nil || results[i] == nil || results[i].Binding.Subject == nil || *results[i].Binding.Subject != subjects[0].Subject {
			t.Fatalf("device %d = (%+v, %v)", i, results[i], errs[i])
		}
		if results[i].CreatedSubject {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("CreatedSubject reported %d times, want 1", createdCount)
	}
}

// Owner artifact endpoints (Published pages) enroll the owner's own browser or phone on a single-owner hub through the
// first share's transaction (#27892): only live interactive owner devices, never a new owner, and never on a hub with
// two or more owners.
func TestAutoEnrollArtifactOwnerDevice(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	issuer := "issuer-artifact-enroll-" + rand.Text()
	device := func(tok DeviceToken) (id, hash string) {
		tok.ID = "dev-ae-" + rand.Text()
		hash = "hash-" + tok.ID
		if err := d.CreateDeviceToken(ctx, tok, hash); err != nil {
			t.Fatal(err)
		}
		return tok.ID, hash
	}
	unbound := func(name, id string) {
		t.Helper()
		b, err := d.OwnerBinding(ctx, issuer, id)
		if err != nil || b.Subject != nil {
			t.Fatalf("%s binding = (%+v, %v), want none", name, b, err)
		}
	}

	// A hub with no owner admits the browser as its single user and creates no owner.
	browser, browserHash := device(DeviceToken{Name: "Laptop browser", Kind: "web", Role: "full"})
	if got, err := d.AutoEnrollArtifactOwnerDevice(ctx, issuer, browserHash); err != nil || got != nil {
		t.Fatalf("zero-owner hub = (%+v, %v), want (nil, nil)", got, err)
	}
	if subjects, err := d.OwnerSubjects(ctx, issuer); err != nil || len(subjects) != 0 {
		t.Fatalf("subjects on a zero-owner hub = %+v, %v; want none", subjects, err)
	}
	if c, err := d.AdmitArtifactHumanOwner(ctx, issuer, browser, browserHash); err != nil || c.Registered || c.OwnerSubject != "hub:"+issuer {
		t.Fatalf("zero-owner admission = (%+v, %v)", c, err)
	}

	// One owner: the unbound browser is told it needs enrollment, then joins that owner, audited.
	owner, err := d.CreateOwnerSubject(ctx, issuer, "Owner", "admin-1", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.AdmitArtifactHumanOwner(ctx, issuer, browser, browserHash); !errors.Is(err, ErrArtifactOwnerEnrollmentRequired) || !errors.Is(err, ErrOwnerAdmission) {
		t.Fatalf("unbound browser on a single-owner hub err = %v, want ErrArtifactOwnerEnrollmentRequired", err)
	}
	got, err := d.AutoEnrollArtifactOwnerDevice(ctx, issuer, browserHash)
	if err != nil || got == nil || got.CreatedSubject || got.Binding.CredentialID != browser || got.Binding.Subject == nil || *got.Binding.Subject != owner.Subject {
		t.Fatalf("single-owner enrollment = (%+v, %v)", got, err)
	}
	c, err := d.AdmitArtifactHumanOwner(ctx, issuer, browser, browserHash)
	if err != nil || !c.Registered || c.OwnerSubject != owner.Subject {
		t.Fatalf("admission after enrollment = (%+v, %v)", c, err)
	}
	if again, err := d.AutoEnrollArtifactOwnerDevice(ctx, issuer, browserHash); err != nil || again != nil {
		t.Fatalf("second call = (%+v, %v), want (nil, nil)", again, err)
	}
	audits, err := d.OwnerEnrollmentAudits(ctx, issuer)
	if err != nil {
		t.Fatal(err)
	}
	var enrolled int
	for _, a := range audits {
		if a.Action == OwnerEnrollmentActionAutoEnrolled && a.CredentialID == browser {
			enrolled++
			if a.Administrator != OwnerEnrollmentActorAuto || a.ApprovingCredentialID != "" || !strings.Contains(a.Reason, "published pages") {
				t.Fatalf("auto_enrolled audit = %+v", a)
			}
		}
	}
	if enrolled != 1 {
		t.Fatalf("auto_enrolled audits for the browser = %d, want 1", enrolled)
	}

	// Credentials that are not an interactive owner device stay unbound, even those a first share would enroll.
	expired := time.Now().Add(-time.Minute)
	for name, tok := range map[string]DeviceToken{
		"watch":            {Name: "Watch", Kind: "watch", Role: "full"},
		"assistant":        {Name: "Assistant", Kind: "assistant", Role: "full"},
		"node":             {Name: "Node", Kind: "node", Role: "full"},
		"machine browser":  {Name: "Box browser", Kind: "web", Role: "full", MachineID: "box-1"},
		"answer-only":      {Name: "Answer-only", Kind: "web", Role: "answer"},
		"link":             {Name: "Persona Link", Kind: "link", Role: "full"},
		"extension":        {Name: "Extension", Kind: "extension", Role: "full"},
		"pairing":          {Name: "Pairing", Kind: "pair", Role: "full"},
		"link in capitals": {Name: "Link", Kind: " LINK", Role: "full"},
		"view link":        {Name: "View link", Kind: "view_link", Role: "full"},
		"expired":          {Name: "Old browser", Kind: "web", Role: "full", ExpiresAt: &expired},
	} {
		id, hash := device(tok)
		if got, err := d.AutoEnrollArtifactOwnerDevice(ctx, issuer, hash); err != nil || got != nil {
			t.Fatalf("%s = (%+v, %v), want (nil, nil)", name, got, err)
		}
		unbound(name, id)
	}
	revoked, revokedHash := device(DeviceToken{Name: "Lost tablet", Kind: "web", Role: "full"})
	if _, err := d.RevokeDeviceToken(ctx, revoked); err != nil {
		t.Fatal(err)
	}
	if got, err := d.AutoEnrollArtifactOwnerDevice(ctx, issuer, revokedHash); err != nil || got != nil {
		t.Fatalf("revoked credential = (%+v, %v), want (nil, nil)", got, err)
	}

	// Two owners: a new browser keeps needing an administrator's approval.
	if _, err := d.CreateOwnerSubject(ctx, issuer, "Second person", "admin-1", "a second member"); err != nil {
		t.Fatal(err)
	}
	member, memberHash := device(DeviceToken{Name: "Member browser", Kind: "web", Role: "full"})
	if got, err := d.AutoEnrollArtifactOwnerDevice(ctx, issuer, memberHash); err != nil || got != nil {
		t.Fatalf("multi-owner hub = (%+v, %v), want (nil, nil)", got, err)
	}
	unbound("member browser", member)
	if _, err := d.AdmitArtifactHumanOwner(ctx, issuer, member, memberHash); !errors.Is(err, ErrArtifactOwnerEnrollmentRequired) {
		t.Fatalf("multi-owner admission err = %v, want ErrArtifactOwnerEnrollmentRequired", err)
	}
}
