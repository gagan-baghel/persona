package extmgr

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

// An installed official voice package older than the version this build's voice code ships in (#28665) does not run:
// the built-in voice program starts in its slot under the same row (settings, key, socket), with the built-in's
// runtime and grants, and the row stays the package's (nothing is written, so the market still upgrades it).
func TestVoiceBuiltinStandsInForAnOlderOfficialPackage(t *testing.T) {
	voice := needsVoiceModule(t)
	if !extension.NewerVersion(voice.PackageVersion, "0.0.1") {
		t.Fatalf("the record's version %q", voice.PackageVersion)
	}
	ctx := context.Background()
	h, phone := voiceMarketHub(t)
	setUpBuiltinVoice(t, h, true)
	// The package's own program exits at once: only the built-in standing in comes up.
	mid := stageOfficialVoice(t, h, phone, voicePackageDir(t, "0.0.1", false, false))
	handoffVoice(t, h, phone, mid)

	cur := h.extensions.reg.SnapshotExact(voiceExtensionID)
	if cur == nil || cur.Record.Source != extension.SourceInstalled || cur.Record.Version != "0.0.1" ||
		!cur.Record.VerifiedBuiltinPredecessor() || !cur.Record.Enabled {
		t.Fatalf("the row is no longer the package's: %+v", cur)
	}
	waitLong(t, "the built-in standing in", func() bool {
		hp := h.extensions.get(voiceExtensionID)
		return hp != nil && hp.proc != nil && hp.healthy(ctx) && hp.proc.Ready()
	})
	if code, info := call(t, h.routes(), "GET", "/api/v1/extensions/voice/info", h.cfg.Token, ""); code != 200 {
		t.Fatalf("/info %d %v", code, info)
	}
	// What the meeting bot reads before it dials (Manager.VoiceFeatures): the stand-in has continuous meeting calls.
	if features, err := h.VoiceFeatures(ctx); err != nil || !slices.Contains(features, "meeting_duplex") {
		t.Fatalf("the stand-in's features %v %v", features, err)
	}
	if !h.extensions.get(voiceExtensionID).standIn.Load() {
		t.Fatal("the running entry is not marked as the stand-in")
	}
	q := h.extensions.voiceStandIn(ctx, cur)
	if q == nil || q.Record.Source != extension.SourceBuiltin || !q.Record.Granted.FullHub() || q.Manifest.Runtime.SpeaksRPC() ||
		q.Record.StorageKey() != cur.Record.StorageKey() || !h.extensions.isVoice(q) {
		t.Fatalf("stand-in %+v", q)
	}
	// The package's own command-line tools (installed with its version) stay off the stand-in's PATH: it holds the
	// hub's own credential.
	toolsBin := writeVoiceTools(t, h, cur.Record.Version)
	spec, err := h.extensions.specOf(ctx, cur, &hubExtension{id: voiceExtensionID})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(spec.Env, "\n"), toolsBin) {
		t.Fatal("the package's tools are on the stand-in's PATH")
	}
	if spec.Command != selfExecutable() || !slices.Equal(spec.Args, []string{"voice"}) || spec.RPC || spec.CleanEnv ||
		!slices.Contains(spec.Env, "PERSONA_PLUGIN_ID="+voiceExtensionID) || !strings.Contains(strings.Join(spec.Env, "\n"), "PERSONA_PLUGIN_SECRETS=") {
		t.Fatalf("the spec does not run the built-in: %s %v rpc=%v clean=%v", spec.Command, spec.Args, spec.RPC, spec.CleanEnv)
	}
	if after := h.extensions.reg.SnapshotExact(voiceExtensionID); after.Record.Source != extension.SourceInstalled || after.Record.Version != "0.0.1" {
		t.Fatalf("standing in wrote the row: %+v", after.Record)
	}
}

// A package at the record's version or newer carries this build's voice code or later: it runs its own program.
func TestVoicePackageAtOrAboveTheRecordRunsItself(t *testing.T) {
	voice := needsVoiceModule(t)
	for _, version := range []string{voice.PackageVersion, "99.0.0"} {
		t.Run(version, func(t *testing.T) {
			ctx := context.Background()
			h, phone := voiceMarketHub(t)
			setUpBuiltinVoice(t, h, false)
			mid := stageOfficialVoice(t, h, phone, voicePackageDir(t, version, false, false))
			handoffVoice(t, h, phone, mid)
			cur := h.extensions.reg.SnapshotExact(voiceExtensionID)
			if cur == nil || cur.Record.Version != version || !cur.Record.VerifiedBuiltinPredecessor() {
				t.Fatalf("handoff %+v", cur)
			}
			if q := h.extensions.voiceStandIn(ctx, cur); q != nil {
				t.Fatalf("the built-in stands in for %s", version)
			}
			toolsBin := writeVoiceTools(t, h, version)
			spec, err := h.extensions.specOf(ctx, cur, &hubExtension{id: voiceExtensionID})
			if err != nil {
				t.Fatal(err)
			}
			if spec.Command != filepath.Join(cur.Dir, "bin", "voice") || !spec.CleanEnv {
				t.Fatalf("the package's own program does not run: %s clean=%v", spec.Command, spec.CleanEnv)
			}
			if !strings.Contains(strings.Join(spec.Env, "\n"), toolsBin) {
				t.Fatal("the package's own program lost its tools on PATH")
			}
		})
	}
}

// Which installed versions the built-in stands in for, against the record 1.0.2.
func TestVoicePackageOlder(t *testing.T) {
	for _, c := range []struct {
		installed string
		older     bool
	}{
		{"1.0.1", true}, {"0.9.9", true}, {"1.0.2", false}, {"1.0.3", false}, {"1.1.0", false}, {"2.0.0", false},
		{"1.0.2-rc.1", true}, {"1.0.3-rc.1", false}, {"1.0.1-rc.1", true},
		{"1.0.2+build.7", true}, {"1.0.3+build.7", true}, {"one", true}, {"", true}, {"v1.0.3", true},
	} {
		if got := voicePackageOlder("1.0.2", c.installed); got != c.older {
			t.Errorf("record 1.0.2, installed %q: older %v, want %v", c.installed, got, c.older)
		}
	}
	if voicePackageOlder("", "0.0.1") {
		t.Error("no record: nothing is older")
	}
}

// The built-in standing in for a package is given the quota gateway's upstream as the built-in is, so a change of the
// gateway restarts it (the package's own program is not restarted: TestGatewayChangeDoesNotRestartInstalledVoice).
func TestGatewayChangeRestartsTheStandIn(t *testing.T) {
	needsVoiceModule(t)
	ctx := context.Background()
	h, phone := voiceMarketHub(t)
	setUpBuiltinVoice(t, h, true)
	addQuotaGateway(t, h, false) // no key yet: no upstream, so the upgrade is offered
	mid := stageOfficialVoice(t, h, phone, voicePackageDir(t, "0.0.1", false, false))
	handoffVoice(t, h, phone, mid)
	waitLong(t, "the built-in standing in", func() bool {
		hp := h.extensions.get(voiceExtensionID)
		return hp != nil && hp.proc != nil && hp.healthy(ctx)
	})
	hp := h.extensions.get(voiceExtensionID)
	if !hp.standIn.Load() || !h.extensions.voiceStandingIn(voiceExtensionID) || h.extensions.voiceUpstreamsID() != voiceExtensionID {
		t.Fatalf("stand-in %v, upstreams id %q", hp.standIn.Load(), h.extensions.voiceUpstreamsID())
	}
	if err := h.extensions.reg.SetSecret(ctx, "quota-relay", gatewaySecretKey, "gw-api-key-123456", "test"); err != nil {
		t.Fatal(err)
	}
	if h.extensions.voiceGatewaySpec(ctx) == nil {
		t.Fatal("the gateway gives no upstream")
	}
	if now := h.extensions.get(voiceExtensionID); now == hp {
		t.Fatal("the stand-in was not restarted for the gateway's upstream")
	}
	waitLong(t, "the stand-in again", func() bool {
		hp := h.extensions.get(voiceExtensionID)
		return hp != nil && hp.standIn.Load() && hp.proc != nil && hp.healthy(ctx)
	})
	cur := h.extensions.reg.SnapshotExact(voiceExtensionID)
	spec, err := h.extensions.specOf(ctx, cur, &hubExtension{id: voiceExtensionID})
	if err != nil || !slices.ContainsFunc(spec.Env, func(e string) bool { return strings.HasPrefix(e, "PERSONA_VOICE_GATEWAY_CONFIG=") }) {
		t.Fatalf("the stand-in's spec lacks the gateway's upstream: %v", err)
	}
}

// writeVoiceTools records an installed command-line tool for version of the voice package (what Registry.Tools reads)
// and answers its bin directory, which the package's own program has first on PATH.
func writeVoiceTools(t *testing.T, h *Manager, version string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "voice-tools-bin")
	dir := filepath.Join(h.extensions.reg.ToolsDir(voiceExtensionID), "versions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]extension.ResolvedTool{{Name: "helper", Version: "1", Bin: bin, Path: filepath.Join(bin, "helper")}})
	if err := os.WriteFile(filepath.Join(dir, version+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if len(h.extensions.reg.Tools(voiceExtensionID, version)) != 1 {
		t.Fatal("the tool is not read back")
	}
	return bin
}

// A package the owner sandboxed runs as installed, older or not: the built-in never runs in a sandbox, and the
// sandbox state that decides it is the one read when the stand-in is chosen (the stand-in is never confined).
func TestVoiceSandboxedOlderPackageRunsAsInstalled(t *testing.T) {
	needsVoiceModule(t)
	ctx := context.Background()
	h, phone := voiceMarketHub(t)
	setUpBuiltinVoice(t, h, false)
	mid := stageOfficialVoice(t, h, phone, voicePackageDir(t, "0.0.1", false, false))
	handoffVoice(t, h, phone, mid)
	if code, out := call(t, h.routes(), "PUT", "/api/v1/extensions/voice/-/sandbox", h.cfg.Token, `{"enabled": true}`); code != 200 {
		t.Fatalf("sandbox %d %v", code, out)
	}
	cur := h.extensions.reg.SnapshotExact(voiceExtensionID)
	if st := h.extensions.sandboxOf(ctx, cur); !st.applies || !st.Enabled {
		t.Fatalf("not sandboxed: %+v", st)
	}
	if q := h.extensions.voiceStandIn(ctx, cur); q != nil {
		t.Fatal("the built-in stands in for a sandboxed package")
	}
	hp := &hubExtension{id: voiceExtensionID}
	spec, err := h.extensions.specOf(ctx, cur, hp)
	if err != nil {
		t.Fatal(err)
	}
	if hp.standIn.Load() || spec.Command != filepath.Join(cur.Dir, "bin", "voice") {
		t.Fatalf("the sandboxed package does not run as installed: %s (stand-in %v)", spec.Command, hp.standIn.Load())
	}
}
