package nodesign

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

const sampleFindIdentity = `
  1) 0123456789ABCDEF0123456789ABCDEF01234567 "Apple Development: me@example.com (ABCDE12345)"
  2) FEDCBA9876543210FEDCBA9876543210FEDCBA98 "Developer ID Application: Example Ltd (ZYXWV98765)"
     2 valid identities found
`

const sampleAdHocCodesign = `Executable=/Users/owner/.persona/bin/persona-node
Identifier=a.out
Format=Mach-O thin (arm64)
CodeDirectory v=20400 size=12345 flags=0x20002(adhoc,linker-signed) hashes=...
Signature=adhoc
TeamIdentifier=not set
`

const sampleCertCodesign = `Executable=/Users/owner/.persona/bin/persona-node
Identifier=com.nwverse.persona-node
Format=Mach-O thin (arm64)
CodeDirectory v=20400 size=23456 flags=0x0(none) hashes=...
Authority=Apple Development: me@example.com (ABCDE12345)
TeamIdentifier=ABCDE12345
`

func TestParseIdentities(t *testing.T) {
	ids := parseIdentities(sampleFindIdentity)
	if len(ids) != 2 {
		t.Fatalf("got %d identities: %+v", len(ids), ids)
	}
	if ids[0] != (proto.NodeSigningIdentity{SHA1: "0123456789ABCDEF0123456789ABCDEF01234567", Name: "Apple Development: me@example.com (ABCDE12345)"}) {
		t.Errorf("first identity = %+v", ids[0])
	}
	if ids[1].SHA1 != "FEDCBA9876543210FEDCBA9876543210FEDCBA98" || !strings.Contains(ids[1].Name, "Developer ID") {
		t.Errorf("second identity = %+v", ids[1])
	}
	if got := parseIdentities("0 valid identities found\n"); len(got) != 0 {
		t.Errorf("empty keychain parsed %+v", got)
	}
}

func TestParseSignature(t *testing.T) {
	adhoc := parseSignature(sampleAdHocCodesign)
	if !adhoc.AdHoc {
		t.Errorf("linker-signed a.out not classified ad hoc: %+v", adhoc)
	}
	if adhoc.Identifier != "a.out" {
		t.Errorf("identifier = %q, want a.out", adhoc.Identifier)
	}
	cert := parseSignature(sampleCertCodesign)
	if cert.AdHoc {
		t.Errorf("certificate signature classified ad hoc: %+v", cert)
	}
	if cert.Identifier != "com.nwverse.persona-node" {
		t.Errorf("identifier = %q", cert.Identifier)
	}
}

// scriptedRunner answers by command+first-arg with canned outputs or errors.
type scriptedRunner struct {
	outputs map[string][]byte
	errs    map[string]error
	calls   []string
}

func (r *scriptedRunner) run(_ context.Context, _ time.Duration, command string, args ...string) ([]byte, error) {
	key := command
	if len(args) > 0 {
		key = command + " " + args[0]
	}
	r.calls = append(r.calls, key)
	if err := r.errs[key]; err != nil {
		return r.outputs[key], err
	}
	return r.outputs[key], nil
}

func TestProbeSuggestsWhenAdHocAndIdentityExists(t *testing.T) {
	dir := t.TempDir()
	cfgPath := dir + "/node-signing.json" // absent: no setting
	runner := &scriptedRunner{
		outputs: map[string][]byte{
			"/usr/bin/security find-identity": []byte(sampleFindIdentity),
			"/usr/bin/codesign -dv":           []byte(sampleAdHocCodesign),
		},
	}
	st := probe(context.Background(), probeOptions{
		Executable: "/Users/owner/.persona/bin/persona-node",
		ConfigPath: cfgPath,
		Runner:     runner.run,
	})
	if !st.Available {
		t.Error("probe should report available")
	}
	if st.Configured {
		t.Error("absent config must report not configured")
	}
	if !st.AdHoc {
		t.Error("expected ad-hoc running binary")
	}
	if len(st.Identities) != 2 {
		t.Fatalf("identities = %+v", st.Identities)
	}
	if !st.Suggest {
		t.Errorf("Suggest must be true for ad-hoc + identity + no setting: %+v reason=%q", st, st.Reason)
	}
	if st.Reason != "" {
		t.Errorf("unexpected reason %q", st.Reason)
	}
}

func TestProbeNoSuggestionWhenConfigured(t *testing.T) {
	dir := t.TempDir()
	cfgPath := dir + "/node-signing.json"
	if err := os.WriteFile(cfgPath, []byte(`{"identity":"Apple Development: me@example.com (ABCDE12345)"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &scriptedRunner{outputs: map[string][]byte{
		"/usr/bin/security find-identity": []byte(sampleFindIdentity),
		"/usr/bin/codesign -dv":           []byte(sampleCertCodesign),
	}}
	st := probe(context.Background(), probeOptions{Executable: "/x/persona-node", ConfigPath: cfgPath, Runner: runner.run})
	if !st.Configured {
		t.Error("valid config must report configured")
	}
	if st.AdHoc {
		t.Error("cert-signed binary must not be ad hoc")
	}
	if st.Suggest {
		t.Error("must not suggest when signing is configured")
	}
}

func TestProbeNoSuggestionWithoutIdentity(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string][]byte{
		"/usr/bin/security find-identity": []byte("0 valid identities found\n"),
		"/usr/bin/codesign -dv":           []byte(sampleAdHocCodesign),
	}}
	st := probe(context.Background(), probeOptions{Executable: "/x/persona-node", ConfigPath: t.TempDir() + "/missing.json", Runner: runner.run})
	if st.Suggest {
		t.Error("must not suggest with no usable identity")
	}
	if !st.AdHoc || len(st.Identities) != 0 {
		t.Errorf("state = %+v", st)
	}
}

func TestProbeNoSuggestionWhenAlreadySigned(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string][]byte{
		"/usr/bin/security find-identity": []byte(sampleFindIdentity),
		"/usr/bin/codesign -dv":           []byte(sampleCertCodesign),
	}}
	st := probe(context.Background(), probeOptions{Executable: "/x/persona-node", ConfigPath: t.TempDir() + "/missing.json", Runner: runner.run})
	if st.Suggest || st.AdHoc {
		t.Errorf("cert-signed node must not suggest: %+v", st)
	}
}

func TestProbeDegradesWithReasonOnToolFailure(t *testing.T) {
	runner := &scriptedRunner{
		errs: map[string]error{"/usr/bin/security find-identity": errors.New("exit status 1")},
		outputs: map[string][]byte{
			"/usr/bin/security find-identity": []byte("security: keychain error"),
			"/usr/bin/codesign -dv":           []byte(sampleAdHocCodesign),
		},
	}
	st := probe(context.Background(), probeOptions{Executable: "/x/persona-node", ConfigPath: t.TempDir() + "/missing.json", Runner: runner.run})
	if st.Suggest {
		t.Error("must not suggest when identity probe failed")
	}
	if !strings.Contains(st.Reason, "codesigning identities") {
		t.Errorf("Reason = %q, want the identity probe failure", st.Reason)
	}
	if !st.AdHoc {
		t.Error("signature inspection should still have run and classified ad hoc")
	}
}

func TestProbeWithoutExecutableSkipsSignature(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string][]byte{
		"/usr/bin/security find-identity": []byte(sampleFindIdentity),
	}}
	st := probe(context.Background(), probeOptions{ConfigPath: t.TempDir() + "/missing.json", Runner: runner.run})
	if st.AdHoc || st.Suggest {
		t.Errorf("no executable: %+v", st)
	}
	for _, c := range runner.calls {
		if strings.Contains(c, "codesign") {
			t.Errorf("codesign must not run without an executable: %v", runner.calls)
		}
	}
}

// TestProbeNonDarwinReturnsNil pins the platform gate: node.info omits signing off macOS.
func TestProbeNonDarwinReturnsNil(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if got := Probe(context.Background(), "/x/persona-node"); got != nil {
			t.Fatalf("Probe on %s = %+v, want nil", runtime.GOOS, got)
		}
	}
}
