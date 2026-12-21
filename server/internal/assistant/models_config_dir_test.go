//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/startops"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A new conversation starts in the chosen profile unless it names its own, is a guest's or runs on another agent; a
// node too old for config_dir starts it as before.
func TestNewConversationStartsInTheMainChatsProfile(t *testing.T) {
	const legacy = models.AssistantConfigDirLegacy
	for _, tc := range []struct {
		name    string
		p       StartParams
		setting string
		older   bool
		want    []any // config_dir of each call, including refusals
	}{
		{"not chosen", StartParams{}, "", false, []any{nil}},
		{"chosen", StartParams{}, legacy, false, []any{legacy}},
		{"own", StartParams{ConfigDir: "~/.config/claude-assistant"}, legacy, false, []any{"~/.config/claude-assistant"}},
		{"guest", StartParams{GuestTools: []string{}}, legacy, false, []any{nil}},
		{"codex", StartParams{Launcher: "codex"}, legacy, false, []any{nil}},
		{"explicit non-Claude", StartParams{Launcher: "codex", ConfigDir: legacy}, legacy, false, []any{legacy}},
		{"older node", StartParams{}, legacy, true, []any{legacy, nil}},
		{"codex the hub cannot tell", StartParams{Launcher: "codex-work"}, legacy, false, []any{legacy, nil}},
		// An extension's /agent inherits from Agents but uses the main chat's profile.
		{"lark.agent", StartParams{Purpose: "lark.agent"}, legacy, false, []any{legacy}},
		{"lark.agent guest", StartParams{Purpose: "lark.agent", GuestTools: []string{}}, legacy, false, []any{nil}},
		// The Inbox AI twin must stay out of the user's profile.
		{"inbox.agent", StartParams{Purpose: models.PurposeAgent, Origin: OriginInbox}, legacy, false, []any{nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.settings = &Settings{MachineID: "server"}
			f.refuseConfigDir = tc.older
			if tc.p.Launcher == "codex-work" {
				f.launcherList = nil
			}
			s := newTestService(t, f)
			if tc.setting != "" {
				setModel(t, s, "assistant", ModelBinding{ConfigDir: tc.setting})
			}
			tc.p.Text, tc.p.Untitled = "hello", true
			_, err := s.Start(t.Context(), tc.p)
			refused := tc.p.Launcher == "codex" && tc.p.ConfigDir != ""
			if (err != nil) != refused || refused && len(f.sends) != 0 {
				t.Fatalf("start err %v, sends %v", err, f.sends)
			}
			var asked []any
			for _, p := range profileCalls(t, f, DeviceAssistantSend) {
				asked = append(asked, p["config_dir"])
			}
			if !slices.Equal(asked, tc.want) || !refused && (len(f.sends) != 1 || tc.p.Launcher != "" && f.sends[0]["launcher"] != tc.p.Launcher) {
				t.Fatalf("asked in %v, want %v, started as %v", asked, tc.want, f.sends)
			}
		})
	}
}

func profileCalls(t *testing.T, f *fakeHub, method string) []map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var calls []map[string]any
	for _, c := range f.calls {
		if c.Method == method {
			var params map[string]any
			if err := json.Unmarshal(c.Params, &params); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, params)
		}
	}
	return calls
}

func TestNewConversationLostProfileReply(t *testing.T) {
	f := newFakeHub().withMachine()
	f.failAssistant = &rpc.Error{Code: proto.CodeNodeOutdated, Data: json.RawMessage(`{"delivered":"unknown","retryable":true}`)}
	s := newServiceOn(t, f, struct {
		*memStore
		*startops.MemStore
	}{&memStore{}, startops.NewMemStore(nil, 1)})
	setModel(t, s, "assistant", ModelBinding{ConfigDir: models.AssistantConfigDirLegacy})
	req := assistantwire.HTTPRequest{Method: "POST", Path: "/api/v1/assistant/conversations", Body: []byte(`{"prompt":"hello"}`),
		Header: map[string][]string{startops.OpIDHeader: {"33333333-3333-4333-8333-333333333333"}}}
	for range 2 {
		res, err := serveHTTP(t.Context(), s, req, nil)
		if err != nil || res.Status != 409 {
			t.Fatalf("response %v, err %v", res, err)
		}
	}
	if calls := profileCalls(t, f, DeviceAssistantSend); len(calls) != 1 || calls[0]["config_dir"] != models.AssistantConfigDirLegacy {
		t.Fatalf("unexpected dispatches %v", calls)
	}
}

// The spare process waits for the next new conversation, which adopts it only in the same profile
// (node/assistant_spare.go): it is warmed there, and without it on a node too old for config_dir.
func TestWarmSpareStartsInTheMainChatsProfile(t *testing.T) {
	for _, older := range []bool{false, true} {
		f := newFakeHub().withMachine()
		f.settings = &Settings{MachineID: "server"}
		f.refuseConfigDir = older
		s := newTestService(t, f)
		setModel(t, s, "assistant", ModelBinding{ConfigDir: models.AssistantConfigDirLegacy})
		s.warm("")
		warms := profileCalls(t, f, DeviceAssistantWarm)
		if len(warms) == 0 || warms[0]["config_dir"] != models.AssistantConfigDirLegacy ||
			older && (len(warms) != 2 || warms[1]["config_dir"] != nil) || !older && len(warms) != 1 {
			t.Fatalf("older=%v: warmed %v", older, warms)
		}
	}
}

// The spare on a launcher whose agent the hub cannot tell is asked for in the main chat's profile: the node refuses one
// for another agent than Claude Code before starting anything, and the spare is warmed again without it (#6884).
func TestWarmSpareOnALauncherTheHubCannotTell(t *testing.T) {
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Launcher: "codex-work"}
	f.launcherList = nil
	s := newTestService(t, f)
	setModel(t, s, "assistant", ModelBinding{ConfigDir: models.AssistantConfigDirLegacy})
	s.warm("")
	var warms []any
	for _, p := range profileCalls(t, f, DeviceAssistantWarm) {
		warms = append(warms, p["config_dir"])
	}
	if want := []any{models.AssistantConfigDirLegacy, nil}; !slices.Equal(warms, want) {
		t.Fatalf("warmed in %v, want %v", warms, want)
	}
}

// After /clear the spare must match the carried launcher's profile and fingerprint for the start to adopt it.
func TestWarmSpareForACarriedPickStartsInTheMainChatsProfile(t *testing.T) {
	for _, tc := range []struct {
		pick  string
		older bool
		want  any // nil: not sent
	}{
		{`{"launcher":"claude","model":"opus"}`, false, models.AssistantConfigDirLegacy},
		{`{"launcher":"claude","model":"opus"}`, true, nil},
		{`{"launcher":"cx","model":"gpt-5"}`, false, nil},
	} {
		ctx := context.Background()
		s, f := pickFixture(t)
		f.refuseConfigDir = tc.older
		setModel(t, s, "assistant", ModelBinding{Provider: "launcher.gw", ConfigDir: models.AssistantConfigDirLegacy})
		if r := putPick(t, s, "main", tc.pick); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		if _, err := s.clearMain(ctx, ""); err != nil {
			t.Fatal(err)
		}
		s.warm("")
		warms := profileCalls(t, f, DeviceAssistantWarm)
		if len(warms) == 0 {
			t.Fatalf("%s older=%v: not warmed", tc.pick, tc.older)
		}
		warm := warms[len(warms)-1]
		if code, sess := startConv(t, s, `{"prompt":"hi","main":true}`); code != 200 {
			t.Fatalf("%s older=%v: start %d %+v", tc.pick, tc.older, code, sess)
		}
		start := f.lastSend(t)
		if start["config_dir"] != tc.want {
			t.Fatalf("%s older=%v: started in %v, want %v", tc.pick, tc.older, start["config_dir"], tc.want)
		}
		for _, k := range []string{"launcher", "model_fingerprint", "config_dir"} {
			if warm[k] != start[k] {
				t.Fatalf("%s older=%v: %s warmed %v, started %v", tc.pick, tc.older, k, warm[k], start[k])
			}
		}
	}
}
