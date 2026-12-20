package models

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// profileHost is the fixture's host where every conversation runs on its own machine (LogicalExecutionMachine) and no
// external adapter refuses a launcher (LogicalAdapterPick).
type profileHost struct{ *serviceHost }

func (profileHost) LogicalExecutionMachine(_ context.Context, machine, _ string) string {
	return machine
}

func (profileHost) LogicalAdapterPick(context.Context, string, proto.Session, string) error {
	return nil
}

// profileFixture is a machine with native claude and managed Claude Code connections: gw-key and gw-b on API keys, which
// share a private profile, and gw-oauth signed in through its own. gw-key skips the agent's own service, which the
// machine runs, so it can't run there.
// Its conversations "main", "bg" and "side" run on gw-key, "native" on claude; "main" is the main chat.
func profileFixture(t *testing.T) (*Component, *serviceHost) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	s := newTestService(t, f)
	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw-key", Agent: "claude", BaseURL: "https://gw-key.example", APIKey: "example-key", OwnService: proto.OwnServiceSkip}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw-b", Agent: "claude", BaseURL: "https://gw-b.example", APIKey: "example-key-b"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw-oauth", Agent: "claude", BaseURL: "https://gw-oauth.example"}})
	f.ownServices = map[string]proto.OwnServiceState{"server/claude": {Agent: "claude", Known: true, Own: true}}
	setSettings(t, s, func(v *rootSettings) { v.Main = "main" })
	row := func(sid, launcher string) proto.Session {
		return proto.Session{SessionID: sid, Assistant: true, Agent: "claude", Launcher: launcher, Status: proto.StatusIdle}
	}
	f.setSessions("server", row("main", "gw-key"), row("bg", "gw-key"), row("side", "gw-key"), row("native", "claude"))
	s.host = profileHost{f}
	return s, f
}

// A message relayed to the main chat or the background supervisor (RelayMainModel, RelayBackgroundModel) keeps gw-key,
// the connection it runs on, when the default moves out of its private profile (claude, gw-oauth), as one the owner
// types does, and follows one in it (gw-b). Neither puts in the purpose's permission mode: the conversation keeps its own.
func TestRelayModelsKeepTheManagedProfile(t *testing.T) {
	s, _ := profileFixture(t)
	relays := map[string]func(context.Context, string, string, map[string]any){"main": s.RelayMainModel, "bg": s.RelayBackgroundModel}
	for _, def := range []string{"gw-b", "gw-oauth", "claude"} {
		setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher." + def, PermissionMode: "acceptEdits"})
		for sid, relay := range relays {
			p := map[string]any{"session_id": sid, "text": "notice"}
			relay(t.Context(), "server", sid, p)
			if want := map[string]any{"gw-b": "gw-b"}[def]; p["launcher"] != want || p["permission_mode"] != nil {
				t.Fatalf("default %s: the message relayed to %s: %v, want launcher %v and no permission mode", def, sid, p, want)
			}
		}
	}
}

// A message to a conversation on gw-key, which can't run here, passes over a configured substitute that would leave
// its private profile (claude) for the next one (gw-b), and the note names the one it runs on. With only claude
// configured nothing is sent, and the refusal names claude. A new conversation keeps no profile and takes claude, as
// does one running on claude itself.
func TestRecoverySubstituteKeepsTheManagedProfile(t *testing.T) {
	rootWaitsM7(t) // the root's TestMain gave every test these waits
	fastLauncherRecoveryM7(t)
	s, f := profileFixture(t)
	finish := func(sid string, fallbacks ...string) (map[string]any, string, error) {
		f.mu.Lock()
		f.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"gw-key": fallbacks}}}
		f.mu.Unlock()
		ctx, note := WithLauncherNote(t.Context())
		p := map[string]any{"launcher": "gw-key"}
		err := s.FinishAndCheckSendModel(ctx, "server", sid, PurposeMain, p, false, false)
		return p, *note, err
	}
	for _, tc := range []struct {
		sid, want string
		fallbacks []string
	}{
		{"side", "gw-b", []string{"claude", "gw-b"}},
		{"side", "gw-b", []string{"gw-b", "claude"}},
		{"", "claude", []string{"claude", "gw-b"}},
		{"native", "claude", []string{"claude", "gw-b"}},
	} {
		p, note, err := finish(tc.sid, tc.fallbacks...)
		other := map[string]string{"gw-b": "claude", "claude": "gw-b"}[tc.want]
		if err != nil || p["launcher"] != tc.want || !strings.Contains(note, tc.want) || strings.Contains(note, other) {
			t.Fatalf("%q with %v: runs on %v, note %q (%v), want %s", tc.sid, tc.fallbacks, p["launcher"], note, err, tc.want)
		}
	}
	var refusal *i18n.Message
	p, note, err := finish("side", "claude")
	if !errors.As(err, &refusal) || refusal.Key != "assistant-start.launcher_substitute_leaves_profile" ||
		refusal.Args["to"] != "claude" || refusal.Args["launcher"] != "gw-key" || note != "" || p["launcher"] != "gw-key" {
		t.Fatalf("with only claude configured: %v, note %q, params %v", err, note, p)
	}
	if _, _, err := finish("side"); !errors.As(err, &refusal) || refusal.Key != "assistant-start.launcher_no_substitute" {
		t.Fatalf("with no substitute configured: %v, want the refusal it gives today", err)
	}
}

// What a relayed message is checked against is what ApplyModel would put on it, not only the purpose's own binding: the
// main chat's execution pool (which the background supervisor inherits) and the supervisor's role fallback while gw-key
// fails its health check. One out of gw-key's private profile keeps gw-key, for a message the owner types too
// (DefaultLeavesProfile); one in it (gw-b) is followed. A relay to a conversation the hub has no row for keeps what it ran.
func TestRelayModelsCheckWhatTheyWouldRun(t *testing.T) {
	ctx := t.Context()
	s, f := profileFixture(t)
	relays := map[string]func(context.Context, string, string, map[string]any){"main": s.RelayMainModel, "bg": s.RelayBackgroundModel}
	purposes := map[string]string{"main": PurposeMain, "bg": PurposeSupervise}
	relayed := func(what string, want any, sids ...string) {
		t.Helper()
		for _, sid := range sids {
			p := map[string]any{"session_id": sid, "text": "notice"}
			relays[sid](ctx, "server", sid, p)
			if leaves := s.DefaultLeavesProfile(ctx, "server", s.DefaultOf(purposes[sid]), "gw-key"); p["launcher"] != want || leaves != (want == nil) {
				t.Errorf("%s: the message relayed to %s runs on %v (one typed leaves the profile: %v), want %v", what, sid, p["launcher"], leaves, want)
			}
		}
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.gw-key"})
	pool := &fakePurposePoolPort{nodePools: map[string]proto.ExecutionPoolID{"chat": "chat"}, results: map[string]proto.ExecutionPoolResolveResult{}}
	s.SetPoolPort(pool)
	chat := proto.ExecutionPoolID("chat")
	if err := s.WriteModelRecord(ctx, PurposeMain, modelRecordOf(t, s, PurposeMain).Revision, assistantwire.ModelBinding{Provider: "launcher.gw-key"}, nil, false, &chat); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"claude", "gw-oauth", "gw-b"} {
		pool.results["chat"] = proto.ExecutionPoolResolveResult{PoolID: "chat", Kind: proto.ExecutionPoolNode, Machine: "server", Launcher: to,
			Verdict: proto.CombinationVerdict{Level: proto.CombinationAllowed}}
		relayed("the pool's "+to, map[string]any{"gw-b": "gw-b"}[to], "main", "bg")
	}
	s.SetPoolPort(nil)
	s.RecordHealth(ctx, "server", "gw-key", HealthResult{Ok: false, Agent: "claude", Err: "upstream 503", Kind: ErrKindOther})
	for _, to := range []string{"claude", "gw-b"} {
		role := ModelRecord{Revision: modelRecordOf(t, s, PurposeSupervise).Revision + 1, Binding: assistantwire.ModelBinding{Provider: "launcher.gw-key"},
			Role: &supervisionRole{Fallbacks: []TierCandidate{{Launcher: to}}}}
		if err := s.host.Store().PutSetting(ctx, ModelRecordKey(PurposeSupervise), role); err != nil {
			t.Fatal(err)
		}
		relayed("the supervisor's fallback "+to, map[string]any{"gw-b": "gw-b"}[to], "bg")
	}
	if err := s.host.Store().PutSetting(ctx, ModelRecordKey(PurposeSupervise), ModelRecord{}); err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude"})
	f.setSessions("server")
	for sid, relay := range relays {
		p := map[string]any{"session_id": sid}
		if relay(ctx, "server", sid, p); p["launcher"] != nil {
			t.Errorf("a relay to %s, which the hub has no row for, runs on %v", sid, p["launcher"])
		}
	}
}

// movingPool is execution pool "chat" whose candidate moves on every read, between gw-b and claude, as when a health
// result changes between two reads of it: since restart its reads answer first, then the other, in turn.
type movingPool struct {
	first string
	reads atomic.Int32
}

func (p *movingPool) restart(first string) {
	p.first = first
	p.reads.Store(0)
}

func (*movingPool) LookupNodePool(context.Context, string) (proto.ExecutionPoolID, error) {
	return "chat", nil
}

func (p *movingPool) ResolvePurposePool(context.Context, string, string) (proto.ExecutionPoolResolveResult, error) {
	launcher := p.first
	if p.reads.Add(1)%2 == 0 {
		launcher = map[string]string{"gw-b": "claude", "claude": "gw-b"}[p.first]
	}
	return proto.ExecutionPoolResolveResult{PoolID: "chat", Kind: proto.ExecutionPoolNode, Machine: "server", Launcher: launcher,
		Verdict: proto.CombinationVerdict{Level: proto.CombinationAllowed}}, nil
}

// A relay to the main chat or the background supervisor on gw-key, and a message the owner types to them
// (DefaultLeavesProfile, then Default.Apply), read the main chat's pool once, and run on the candidate they checked,
// though the pool moves on every read: gw-b, in gw-key's private profile, is followed; claude keeps gw-key.
func TestDefaultIsReadOnceForTheCheckAndTheApply(t *testing.T) {
	ctx := t.Context()
	s, _ := profileFixture(t)
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.gw-key"})
	pool, chat := &movingPool{}, proto.ExecutionPoolID("chat")
	s.SetPoolPort(pool)
	if err := s.WriteModelRecord(ctx, PurposeMain, modelRecordOf(t, s, PurposeMain).Revision, assistantwire.ModelBinding{Provider: "launcher.gw-key"}, nil, false, &chat); err != nil {
		t.Fatal(err)
	}
	relays := map[string]func(context.Context, string, string, map[string]any){"main": s.RelayMainModel, "bg": s.RelayBackgroundModel}
	purposes := map[string]string{"main": PurposeMain, "bg": PurposeSupervise}
	for _, first := range []string{"gw-b", "claude"} {
		want := map[string]any{"gw-b": "gw-b"}[first]
		for sid, relay := range relays {
			pool.restart(first)
			p := map[string]any{"session_id": sid, "text": "notice"}
			if relay(ctx, "server", sid, p); p["launcher"] != want || pool.reads.Load() != 1 {
				t.Errorf("pool first on %s: the relay to %s runs on %v after %d reads, want %v after one", first, sid, p["launcher"], pool.reads.Load(), want)
			}
			pool.restart(first)
			def, typed := s.DefaultOf(purposes[sid]), map[string]any{"session_id": sid}
			leaves := s.DefaultLeavesProfile(ctx, "server", def, "gw-key")
			if err := def.Apply(ctx, typed); err != nil || leaves != (want == nil) || !leaves && typed["launcher"] != want || pool.reads.Load() != 1 {
				t.Errorf("pool first on %s: a message typed to %s leaves the profile: %v, runs on %v (%v) after %d reads, want %v after one",
					first, sid, leaves, typed["launcher"], err, pool.reads.Load(), want)
			}
		}
	}
}
