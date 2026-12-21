package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The root's test helpers the moved tests use (#23574). The root keeps its own copies for its integration tests.

// Synthetic accepted dev samples, all on the gateway Claude candidate (the active profile runs every dev task there),
// in acceptance order, with these tier statistics: n = 1 → p50 110, FP 1; n = 5 → 105, 1;
// n = 6 → 107.5, 5/6; n = 7 → 105, 6/7.
var trialSamples = []struct {
	minutes int
	pass    bool
}{{110, true}, {28, true}, {105, true}, {180, true}, {100, true}, {120, false}, {60, true}, {115, true}}

// trialStats is the dev tier's efficiency after the first n samples.
func trialStats(n int) TierStats {
	var rows []db.ModelRoutingSample
	for _, s := range trialSamples[:n] {
		rows = append(rows, db.ModelRoutingSample{Tier: "dev", Launcher: "gw-claude", Model: "claude-opus-5-5", ActualMinutes: s.minutes, FirstPass: s.pass})
	}
	return TierStatsOf(rows)
}

// testDecl is a hub with one gateway channel served over Messages (native) and Responses (an experimental bridge for
// m-exp), run by Claude Code and Codex through two aliases, on m1 (in scope, everything ready) and m2 (out of scope).
func testDecl() ExecDecl {
	d := ExecDecl{Runtimes: MergeRuntimeCaps(BuiltinRuntimeCaps(), nil), Channels: map[string]proto.ChannelSupply{},
		Machines: map[string]proto.MachineReadiness{}}
	d.Channels["gw"] = proto.ChannelSupply{Name: "gw", Kind: proto.ChannelManaged,
		Endpoints: []proto.WireProtocol{proto.ProtocolAnthropicMessages, proto.ProtocolOpenAIResponses},
		Models: []proto.ChannelModel{
			{Canonical: "m1", Efforts: []string{"low", "high"}, Edges: []proto.ChannelEdge{
				{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeNative},
				{Protocol: proto.ProtocolOpenAIResponses, Tier: proto.EdgeBridgedStable}}},
			{Canonical: "m-exp", Edges: []proto.ChannelEdge{
				{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeNative},
				{Protocol: proto.ProtocolOpenAIResponses, Tier: proto.EdgeBridgedExperimental, Warnings: []string{"tool calls may be dropped"}}}},
		}}
	d.Machines["m1"] = proto.MachineReadiness{Machine: "m1", Online: true, Known: true, Runtimes: []string{"claude", "codex"},
		Channels: []string{"gw"}}
	d.Machines["m2"] = proto.MachineReadiness{Machine: "m2", Online: true, Known: true, Runtimes: []string{"claude"}}
	d.Aliases = []ExecAlias{
		{Name: "gw-claude", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw"}},
		{Name: "gw-codex", Spec: proto.ExecutionSpec{Runtime: "codex", Channel: "gw"}},
	}
	d.Channels = RunnableRuntimes(d.Channels, d.Runtimes)
	return d
}

func reasonCodes(v ExecVerdict) []proto.CombinationReasonCode {
	var out []proto.CombinationReasonCode
	for _, r := range v.Reasons {
		out = append(out, r.Code)
	}
	return out
}

func importRequest(mux http.Handler, method, body string) *httptest.ResponseRecorder {
	r := httptest.NewRecorder()
	mux.ServeHTTP(r, httptest.NewRequest(method, "/api/v1/launchers/import?machine=m1", strings.NewReader(body)))
	return r
}

func importAnswer(t *testing.T, mux http.Handler, body string) LauncherImportResult {
	t.Helper()
	r := importRequest(mux, "POST", body)
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	var res LauncherImportResult
	if err := json.Unmarshal(r.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// switchDecl is two Messages channels (one folding its effort into the model id), a Responses one and a Gemini one,
// each run by an alias per runtime that speaks it.
func switchDecl() ExecDecl {
	d := ExecDecl{Runtimes: MergeRuntimeCaps(BuiltinRuntimeCaps(), nil), Channels: map[string]proto.ChannelSupply{},
		Machines: map[string]proto.MachineReadiness{}}
	msgs := []proto.WireProtocol{proto.ProtocolAnthropicMessages}
	d.Channels["gw"] = proto.ChannelSupply{Name: "gw", Kind: proto.ChannelManaged, Endpoints: msgs,
		Models: channelModels([]proto.ProviderModel{{ID: "g-high"}, {ID: "g-xhigh"}, {ID: "opus"}}, "")}
	d.Channels["gw2"] = proto.ChannelSupply{Name: "gw2", Kind: proto.ChannelManaged, Endpoints: msgs}
	d.Channels["oa"] = proto.ChannelSupply{Name: "oa", Kind: proto.ChannelManaged, Endpoints: []proto.WireProtocol{proto.ProtocolOpenAIResponses}}
	d.Channels["gem"] = proto.ChannelSupply{Name: "gem", Kind: proto.ChannelManaged, Endpoints: []proto.WireProtocol{proto.ProtocolGeminiNative}}
	d.Aliases = []ExecAlias{
		{Name: "gw", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw"}},
		{Name: "gw2", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw2"}},
		{Name: "oa-codex", Spec: proto.ExecutionSpec{Runtime: "codex", Channel: "oa"}},
		{Name: "gem-agy", Spec: proto.ExecutionSpec{Runtime: "agy", Channel: "gem"}},
	}
	return d
}

const importKeyA = "sk-test-import-a"

const importKeyB = "sk-test-import-b"

const importHeader = "X-Test-Secret: hdr-test-value"

func ptr[T any](v T) *T { return &v }

func policyTier(policy string) ModelTier {
	return ModelTier{
		Launcher:        "claude",
		Model:           "m0",
		Description:     "Development",
		CandidatePolicy: policy,
		Candidates: []TierCandidate{
			{Launcher: "claude", Model: "m0"},
			{Launcher: "codex", Model: "m1"},
		},
	}
}

func paceAt(now time.Time, label string, minutes int, elapsed time.Duration, used float64, model string) proto.UsageWindow {
	reset := now.Add(time.Duration(minutes)*time.Minute - elapsed)
	return proto.UsageWindow{Label: label, WindowMinutes: minutes, UsedPercent: used, ResetsAt: &reset, Model: model}
}

func syntheticMultiProtocolChannel() StoredChannel {
	return StoredChannel{
		Name:        "relaygate",
		DisplayName: "RelayGate",
		BaseURL:     "https://relaygate.example.test",
		Endpoints: []proto.ChannelEndpoint{
			{Protocol: proto.ProtocolAnthropicMessages, API: true},
			{Protocol: proto.ProtocolOpenAIResponses},
			{Protocol: proto.ProtocolGeminiNative},
		},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
		Models: []proto.ChannelModel{
			{
				Canonical:     "claude-opus-5-5",
				Name:          "Claude Opus 5.5",
				Family:        "claude",
				Efforts:       []string{"low", "medium", "high", "xhigh", "max"},
				DefaultEffort: "high",
				Edges:         []proto.ChannelEdge{{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeNative}},
			},
			{
				Canonical:     "claude-sonnet-5-5",
				Name:          "Claude Sonnet 5.5",
				Family:        "claude",
				Efforts:       []string{"low", "medium", "high"},
				DefaultEffort: "high",
				Edges: []proto.ChannelEdge{
					{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeNative},
					{Protocol: proto.ProtocolOpenAIResponses, Tier: proto.EdgeBridgedExperimental},
				},
			},
			{
				Canonical:     "gpt-6.2-sol",
				Name:          "GPT-6.2 Sol",
				Family:        "gpt",
				Efforts:       []string{"low", "medium", "high", "xhigh"},
				DefaultEffort: "high",
				Edges:         []proto.ChannelEdge{{Protocol: proto.ProtocolOpenAIResponses, Tier: proto.EdgeNative}},
			},
			{
				Canonical:     "gemini-4-neon",
				Name:          "Gemini 4 Neon",
				Family:        "gemini",
				Efforts:       []string{"low", "medium", "high", "xhigh"},
				DefaultEffort: "high",
				Edges: []proto.ChannelEdge{
					{Protocol: proto.ProtocolGeminiNative, Tier: proto.EdgeNative},
					{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeBridgedStable},
				},
			},
			{
				Canonical: "gemini-4-argon",
				Name:      "Gemini 4 Argon",
				Family:    "gemini",
				Edges:     []proto.ChannelEdge{{Protocol: proto.ProtocolGeminiNative, Tier: proto.EdgeNative}},
			},
		},
		AliasNames: []ChannelAliasName{
			{Runtime: "claude", Name: "relaygate"},
			{Runtime: "codex", Name: "relaygate-codex"},
			{Runtime: "agy", Name: "agy-relaygate"},
			{API: "messages", Name: "relaygate_api"},
		},
	}
}

// newMigratedDatabase is a database of its own next to the test's with sets' migrations applied, a copy of a template
// migrated once per test binary. When the test ends it goes back for the binary's next test (dbtest.Return): emptied
// once it is found to be what a fresh copy is, or dropped. A test that changes the structure on purpose calls
// freshDatabases first; tests needing an unmigrated database must call newDatabase instead.
func newMigratedDatabase(t testing.TB, sets db.Sets) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	migratedTemplates.Lock()
	tpl, ok := migratedTemplates.dbs[sets]
	if !ok {
		url, err := dbtest.Template(ctx, base)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d, err := db.Open(ctx, url, sets)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d.Close()
		tpl = db.DatabaseName(url)
		migratedTemplates.dbs[sets] = tpl
	}
	migratedTemplates.Unlock()
	if wantsFresh(t) {
		name := dbtest.Scratch(base) // under the run's name: swept with it when the run is killed (#18958)
		url, err := dbtest.Clone(ctx, base, tpl, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if admin, err := pgx.Connect(context.Background(), base); err == nil {
				_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
				_ = admin.Close(context.Background())
			}
		})
		return url
	}
	url, err := dbtest.Copy(ctx, base, tpl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, url); err != nil {
			t.Logf("dbtest: database not reused: %v", err)
		}
	})
	return url
}

// freshDatabases has newMigratedDatabase give t and its subtests new copies of the template, dropped when they end,
// instead of databases other tests gave back (dbtest.Copy): for a test that changes a database's structure on purpose
// (a trigger or a constraint that makes a write fail, a table it renames or drops, the move to a database of the
// manager's own), so that its database is never handed on, even when it undid the change.
func freshDatabases(t *testing.T) {
	t.Helper()
	freshOnly.Store(t.Name(), true)
	t.Cleanup(func() { freshOnly.Delete(t.Name()) })
}

// A runtime's launchers as a node lists them (node/runtimes_registry.go: the source is the runtime's id): agy, which
// can run the main chat, and a DSH one.
var (
	agyRuntimeLauncher = proto.Launcher{Name: "agy", Source: "antigravity", Agent: "agy", Assistant: true}
	dshRuntimeLauncher = proto.Launcher{Name: "dsh", Source: "dsh", Agent: "dsh"}
)

func requireExternalError(t *testing.T, err error, suffix string) {
	t.Helper()
	if err == nil || err.Error() != i18n.Err("external-adapter."+suffix).Error() {
		t.Fatalf("got %v, want external-adapter.%s", err, suffix)
	}
}

// richLauncherView fills every sensitive field LauncherView carries, so the whitelist test below fails when a new
// field leaks into the extension's answer.
func richLauncherView() LauncherView {
	return LauncherView{
		Kind:        "launcher",
		Agent:       "claude",
		API:         "messages",
		Name:        "gw",
		DisplayName: "Gateway",
		Source:      "persona",
		BaseURL:     "https://gw.example.com",
		Model:       "m1",
		SmallModel:  "m1s",
		Args:        []string{"--dangerously-skip-permissions"},
		HasKey:      true,
		Auth:        "api_key",
		Machines:    []string{"server", "mac"},
		RCFiles:     []string{"~/.zshrc"},
		Stale:       []string{"work"},
		Versions:    map[string]string{"server": "2.0.0"},
		Models: []proto.ProviderModel{{
			ID:              "m1",
			Name:            "Model One",
			ContextWindow:   200000,
			MaxOutputTokens: 8192,
			Efforts:         []string{"low", "high"},
			Price:           &proto.ModelPrice{Input: 3, Output: 15},
		}},
		HasHeaders:  true,
		HeaderNames: []string{"X-Api-Header"},
		HasEnv:      true,
		Proxy:       "http://proxy.example.net:8080",
		NoProxy:     "localhost",
		Effort:      "high",
		Origin:      "zshrc:gw@server",
		KeyMachines: []string{"server"},
		KeyReference: &SecretReferenceView{
			Provider:  "secret-provider",
			Reference: "gw-key",
		},
		MachineKeyReferences: map[string]*SecretReferenceView{
			"mac": {Provider: "secret-provider", Reference: "gw-mac-key"},
		},
		Definitions: map[string]string{"server": "gw() { curl ... }"},
		Details:     map[string]proto.LauncherDetail{"server": {Auth: "api_key"}},
		Pi:          true,
		Channel:     "relaygate",
	}
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "prompts", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := writeGolden(path, got); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (UPDATE_GOLDEN=1 writes it)", name, err)
	}
	if got != string(want) {
		t.Errorf("%s differs from %s\n--- got ---\n%s\n--- want ---\n%s", name, path, got, want)
	}
}

var migratedTemplates = struct {
	sync.Mutex
	dbs map[db.Sets]string
}{dbs: map[db.Sets]string{}}

// wantsFresh says whether t or a test it runs under asked for freshDatabases.
func wantsFresh(t testing.TB) bool {
	for name := t.Name(); ; {
		if _, ok := freshOnly.Load(name); ok {
			return true
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return false
		}
		name = name[:i]
	}
}

// freshOnly names the tests (and so their subtests) that asked for freshDatabases.
var freshOnly sync.Map

// writeGolden does not let a narrowly selected partition's incomplete render erase a real fixture (#12482).
func writeGolden(path, got string) error {
	if got == "" {
		if old, err := os.ReadFile(path); err == nil && len(old) > 0 {
			return fmt.Errorf("%s: refusing to replace a nonempty golden with an empty render", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(got), 0o644)
}
