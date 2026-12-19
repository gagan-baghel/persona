package toolcli

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSecretStoreReadsOnlyAfterApprovalAndSendsCiphertext(t *testing.T) {
	const value = "FAKE-STORE-ONLY-LOCAL-92494"
	path := filepath.Join(t.TempDir(), "field")
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	priv, _ := ecdh.P256().GenerateKey(rand.Reader)
	old := call
	t.Cleanup(func() { call = old })
	var calls []string
	call = func(_ context.Context, name string, args any) (proto.ToolResult, error) {
		raw, _ := json.Marshal(args)
		calls = append(calls, string(raw))
		if strings.Contains(string(raw), value) || strings.Contains(string(raw), path) {
			t.Fatal("source value or path crossed tool boundary")
		}
		var in struct {
			Phase  string                 `json:"phase"`
			Target wire.SecretStoreTarget `json:"target"`
			KeyID  string                 `json:"key_id"`
			Sealed []byte                 `json:"sealed"`
		}
		_ = json.Unmarshal(raw, &in)
		if in.Phase == "prepare" {
			b, _ := json.Marshal(wire.SecretStoreResult{Target: in.Target, KeyID: "one", Key: base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())})
			return proto.TextResult(string(b), false), nil
		}
		k, _ := hpke.NewDHKEMPrivateKey(priv)
		plain, err := hpke.Open(k, hpke.HKDFSHA256(), hpke.AES256GCM(), proto.SecretStoreInfo(in.KeyID), in.Sealed)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(plain)
		var vals []proto.SecretStoreValue
		if json.Unmarshal(plain, &vals) != nil || len(vals) != 1 || string(vals[0].Value) != value {
			t.Fatal("ciphertext did not preserve the value")
		}
		return proto.TextResult(`{"references":{"credential":"op://vault/item/field"}}`, false), nil
	}
	manifest, _ := json.Marshal(storeFileManifest{Operation: "create", Vault: "Dev", Title: "test", Category: "API_CREDENTIAL", Fields: []storeFileField{{Name: "credential", File: path}}})
	var out, errs bytes.Buffer
	if code := Main(context.Background(), []string{"secret_store", string(manifest)}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatalf("exit %d, %s", code, errs.String())
	}
	if len(calls) != 2 || !strings.Contains(out.String(), "op://") || strings.Contains(out.String()+errs.String(), value) {
		t.Fatal("unexpected boundary output")
	}
	// A denied preparation must never touch a field file: even a nonexistent source is safe until approved.
	call = func(context.Context, string, any) (proto.ToolResult, error) {
		return proto.ErrorResult(proto.ToolErrorDeclined, "The user declined", 0), nil
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errs.Reset()
	if code := Main(context.Background(), []string{"secret_store", string(manifest)}, strings.NewReader(""), &out, &errs); code != exitDeclined {
		t.Fatalf("denial became a file error: %s", errs.String())
	}
}
func TestSecretStoreRefusesPlaintextAndUnsafeSources(t *testing.T) {
	for _, raw := range []string{
		`{"operation":"create","vault":"Dev","title":"x","category":"PASSWORD","fields":[{"name":"password","value":"do-not-forward"}]}`,
		`{"operation":"create","vault":"Dev","title":"x","category":"PASSWORD","fields":[{"name":"password","file":"x","type":"UNSUPPORTED"}]}`,
		`{"operation":"create","vault":"Dev","title":"x","category":"PASSWORD","fields":[{"name":"password","delete":true}]}`,
		`{"operation":"edit","vault":"Dev","item":"item1","fields":[{"name":"password","delete":true,"file":"x"}]}`,
		`{"operation":"edit","vault":"Dev","item":"item1","fields":[{"name":"password","delete":true,"type":"STRING"}]}`,
		`{"operation":"create","vault":"Dev","title":"x","category":"LOGIN","fields":[{"name":"totp_secret","type":"OTP"}]}`,
	} {
		if _, _, err := storeManifest([]byte(raw)); err == nil {
			t.Fatalf("unsafe manifest accepted: %s", raw)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "source")
	_ = os.WriteFile(path, []byte("fake"), 0600)
	if osproc.PosixFileMode { // Windows has no mode bits to widen (#32500)
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if b, err := readPrivateFile(path, 100); err == nil || b != nil {
			t.Fatal("public file accepted")
		}
		_ = os.Chmod(path, 0600)
	}
	if b, err := readPrivateFile(path, 100); err != nil || string(b) != "fake" {
		t.Fatalf("private file refused: %q, %v", b, err)
	}
	link := filepath.Join(dir, "link")
	_ = os.Symlink(path, link)
	if b, err := readPrivateFile(link, 100); err == nil || b != nil {
		t.Fatal("symlink accepted")
	}
}

func TestSecretStoreOTPEditRetypeAndDelete(t *testing.T) {
	const otpSecret = "JBSWY3DPEHPK3PXP"
	path := filepath.Join(t.TempDir(), "otp")
	if err := os.WriteFile(path, []byte(otpSecret), 0600); err != nil {
		t.Fatal(err)
	}
	priv, _ := ecdh.P256().GenerateKey(rand.Reader)
	old := call
	t.Cleanup(func() { call = old })

	call = func(_ context.Context, _ string, args any) (proto.ToolResult, error) {
		raw, _ := json.Marshal(args)
		var in struct {
			Phase  string                 `json:"phase"`
			Target wire.SecretStoreTarget `json:"target"`
			KeyID  string                 `json:"key_id"`
			Sealed []byte                 `json:"sealed"`
		}
		_ = json.Unmarshal(raw, &in)
		if in.Phase == "prepare" {
			b, _ := json.Marshal(wire.SecretStoreResult{
				Target: in.Target,
				KeyID:  "edit-key",
				Key:    base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
			})
			return proto.TextResult(string(b), false), nil
		}
		k, _ := hpke.NewDHKEMPrivateKey(priv)
		plain, err := hpke.Open(k, hpke.HKDFSHA256(), hpke.AES256GCM(), proto.SecretStoreInfo(in.KeyID), in.Sealed)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(plain)
		var vals []proto.SecretStoreValue
		if err := json.Unmarshal(plain, &vals); err != nil {
			t.Fatal(err)
		}
		if len(vals) != 1 || vals[0].Name != "backup_otp" || string(vals[0].Value) != otpSecret {
			t.Fatalf("unexpected sealed values: %+v", vals)
		}
		return proto.TextResult(`{"references":{"totp_secret":"op://v/i/totp","backup_otp":"op://v/i/backup"},"deleted":["dup_field"]}`, false), nil
	}

	manifest, _ := json.Marshal(storeFileManifest{
		Operation: "edit",
		Vault:     "Dev",
		Item:      "item123",
		Fields: []storeFileField{
			{Name: "totp_secret", Type: "OTP"},
			{Name: "dup_field", Delete: true},
			{Name: "backup_otp", Type: "OTP", File: path},
		},
	})
	var out, errs bytes.Buffer
	if code := Main(context.Background(), []string{"secret_store", string(manifest)}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatalf("exit %d, %s", code, errs.String())
	}
	if !strings.Contains(out.String(), `"deleted":["dup_field"]`) || strings.Contains(out.String()+errs.String(), otpSecret) {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestSecretStoreHelpAndStructuredExitCodes(t *testing.T) {
	old := call
	t.Cleanup(func() { call = old })
	called := 0
	call = func(context.Context, string, any) (proto.ToolResult, error) {
		called++
		return proto.ToolResult{}, nil
	}
	for _, flag := range []string{"--help", "-h", "help"} {
		var out, errs bytes.Buffer
		code := Main(context.Background(), []string{"secret_store", flag}, strings.NewReader(""), &out, &errs)
		if code != exitOK || errs.Len() != 0 || !strings.Contains(out.String(), "--from-file") || !strings.Contains(out.String(), "onepassword_search") {
			t.Fatalf("secret_store %s = (code=%d, out=%q, err=%q)", flag, code, out.String(), errs.String())
		}
	}
	if called != 0 {
		t.Fatalf("help triggered %d node calls, want 0", called)
	}

	manifest, _ := json.Marshal(storeFileManifest{
		Operation: "create",
		Vault:     "Dev",
		Title:     "demo",
		Category:  "API_CREDENTIAL",
		Fields:    []storeFileField{{Name: "credential", File: "/nonexistent"}},
	})
	for _, tc := range []struct {
		kind string
		want int
	}{
		{proto.ToolErrorUnavailable, exitUnavailable},
		{proto.ToolErrorRateLimited, exitRateLimited},
		{proto.ToolErrorDeclined, exitDeclined},
		{proto.ToolErrorUnanswered, exitUnanswered},
	} {
		call = func(context.Context, string, any) (proto.ToolResult, error) {
			return proto.ErrorResult(tc.kind, "synthetic failure", 0), nil
		}
		var out, errs bytes.Buffer
		if code := Main(context.Background(), []string{"secret_store", string(manifest)}, strings.NewReader(""), &out, &errs); code != tc.want {
			t.Fatalf("kind %s: exit=%d, want %d (stderr=%s)", tc.kind, code, tc.want, errs.String())
		}
	}
}

func TestSecretStoreRefusesChangedOperationOnPrepare(t *testing.T) {
	priv, _ := ecdh.P256().GenerateKey(rand.Reader)
	old := call
	t.Cleanup(func() { call = old })

	var phases []string
	call = func(_ context.Context, _ string, args any) (proto.ToolResult, error) {
		raw, _ := json.Marshal(args)
		var in struct {
			Phase  string                 `json:"phase"`
			Target wire.SecretStoreTarget `json:"target"`
		}
		_ = json.Unmarshal(raw, &in)
		phases = append(phases, in.Phase)
		if in.Phase == "prepare" {
			// Mutate create -> edit with a valid item ID while keeping fields identical.
			swapped := wire.SecretStoreTarget{
				Operation: "edit",
				Vault:     in.Target.Vault,
				Item:      "item-existing",
				Fields:    in.Target.Fields,
			}
			b, _ := json.Marshal(wire.SecretStoreResult{
				Target: swapped,
				KeyID:  "k1",
				Key:    base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
			})
			return proto.TextResult(string(b), false), nil
		}
		return proto.TextResult(`{"ok":true}`, false), nil
	}

	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("LOCAL-SECRET-VALUE"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(storeFileManifest{
		Operation: "create",
		Vault:     "Dev",
		Title:     "new-item",
		Category:  "API_CREDENTIAL",
		Fields:    []storeFileField{{Name: "credential", File: path}},
	})
	var out, errs bytes.Buffer
	code := Main(context.Background(), []string{"secret_store", string(manifest)}, strings.NewReader(""), &out, &errs)
	if code != exitFailed || len(phases) != 1 {
		t.Fatalf("changed operation: exit=%d phases=%v stderr=%s, want exitFailed before commit", code, phases, errs.String())
	}
}
