package db

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestClientPasswordChangesAndIssuance(t *testing.T) {
	d, ctx := open(t), context.Background()
	if _, err := d.pool.Exec(ctx, `TRUNCATE client_password, device_tokens`); err != nil {
		t.Fatal(err)
	}
	p := ClientPassword{Enabled: true, Revision: "first", ServerKeys: []byte("server-keys"), CredentialID: []byte("identifier"), Record: []byte("opaque-record")}
	if saved, _, err := d.SaveClientPassword(ctx, p, "", false); err != nil || !saved {
		t.Fatalf("first save: %v %v", saved, err)
	}
	if saved, _, err := d.SaveClientPassword(ctx, p, "", false); err != nil || saved {
		t.Fatalf("stale save: %v %v", saved, err)
	}
	stored, err := d.ClientPassword(ctx)
	if err != nil || stored == nil || string(stored.Record) != "opaque-record" || stored.Revision != "first" {
		t.Fatalf("read: %+v %v", stored, err)
	}
	device := DeviceToken{ID: "password-device", Name: "browser", Kind: "other", Role: "full"}
	if issued, err := d.IssuePasswordDevice(ctx, "first", device, "device-hash"); err != nil || !issued {
		t.Fatalf("issue: %v %v", issued, err)
	}
	p.Enabled, p.Revision = false, "disabled"
	if saved, ids, err := d.SaveClientPassword(ctx, p, "first", false); err != nil || !saved || len(ids) != 0 {
		t.Fatalf("disable: %v %v %v", saved, ids, err)
	}
	if current, _ := d.DeviceTokenByHash(ctx, "device-hash"); current == nil {
		t.Fatal("disable revoked existing token")
	}
	for _, revision := range []string{"first", "disabled"} {
		if issued, err := d.IssuePasswordDevice(ctx, revision, DeviceToken{ID: revision, Name: "stale", Kind: "phone", Role: "full"}, revision); err != nil || issued {
			t.Fatalf("disabled issued: %v %v", issued, err)
		}
	}
	p.Enabled, p.Revision = true, "new-password"
	if saved, ids, err := d.SaveClientPassword(ctx, p, "disabled", true); err != nil || !saved || len(ids) != 1 || ids[0] != device.ID {
		t.Fatalf("revoke: %v %v %v", saved, ids, err)
	}
	if current, _ := d.DeviceTokenByHash(ctx, "device-hash"); current != nil {
		t.Fatal("revoked token still valid")
	}
	if issued, err := d.IssuePasswordDevice(ctx, "first", device, "old-password-token"); err != nil || issued {
		t.Fatalf("old password issued: %v %v", issued, err)
	}
}

func TestSaveClientPasswordRevokeDropsDeviceRows(t *testing.T) {
	d, ctx := open(t), context.Background()
	p := ClientPassword{
		Enabled:      true,
		Revision:     "rev-1",
		ServerKeys:   []byte("server-keys"),
		CredentialID: []byte("identifier"),
		Record:       []byte("opaque-record"),
	}
	if saved, _, err := d.SaveClientPassword(ctx, p, "", false); err != nil || !saved {
		t.Fatalf("initial SaveClientPassword: saved=%v err=%v", saved, err)
	}

	// Pair a phone device with a future pair_token expiry, push registration, and phone tools.
	pairExpires := time.Now().UTC().Add(time.Hour)
	if err := d.CreatePairToken(ctx, "pair-hash-1", pairExpires, ""); err != nil {
		t.Fatalf("CreatePairToken: %v", err)
	}
	phoneCred := DeviceToken{ID: "phone-cred-1", Name: "iPhone", Kind: "ios", Role: "full"}
	if redeemed, err := d.RedeemPairToken(ctx, "pair-hash-1", phoneCred, "phone-token-hash"); err != nil || !redeemed {
		t.Fatalf("RedeemPairToken: redeemed=%v err=%v", redeemed, err)
	}
	now := time.Now().UTC()
	if err := d.UpsertDevice(ctx, Device{
		DeviceID:     "push-device-1",
		CredentialID: phoneCred.ID,
		Credential:   phoneCred.ID,
		Name:         "iPhone",
		Kind:         "ios",
		APNSToken:    "apns-token-1",
		APNSEnv:      "prod",
		Topic:        "app.persona.ios",
		Registering:  true,
		RegisteredAt: now,
	}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	if err := d.ReplacePhoneTools(ctx, PhoneToolRegistration{
		DeviceID:     "push-device-1",
		Platform:     "ios",
		CredentialID: phoneCred.ID,
		Tools: []proto.Tool{
			{Name: "phone_clipboard_set", Description: "Set clipboard", InputSchema: json.RawMessage(`{}`)},
		},
	}); err != nil {
		t.Fatalf("ReplacePhoneTools: %v", err)
	}

	// Also issue a password-backed browser credential.
	browserCred := DeviceToken{ID: "browser-cred-1", Name: "Browser", Kind: "other", Role: "full"}
	if issued, err := d.IssuePasswordDevice(ctx, "rev-1", browserCred, "browser-token-hash"); err != nil || !issued {
		t.Fatalf("IssuePasswordDevice: issued=%v err=%v", issued, err)
	}

	// Rotate password with revoke=true: must revoke credentials AND drop push registrations, phone tools, and pair tokens.
	p.Revision = "rev-2"
	saved, revoked, err := d.SaveClientPassword(ctx, p, "rev-1", true)
	if err != nil || !saved {
		t.Fatalf("SaveClientPassword(revoke=true): saved=%v err=%v", saved, err)
	}
	if !slices.Contains(revoked, phoneCred.ID) || !slices.Contains(revoked, browserCred.ID) {
		t.Fatalf("revoked = %v, want both %q and %q", revoked, phoneCred.ID, browserCred.ID)
	}

	if tok, err := d.DeviceTokenByHash(ctx, "phone-token-hash"); err != nil || tok != nil {
		t.Fatalf("phone token after revoke = %+v, %v; want nil", tok, err)
	}
	if tok, err := d.DeviceTokenByHash(ctx, "browser-token-hash"); err != nil || tok != nil {
		t.Fatalf("browser token after revoke = %+v, %v; want nil", tok, err)
	}

	devices, err := d.Devices(ctx)
	if err != nil {
		t.Fatalf("Devices: %v", err)
	}
	if len(devices) != 0 {
		t.Fatalf("push devices remaining after SaveClientPassword(revoke=true) = %+v, want none", devices)
	}

	tools, err := d.PhoneTools(ctx)
	if err != nil {
		t.Fatalf("PhoneTools: %v", err)
	}
	if len(tools) != 0 {
		t.Fatalf("phone tools remaining after SaveClientPassword(revoke=true) = %+v, want none", tools)
	}

	pair, err := d.PairTokenByHash(ctx, "pair-hash-1")
	if err != nil || pair == nil {
		t.Fatalf("PairTokenByHash: %+v, %v", pair, err)
	}
	if pair.ExpiresAt.After(time.Now().UTC().Add(5 * time.Second)) {
		t.Fatalf("pair token expires_at = %v, want expired immediately (was %v)", pair.ExpiresAt, pairExpires)
	}
}
