//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/spaceanchor"
	"github.com/nwverse/persona/server/internal/assistant/spaceprofileadapt/spacetest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAnchorTodoSpaceChecksConversationSources(t *testing.T) {
	s := newTestService(t, newFakeHub())
	s.convSpaces.learnLocked("a", "space-a")
	s.convSpaces.learnLocked("b", "space-b")
	check := func(id string, todo Todo, want string, wantOK bool) {
		t.Helper()
		putTodo(s, todo)
		if got, ok := s.anchorTodoSpace(context.Background(), id); got != want || ok != wantOK {
			t.Errorf("%s: got %q,%v want %q,%v", id, got, ok, want, wantOK)
		}
	}
	check("t1", Todo{ID: "t1", ConversationID: "a", Origin: "a", Supervision: &Supervision{Supervisor: "a"}, Spaces: []TodoSpace{{Space: "space-b"}}}, "space-a", true)
	check("t2", Todo{ID: "t2", ConversationID: "a", Origin: "b"}, "", false)
	check("t3", Todo{ID: "t3", Supervision: &Supervision{Supervisor: "a"}}, "space-a", true)
	check("t4", Todo{ID: "t4", ConversationID: "a", Supervision: &Supervision{Supervisor: "b"}}, "", false)
	check("t5", Todo{ID: "t5", Origin: "missing"}, "", false)
}

func TestContextInjectsAnchorOnlyInMatchingSpace(t *testing.T) {
	s, _, _ := documentService(t)
	repo := s.store().(spaceanchor.Repository)
	if _, err := spaceanchor.Save(context.Background(), repo, "qa-plain", spaceanchor.Card{
		ID: "anchor", Title: "Anchor title", Goal: "Anchor goal", Active: true}, 0, nil); err != nil {
		t.Fatal(err)
	}
	s.convSpaces.learnLocked("space-session", "qa-plain")
	got := s.Context(context.Background(), ContextParams{SessionID: "space-session", MachineID: "server"}).Text
	if !strings.Contains(got, "<discussion-anchor>") || !strings.Contains(got, "Anchor title") {
		t.Fatalf("matching space lacks anchor:\n%s", got)
	}
	s.convSpaces.learnLocked("other-session", "qa-elsewhere")
	got = s.Context(context.Background(), ContextParams{SessionID: "other-session", MachineID: "server"}).Text
	if strings.Contains(got, "<discussion-anchor>") {
		t.Fatalf("other/unknown space received anchor:\n%s", got)
	}
}

// Track conversations stay isolated while the main space keeps its snapshot.
func TestContextOfATrackConversationIsItsOwn(t *testing.T) {
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Main: "m1"}
	f.setSessions("server", proto.Session{SessionID: "m1", MachineID: "server", Assistant: true},
		proto.Session{SessionID: "side", MachineID: "server", Assistant: true},
		proto.Session{SessionID: "health1", MachineID: "server", Assistant: true, Space: SpaceHealth},
		proto.Session{SessionID: "plain1", MachineID: "server", Assistant: true, Space: "qa-plain"})
	s := newTestService(t, f)
	ctx := context.Background()
	text := func(id string) string {
		return s.Context(ctx, ContextParams{SessionID: id, MachineID: "server"}).Text
	}
	for id, head := range map[string]string{"health1": "**这是健康空间的对话**", "plain1": "**这是「qa-plain」空间的对话**"} {
		got := text(id)
		if !strings.HasPrefix(got, head) || !strings.Contains(got, "\n- 现在：") || !strings.Contains(got, "- 回答语言：简体中文") {
			t.Errorf("%s: not its track's context:\n%s", id, got)
		}
		spacetest.Isolation(t, id, got, spaceContextMax)
	}
	if got := text("m1"); !strings.HasPrefix(got, "**这是主对话**") || !strings.Contains(got, "- Agents：") {
		t.Errorf("the main conversation lost its snapshot:\n%s", got)
	}
	if got := text("side"); strings.Contains(got, "- Agents：") || !strings.Contains(got, "- 在线的电脑：") || strings.Contains(got, "空间的对话") {
		t.Errorf("a side conversation of the main space lost its snapshot:\n%s", got)
	}
}

func assertSpaceContextOutput(t *testing.T, label, space, got string) {
	t.Helper()
	if space == "" {
		spacetest.MainOutput(t, label, got)
		return
	}
	wantHead := map[string]string{SpaceHealth: "**这是健康空间的对话**", "qa-plain": "**这是「QA plain」空间的对话**"}[space]
	if wantHead == "" {
		wantHead = "**这是「" + space + "」空间的对话**"
	}
	spacetest.SpaceOutput(t, label, space, wantHead, got, spaceContextMax)
}

func nodeContextAnswer(t *testing.T, s *Service, machine string, body map[string]any) ContextResult {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	out, handled, err := s.nodeAnswer(context.Background(), machine, "assistant.context", raw)
	if err != nil || !handled {
		t.Fatalf("assistant.context(%v): handled=%v err=%v", body, handled, err)
	}
	res, ok := out.(ContextResult)
	if !ok {
		t.Fatalf("assistant.context(%v): unexpected result %T", body, out)
	}
	return res
}

// Even older nodes without cwd need space isolation before the session is published (#17557).
func TestSpaceFirstMessageContextDuringStart(t *testing.T) {
	for _, space := range []string{SpaceHealth, "qa-plain", ""} {
		t.Run("space="+space, func(t *testing.T) {
			ctx := context.Background()
			s, hub, _ := spaceMDService(t)
			const sid = "00000000-0000-4000-8000-000000000757"
			var cwd string
			queried := false
			s.hub = &hubOver{Hub: hub, deviceCall: func(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
				if p.Method == DeviceAssistantPrepare {
					var in struct {
						Dir string `json:"dir"`
					}
					if err := json.Unmarshal(p.Params, &in); err != nil {
						return nil, err
					}
					return json.Marshal(map[string]any{"cwd": hub.devices[0].Home + "/" + in.Dir})
				}
				if p.Method != DeviceAssistantSend {
					return hub.DeviceCall(ctx, p)
				}
				var in struct {
					Cwd string `json:"cwd"`
				}
				if err := json.Unmarshal(p.Params, &in); err != nil {
					return nil, err
				}
				cwd, queried = in.Cwd, true
				if _, ok := s.session(ctx, "server", sid); ok {
					t.Fatal("session already published before first context request")
				}
				// Current node: Claude (new session id + cwd) and Codex (empty session id + cwd).
				claudeWithCwd := nodeContextAnswer(t, s, "server", map[string]any{"session_id": sid, "cwd": cwd})
				assertSpaceContextOutput(t, "claude+cwd", space, claudeWithCwd.Text)

				codexWithCwd := nodeContextAnswer(t, s, "server", map[string]any{"session_id": "", "cwd": cwd})
				assertSpaceContextOutput(t, "codex+cwd", space, codexWithCwd.Text)

				// Older node without cwd: both Claude (new session id) and Codex (empty session id).
				claudeOldNode := nodeContextAnswer(t, s, "server", map[string]any{"session_id": sid})
				assertSpaceContextOutput(t, "claude-old-node", space, claudeOldNode.Text)

				codexOldNode := nodeContextAnswer(t, s, "server", map[string]any{"session_id": ""})
				assertSpaceContextOutput(t, "codex-old-node", space, codexOldNode.Text)

				return json.Marshal(map[string]any{"session_id": sid})
			}}
			sess, err := s.Start(ctx, StartParams{Text: "Synthetic first turn", Space: space})
			if err != nil {
				t.Fatal(err)
			}
			if !queried || sess.SessionID != sid || cwd == "" {
				t.Fatalf("Start did not exercise assistant.send: sess=%+v cwd=%q", sess, cwd)
			}
			// After Start returns, the noted space persists even with a contradictory cwd.
			contradictory := "/home/u/.persona/assistant"
			if space == "" {
				contradictory = "/home/u/.persona/tracks/qa-plain"
			}
			after := nodeContextAnswer(t, s, "server", map[string]any{"session_id": sid, "cwd": contradictory})
			assertSpaceContextOutput(t, "post-start-authoritative", space, after.Text)

			// In-flight tracking is cleared once Start finishes: an unrelated unknown session falls back to main.
			unrelated := nodeContextAnswer(t, s, "server", map[string]any{"session_id": "unknown-after-start"})
			assertSpaceContextOutput(t, "post-start-unrelated", "", unrelated.Text)
		})
	}
}

// Concurrent starts keep the main snapshot out of ambiguous sessions.
func TestSpaceConcurrentStartsContextIsolation(t *testing.T) {
	ctx := context.Background()
	s, hub, _ := spaceMDService(t)
	if _, err := s.updateSettings(ctx, func(v *Settings) error {
		v.MachineID = "server"
		v.Main = "main-existing"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	devices := s.devs.(spaceDevs).fleetDevs
	devices.setSessions("server", []proto.Session{{SessionID: "main-existing", MachineID: "server", Assistant: true}})

	entered := make(chan string, 2)
	release := make(chan struct{})
	s.hub = &hubOver{Hub: hub, deviceCall: func(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
		if p.Method == DeviceAssistantPrepare {
			var in struct {
				Dir string `json:"dir"`
			}
			if err := json.Unmarshal(p.Params, &in); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"cwd": hub.devices[0].Home + "/" + in.Dir})
		}
		if p.Method != DeviceAssistantSend {
			return hub.DeviceCall(ctx, p)
		}
		var in struct {
			Cwd          string `json:"cwd"`
			NewSessionID string `json:"new_session_id"`
		}
		if err := json.Unmarshal(p.Params, &in); err != nil {
			return nil, err
		}
		entered <- in.Cwd
		<-release
		sid := in.NewSessionID
		if sid == "" {
			sid = "started-" + in.Cwd
		}
		return json.Marshal(map[string]any{"session_id": sid})
	}}

	errs := make(chan error, 2)
	go func() {
		_, err := s.Start(ctx, StartParams{Text: "space msg", Space: "qa-plain", NewSessionID: "pre-space-id"})
		errs <- err
	}()
	go func() {
		_, err := s.Start(ctx, StartParams{Text: "main msg", Space: ""})
		errs <- err
	}()

	cwd1, cwd2 := <-entered, <-entered
	var spaceCwd, mainCwd string
	for _, c := range []string{cwd1, cwd2} {
		if strings.Contains(c, "qa-plain") {
			spaceCwd = c
		} else {
			mainCwd = c
		}
	}
	if spaceCwd == "" || mainCwd == "" {
		close(release)
		t.Fatalf("expected one space cwd and one main cwd, got %q and %q", cwd1, cwd2)
	}

	// Current node: cwd disambiguates both concurrent starts accurately.
	assertSpaceContextOutput(t, "concurrent-space-cwd", "qa-plain",
		nodeContextAnswer(t, s, "server", map[string]any{"session_id": "new-space", "cwd": spaceCwd}).Text)
	assertSpaceContextOutput(t, "concurrent-main-cwd", "",
		nodeContextAnswer(t, s, "server", map[string]any{"session_id": "new-main", "cwd": mainCwd}).Text)

	// Pre-assigned NewSessionID disambiguates even without cwd.
	assertSpaceContextOutput(t, "concurrent-preassigned-id", "qa-plain",
		nodeContextAnswer(t, s, "server", map[string]any{"session_id": "pre-space-id"}).Text)

	// Older node without cwd and unknown session id: fail closed (never leak main snapshot).
	ambiguous := nodeContextAnswer(t, s, "server", map[string]any{"session_id": "new-unknown"})
	for _, leak := range []string{"Agents", "在线的电脑", "飞书", "待办", "知识库", "主对话"} {
		if strings.Contains(ambiguous.Text, leak) {
			close(release)
			t.Fatalf("ambiguous concurrent start without cwd leaked %q:\n%s", leak, ambiguous.Text)
		}
	}

	// Already-known main conversation is unaffected by concurrent space starts.
	existingMain := nodeContextAnswer(t, s, "server", map[string]any{"session_id": "main-existing"})
	if !strings.HasPrefix(existingMain.Text, "**这是主对话**") || !strings.Contains(existingMain.Text, "- Agents：") {
		close(release)
		t.Fatalf("existing main conversation lost its snapshot:\n%s", existingMain.Text)
	}

	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

// A failed start releases its in-flight space record so later requests do not stay pinned to that space.
func TestSpaceFailedStartClearsInFlightSpace(t *testing.T) {
	ctx := context.Background()
	s, hub, _ := spaceMDService(t)
	refused := errors.New("runtime refused to start")
	s.hub = &hubOver{Hub: hub, deviceCall: func(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
		if p.Method == DeviceAssistantPrepare {
			var in struct {
				Dir string `json:"dir"`
			}
			if err := json.Unmarshal(p.Params, &in); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"cwd": hub.devices[0].Home + "/" + in.Dir})
		}
		if p.Method == DeviceAssistantSend {
			inFlight := nodeContextAnswer(t, s, "server", map[string]any{"session_id": "failing-start"})
			assertSpaceContextOutput(t, "in-flight-before-fail", "qa-plain", inFlight.Text)
			return nil, refused
		}
		return hub.DeviceCall(ctx, p)
	}}
	if _, err := s.Start(ctx, StartParams{Text: "will fail", Space: "qa-plain"}); !errors.Is(err, refused) {
		t.Fatalf("expected refused error, got %v", err)
	}
	after := nodeContextAnswer(t, s, "server", map[string]any{"session_id": "after-fail"})
	assertSpaceContextOutput(t, "after-failed-start", "", after.Text)
}
