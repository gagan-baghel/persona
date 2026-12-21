//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/routinecheck"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type routineCheckHub struct {
	Hub     Hub
	result  proto.RoutineCheckResult
	err     error
	onCheck func(context.Context)
	calls   int
	machine string
}

func (h *routineCheckHub) deviceCall(ctx context.Context, p DeviceCall) (json.RawMessage, error) {
	if p.Method != proto.MethodRoutineCheck {
		return h.Hub.DeviceCall(ctx, p)
	}
	h.calls++
	h.machine = p.Device
	if h.onCheck != nil {
		h.onCheck(ctx)
	}
	if h.err != nil {
		return nil, h.err
	}
	return json.Marshal(h.result)
}

func TestRoutineCheckRun(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		result                                 proto.RoutineCheckResult
		err                                    error
		policy                                 string
		manual, retried, once, skipped, warned bool
	}{
		{name: "pass"},
		{name: "skip", result: proto.RoutineCheckResult{ExitCode: 1, Reason: "holiday"}, skipped: true},
		{name: "continue after timeout", err: context.DeadlineExceeded, warned: true},
		{name: "skip when offline", err: errors.New("offline"), policy: "skip", skipped: true},
		{name: "manual ignores skip", result: proto.RoutineCheckResult{ExitCode: 1}, manual: true},
		{name: "one-off ignores skip", result: proto.RoutineCheckResult{ExitCode: 1}, once: true},
		{name: "retry continues the admitted run", result: proto.RoutineCheckResult{ExitCode: 1}, retried: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := readyHub()
			h := &routineCheckHub{Hub: f, result: tc.result, err: tc.err}
			st := &memStore{}
			s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: h.deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
			task := schedule.Task{ID: "test", Title: "Brief", Prompt: "Summarize", Repeat: schedule.RepeatDaily, Time: "09:00", Facts: tc.skipped,
				RunIf: &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 1}, OnError: tc.policy}}
			now := time.Now()
			if tc.once {
				task.Repeat, task.At = schedule.RepeatOnce, now
			}
			setTasks(s, task)
			if _, err := s.schedule().RunTask(task, now, now, tc.manual, tc.retried); err != nil {
				t.Fatal(err)
			}
			r := lastRunOf(t, s, task.ID)
			if r.ConditionSkipped != tc.skipped || (r.RunIfError != "") != tc.warned || (r.Status == schedule.RunSkipped) != tc.skipped {
				t.Fatalf("unexpected run: %+v", r)
			}
			if (h.calls == 0) != (tc.manual || tc.once || tc.retried) {
				t.Fatalf("unexpected check count: %d", h.calls)
			}
			if !tc.skipped && (len(f.sends) == 0 || r.Retried != tc.retried) {
				t.Fatalf("run was not dispatched as expected: %+v", r)
			}
			if tc.skipped && (len(f.sends) != 0 || len(f.pushed()) != 0 || schedule.Counted(r)) {
				t.Fatalf("skip started work or counted as failure: %+v", r)
			}
			if tc.skipped {
				failures, total := s.todayFailures(t.Context(), "*", now, time.UTC)
				if len(failures) != 0 || total != 0 {
					t.Fatalf("condition skip counted in failure summary: total=%d, failures=%+v", total, failures)
				}
			}
			if tc.name == "skip" && r.Error != "holiday" {
				t.Fatalf("lost skip reason: %+v", r)
			}
		})
	}
}

func TestRoutineCheckApprovalUnaffectedByReversibleSettingsSwitch(t *testing.T) {
	s, _ := newReversibleSettingService(t, true)
	shown := make(chan proto.Interaction, 1)
	go answerArchiveCard(t, s, false, shown)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	approved, err := s.schedule().ApproveRoutineCheck(ctx, "server", "conv1", &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 1}})
	if err != nil || approved {
		t.Fatalf("run_if approval = %v, %v", approved, err)
	}
	if card := <-shown; card.Kind != proto.IxPermission || card.ToolName != "schedule_routine" {
		t.Fatalf("run_if card: %+v", card)
	}
}

func TestRoutineCheckUsesTaskExecutionComputer(t *testing.T) {
	for _, previous := range []string{"", "previous"} {
		t.Run("previous="+previous, func(t *testing.T) {
			f := readyHub()
			f.devices = append(f.devices, Device{ID: "other", Name: "Other computer", Online: true})
			h := &routineCheckHub{Hub: f, result: proto.RoutineCheckResult{ExitCode: 1, Reason: "nothing new"}}
			st := &memStore{}
			s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: h.deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
			task := schedule.Task{ID: "scoped", Title: "Check files", Prompt: "Summarize", Repeat: schedule.RepeatDaily, Time: "09:00",
				ExecutionMachineID: "other", RunMachineID: previous,
				RunIf: &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 1}}}
			setTasks(s, task)
			now := time.Now()
			if _, err := s.schedule().RunTask(task, now, now, false, false); err != nil {
				t.Fatal(err)
			}
			if h.calls != 1 || h.machine != "other" {
				t.Fatalf("pre-run command used %q instead of the selected computer; calls=%d", h.machine, h.calls)
			}
			if r := lastRunOf(t, s, task.ID); !r.ConditionSkipped || f.sent() != 0 {
				t.Fatalf("pre-run skip started a model turn: %+v sends=%d", r, f.sent())
			}
		})
	}
}

func scheduleRequestHeaders(s *Service, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/assistant/"+path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func ownerScheduleRequest(s *Service, method, path, body string) *httptest.ResponseRecorder {
	return scheduleRequestHeaders(s, method, path, body, map[string]string{RoleHeader: roleFull, assistantwire.PersonHeader: "1"})
}

func TestRoutineCheckUpdatePreservesAndClears(t *testing.T) {
	s, _, st := scheduleStorageFixture(t)
	const body = `{"title":"Daily","prompt":"Example","repeat":"daily","time":"09:00","enabled":true`
	for _, tc := range []struct {
		field string
		want  bool
	}{
		{field: `,"run_if":{"command":"check"}`, want: true},
		{want: true},
		{field: `,"run_if":null`},
	} {
		w := ownerScheduleRequest(s, "PUT", "tasks/daily", body+tc.field+"}")
		task, _ := taskByID(s, "daily")
		if w.Code != http.StatusOK || (task.RunIf != nil) != tc.want {
			t.Fatalf("PUT %s: %d %s, check=%+v", tc.field, w.Code, w.Body, task.RunIf)
		}
		if tc.want && task.RunIf.Timeout != proto.RoutineCheckDefaultTimeout {
			t.Fatalf("wrong default: %+v", task.RunIf)
		}
		if tc.field != "" && tc.want {
			if _, err := s.schedule().ToolScheduleRoutine(t.Context(), "", "", json.RawMessage(`{"id":"daily","enabled":false}`)); err != nil {
				t.Fatal(err)
			}
			task, _ := taskByID(s, "daily")
			if task.RunIf == nil {
				t.Fatal("tool update cleared the check")
			}
		}
		assertScheduleStored(t, s, st)
	}
	w := ownerScheduleRequest(s, "PUT", "tasks/daily", body+`,"run_if":{"command":"check","timeout_s":0}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "timeout_s") {
		t.Fatalf("invalid check: %d %s", w.Code, w.Body)
	}
}

func saveRoutineCheckForUpdateTest(t *testing.T, raw string) *Service {
	t.Helper()
	s, _, _ := scheduleStorageFixture(t)
	if raw == "" {
		return s
	}
	body := `{"title":"Daily","prompt":"Example","repeat":"daily","time":"09:00","enabled":true,"run_if":` + raw + `}`
	if w := ownerScheduleRequest(s, "PUT", "tasks/daily", body); w.Code != http.StatusOK {
		t.Fatalf("save run_if: %d %s", w.Code, w.Body)
	}
	attestScheduleOwner(t, s, "server", "conv1")
	return s
}

func routineUpdateArgs(raw string) json.RawMessage {
	return json.RawMessage(`{"id":"daily","run_if":` + raw + `,"user_requested":true}`)
}

func TestRoutineCheckUpdateUnchangedDoesNotAskAgain(t *testing.T) {
	for _, tc := range []struct {
		name, saved, update string
	}{
		{name: "identical", saved: `{"command":"check","timeout_s":30,"on_error":"skip"}`, update: `{"command":"check","timeout_s":30,"on_error":"skip"}`},
		{name: "default timeout made explicit", saved: `{"command":"check"}`, update: `{"command":"check","timeout_s":30}`},
		{name: "empty on_error made explicit", saved: `{"command":"check"}`, update: `{"command":"check","on_error":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := saveRoutineCheckForUpdateTest(t, tc.saved)
			before, _ := taskByID(s, "daily")
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			out, err := s.schedule().ToolScheduleRoutine(ctx, "server", "conv1", routineUpdateArgs(tc.update))
			if err != nil || !strings.Contains(out, "Saved") {
				t.Fatalf("unchanged run_if asked again or failed: out=%q err=%v pending=%+v", out, err, s.pendingQuestions())
			}
			after, _ := taskByID(s, "daily")
			if !reflect.DeepEqual(after.RunIf, before.RunIf) || len(s.pendingQuestions()) != 0 {
				t.Fatalf("unchanged run_if changed or left a card: before=%+v after=%+v pending=%+v", before.RunIf, after.RunIf, s.pendingQuestions())
			}
		})
	}
}

func TestRoutineCheckUpdateNewOrChangedAlwaysAsks(t *testing.T) {
	for _, tc := range []struct {
		name, saved, update string
	}{
		{name: "new check", update: `{"command":"check"}`},
		{name: "command", saved: `{"command":"check"}`, update: `{"command":"other"}`},
		{name: "timeout", saved: `{"command":"check"}`, update: `{"command":"check","timeout_s":31}`},
		{name: "on_error from empty to run", saved: `{"command":"check","on_error":""}`, update: `{"command":"check","on_error":"run"}`},
		{name: "on_error from run to skip", saved: `{"command":"check","on_error":"run"}`, update: `{"command":"check","on_error":"skip"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := saveRoutineCheckForUpdateTest(t, tc.saved)
			shown := make(chan proto.Interaction, 1)
			go answerArchiveCard(t, s, true, shown)
			out, err := s.schedule().ToolScheduleRoutine(t.Context(), "server", "conv1", routineUpdateArgs(tc.update))
			if err != nil || !strings.Contains(out, "Saved") {
				t.Fatalf("changed run_if was not approved and saved: out=%q err=%v", out, err)
			}
			card := <-shown
			if card.ToolName != "schedule_routine" {
				t.Fatalf("approval card = %+v", card)
			}
			want, err := schedule.ParseRoutineCheck(json.RawMessage(tc.update))
			if err != nil {
				t.Fatal(err)
			}
			after, _ := taskByID(s, "daily")
			if !reflect.DeepEqual(after.RunIf, want) {
				t.Fatalf("saved run_if = %+v, want %+v", after.RunIf, want)
			}
		})
	}
}

func TestRoutineCheckUpdateDeniedDoesNotChangeTask(t *testing.T) {
	s := saveRoutineCheckForUpdateTest(t, `{"command":"saved"}`)
	before, _ := taskByID(s, "daily")
	shown := make(chan proto.Interaction, 1)
	go answerArchiveCard(t, s, false, shown)
	out, err := s.schedule().ToolScheduleRoutine(t.Context(), "server", "conv1", routineUpdateArgs(`{"command":"changed"}`))
	if err != nil || !strings.Contains(out, "did not approve") {
		t.Fatalf("denied update: out=%q err=%v", out, err)
	}
	<-shown
	after, _ := taskByID(s, "daily")
	if !reflect.DeepEqual(after.RunIf, before.RunIf) {
		t.Fatalf("denied run_if change was saved: before=%+v after=%+v", before.RunIf, after.RunIf)
	}
}

type routineApprovalResult struct {
	allowed bool
	err     error
}

func callRoutineApproval(ctx context.Context, s *Service, machine, session string, check *schedule.RoutineCheck, results chan<- routineApprovalResult) {
	allowed, err := s.schedule().ApproveRoutineCheck(ctx, machine, session, check)
	results <- routineApprovalResult{allowed: allowed, err: err}
}

func receiveRoutineApproval(t *testing.T, results <-chan routineApprovalResult) routineApprovalResult {
	t.Helper()
	select {
	case result := <-results:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for run_if approval result")
		return routineApprovalResult{}
	}
}

func routineApprovalWaiters(s *Service) int {
	return s.schedule().RoutineCheckState().Waiters()
}

func TestRoutineCheckConcurrentIdenticalApprovalsShareDecision(t *testing.T) {
	s, _ := newReversibleSettingService(t, true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results := make(chan routineApprovalResult, 2)
	check := &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 30}, OnError: "skip"}
	go callRoutineApproval(ctx, s, "server", "conv1", check, results)
	waitFor(t, "the first run_if card", func() bool { return len(s.pendingQuestions()) == 1 })
	go callRoutineApproval(ctx, s, "server", "conv1", check, results)
	waitFor(t, "both callers sharing the in-flight run_if approval", func() bool { return routineApprovalWaiters(s) == 2 })
	cards := s.pendingQuestions()
	if len(cards) != 1 {
		t.Fatalf("identical in-flight run_if produced %d cards, want 1: %+v", len(cards), cards)
	}
	answerDirectionSettingCard(t, s, cards[0].ID, false)
	for range 2 {
		if result := receiveRoutineApproval(t, results); result.err != nil || result.allowed {
			t.Fatalf("shared denial = %+v, want unapproved without error", result)
		}
	}
}

func TestRoutineCheckConcurrentCallerCancellationKeepsSharedApproval(t *testing.T) {
	s, _ := newReversibleSettingService(t, true)
	firstCtx, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	secondCtx, cancelSecond := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelSecond()
	results := make(chan routineApprovalResult, 2)
	check := &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 30}}
	go callRoutineApproval(firstCtx, s, "server", "conv1", check, results)
	waitFor(t, "the first run_if card", func() bool { return len(s.pendingQuestions()) == 1 })
	go callRoutineApproval(secondCtx, s, "server", "conv1", check, results)
	waitFor(t, "both callers sharing the in-flight run_if approval", func() bool { return routineApprovalWaiters(s) == 2 })
	cards := s.pendingQuestions()
	if len(cards) != 1 {
		t.Fatalf("identical in-flight run_if produced %d cards, want 1: %+v", len(cards), cards)
	}
	cancelFirst()
	if result := receiveRoutineApproval(t, results); !errors.Is(result.err, context.Canceled) || result.allowed {
		t.Fatalf("cancelled caller = %+v, want context cancellation", result)
	}
	select {
	case result := <-results:
		t.Fatalf("second caller ended when the first caller cancelled: %+v", result)
	default:
	}
	answerDirectionSettingCard(t, s, cards[0].ID, true)
	if result := receiveRoutineApproval(t, results); result.err != nil || !result.allowed {
		t.Fatalf("remaining caller = %+v, want shared approval", result)
	}
}

func TestRoutineCheckConcurrentDifferentApprovalsDoNotShare(t *testing.T) {
	for _, tc := range []struct {
		name, machine, session, command, onError string
		timeout                                  int
	}{
		{name: "command", machine: "server", session: "conv1", command: "other"},
		{name: "timeout", machine: "server", session: "conv1", command: "check", timeout: 31},
		{name: "on_error", machine: "server", session: "conv1", command: "check", onError: "skip"},
		{name: "machine", machine: "other", session: "conv1", command: "check"},
		{name: "session", machine: "server", session: "conv2", command: "check"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newReversibleSettingService(t, true)
			ctx, cancel := context.WithCancel(t.Context())
			results := make(chan routineApprovalResult, 2)
			go callRoutineApproval(ctx, s, "server", "conv1", &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 30}}, results)
			waitFor(t, "the first run_if card", func() bool { return len(s.pendingQuestions()) == 1 })
			timeout := tc.timeout
			if timeout == 0 {
				timeout = 30
			}
			check := &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: tc.command, Timeout: timeout}, OnError: tc.onError}
			go callRoutineApproval(ctx, s, tc.machine, tc.session, check, results)
			waitFor(t, "a separate run_if card", func() bool { return len(s.pendingQuestions()) == 2 })
			cancel()
			for range 2 {
				if result := receiveRoutineApproval(t, results); result.err == nil || result.allowed {
					t.Fatalf("cancelled distinct approval = %+v", result)
				}
			}
		})
	}
}

func TestRoutineCheckCompletedApprovalIsNotReused(t *testing.T) {
	s, _ := newReversibleSettingService(t, true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	results := make(chan routineApprovalResult, 1)
	check := &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 30}}
	go callRoutineApproval(ctx, s, "server", "conv1", check, results)
	waitFor(t, "the first run_if card", func() bool { return len(s.pendingQuestions()) == 1 })
	first := s.pendingQuestions()[0]
	answerDirectionSettingCard(t, s, first.ID, true)
	if result := receiveRoutineApproval(t, results); result.err != nil || !result.allowed {
		t.Fatalf("first approval = %+v, want allowed", result)
	}

	go callRoutineApproval(ctx, s, "server", "conv1", check, results)
	waitFor(t, "a new card after the completed approval", func() bool { return len(s.pendingQuestions()) == 1 })
	second := s.pendingQuestions()[0]
	if second.ID == first.ID {
		t.Fatalf("completed approval was reused: %+v", second)
	}
	answerDirectionSettingCard(t, s, second.ID, false)
	if result := receiveRoutineApproval(t, results); result.err != nil || result.allowed {
		t.Fatalf("second decision = %+v, want a new denial", result)
	}
}

func TestRoutineCheckRESTWriteGate(t *testing.T) {
	master := map[string]string{RoleHeader: roleFull}
	extFull := map[string]string{RoleHeader: roleFull, assistantwire.PersonHeader: "1", ExtensionHeader: "ext-1"}
	owner := map[string]string{RoleHeader: roleFull, assistantwire.PersonHeader: "1"}
	assertForbidden := func(t *testing.T, label string, w *httptest.ResponseRecorder) {
		t.Helper()
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusForbidden || body["code"] != routinecheck.CodeNeedsDevice {
			t.Fatalf("%s: got %d %s, want 403 %q", label, w.Code, w.Body.String(), routinecheck.CodeNeedsDevice)
		}
	}

	t.Run("POST with run_if requires owner device", func(t *testing.T) {
		s, _, _ := scheduleStorageFixture(t)
		before, _ := scheduleState(s)
		payload := `{"title":"New","prompt":"Example","repeat":"daily","time":"09:00","enabled":true,"run_if":{"command":"test -f /tmp/ok"}}`
		for name, hdr := range map[string]map[string]string{"master": master, "ext_forged": extFull, "no_headers": {}} {
			assertForbidden(t, "POST "+name, scheduleRequestHeaders(s, http.MethodPost, "tasks", payload, hdr))
		}
		if after, _ := scheduleState(s); len(after) != len(before) {
			t.Fatalf("refused POST created a task: %d -> %d", len(before), len(after))
		}
		if w := scheduleRequestHeaders(s, http.MethodPost, "tasks", `{"title":"Plain","prompt":"Example","repeat":"daily","time":"09:00","enabled":true}`, master); w.Code != http.StatusOK {
			t.Fatalf("POST without run_if refused: %d %s", w.Code, w.Body.String())
		}
		if w := scheduleRequestHeaders(s, http.MethodPost, "tasks", `{"title":"NullCheck","prompt":"Example","repeat":"daily","time":"09:00","enabled":true,"run_if":null}`, master); w.Code != http.StatusOK {
			t.Fatalf("POST with null run_if refused: %d %s", w.Code, w.Body.String())
		}
		if w := scheduleRequestHeaders(s, http.MethodPost, "tasks", payload, owner); w.Code != http.StatusOK {
			t.Fatalf("owner POST with run_if failed: %d %s", w.Code, w.Body.String())
		}
	})

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		t.Run(method+" add modify preserve and clear", func(t *testing.T) {
			s, _, _ := scheduleStorageFixture(t)
			const base = `{"title":"Daily","prompt":"Example","repeat":"daily","time":"09:00","enabled":true`
			// Adding run_if as non-owner is refused without mutating the task.
			assertForbidden(t, method+" add", scheduleRequestHeaders(s, method, "tasks/daily", base+`,"run_if":{"command":"echo a"}}`, master))
			if task, _ := taskByID(s, "daily"); task.RunIf != nil {
				t.Fatalf("refused %s added run_if: %+v", method, task.RunIf)
			}
			// Owner device can add run_if.
			if w := scheduleRequestHeaders(s, method, "tasks/daily", base+`,"run_if":{"command":"echo a"}}`, owner); w.Code != http.StatusOK {
				t.Fatalf("owner %s add failed: %d %s", method, w.Code, w.Body.String())
			}
			saved, _ := taskByID(s, "daily")
			// Substantive changes (command, timeout_s, on_error) are refused for non-owner callers.
			for _, bad := range []string{
				`{"command":"echo b"}`,
				`{"command":"echo a","timeout_s":45}`,
				`{"command":"echo a","on_error":"skip"}`,
				`{"command":"echo a","on_error":"run"}`,
			} {
				assertForbidden(t, method+" change "+bad, scheduleRequestHeaders(s, method, "tasks/daily", base+`,"run_if":`+bad+`}`, master))
				assertForbidden(t, method+" ext "+bad, scheduleRequestHeaders(s, method, "tasks/daily", base+`,"run_if":`+bad+`}`, extFull))
				if after, _ := taskByID(s, "daily"); !reflect.DeepEqual(after.RunIf, saved.RunIf) {
					t.Fatalf("refused %s mutated run_if: got %+v, want %+v", method, after.RunIf, saved.RunIf)
				}
			}
			// Ordinary edits without run_if or carrying an identical/default-normalized run_if are allowed.
			for _, okBody := range []string{
				`{"title":"Renamed","prompt":"Updated","repeat":"cron","cron":"0 9 * * 1-5","enabled":false}`,
				`{"title":"EchoExact","prompt":"Updated","repeat":"cron","cron":"0 10 * * 1-5","enabled":true,"run_if":{"command":"echo a","timeout_s":30,"on_error":""}}`,
			} {
				if w := scheduleRequestHeaders(s, method, "tasks/daily", okBody, master); w.Code != http.StatusOK {
					t.Fatalf("non-owner ordinary %s failed: %d %s", method, w.Code, w.Body.String())
				}
				if after, _ := taskByID(s, "daily"); !reflect.DeepEqual(after.RunIf, saved.RunIf) {
					t.Fatalf("ordinary %s altered run_if: got %+v, want %+v", method, after.RunIf, saved.RunIf)
				}
			}
			// Owner device can modify run_if.
			if w := scheduleRequestHeaders(s, method, "tasks/daily", base+`,"run_if":{"command":"echo b","timeout_s":15,"on_error":"skip"}}`, owner); w.Code != http.StatusOK {
				t.Fatalf("owner %s modify failed: %d %s", method, w.Code, w.Body.String())
			}
			// Clearing run_if (null) reduces privilege and is allowed for non-owner callers.
			if w := scheduleRequestHeaders(s, method, "tasks/daily", base+`,"run_if":null}`, master); w.Code != http.StatusOK {
				t.Fatalf("non-owner %s clear run_if failed: %d %s", method, w.Code, w.Body.String())
			}
			if after, _ := taskByID(s, "daily"); after.RunIf != nil {
				t.Fatalf("%s clear left run_if: %+v", method, after.RunIf)
			}
		})
	}
}

func TestRoutineCheckModelReloadAppliesToCurrentRun(t *testing.T) {
	newFixture := func(t *testing.T) (*fakeHub, *routineCheckHub, *Service) {
		t.Helper()
		f := readyHub()
		f.zshrc = map[string][]proto.Launcher{
			"server": {
				{Name: "claude", Agent: "claude"},
				{Name: "codex", Agent: "codex"},
			},
		}
		h := &routineCheckHub{Hub: f}
		st := &memStore{}
		s := withSettings(t, f, New(Options{Hub: &hubOver{Hub: f, deviceCall: h.deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
		return f, h, s
	}

	t.Run("patch updates launcher and model for this run", func(t *testing.T) {
		f, h, s := newFixture(t)
		task := schedule.Task{
			ID:      "patrol",
			Title:   "Patrol",
			Prompt:  "Check status",
			Repeat:  schedule.RepeatDaily,
			Time:    "09:00",
			Enabled: true,
			RunIf:   &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 5}},
		}
		setTasks(s, task)
		setModel(t, s, "task.patrol", ModelBinding{Provider: "launcher.claude", Model: "old-model", Effort: "low"})

		h.onCheck = func(context.Context) {
			w := request(s, http.MethodPatch, "/api/v1/model-config/purposes/task.patrol",
				`{"revision":1,"provider":"launcher.codex","model":"new-model","effort":"high"}`)
			if w.Code != http.StatusOK {
				t.Errorf("PATCH model-config during run_if: %d %s", w.Code, w.Body.String())
			}
		}

		now := time.Now()
		if _, err := s.schedule().RunTask(task, now, now, false, false); err != nil {
			t.Fatal(err)
		}
		if h.calls != 1 {
			t.Fatalf("check calls = %d, want 1", h.calls)
		}
		sent := f.lastSend(t)
		if sent["launcher"] != "codex" || sent["model"] != "new-model" || sent["effort"] != "high" {
			t.Fatalf("run used stale pre-run_if model: sent=%v", sent)
		}
		r := lastRunOf(t, s, task.ID)
		if r.Status != schedule.RunOK || r.Execution == nil || r.Execution.Launcher != "codex" || r.Execution.Model != "new-model" || r.Execution.Effort != "high" {
			t.Fatalf("unexpected run execution evidence: %+v", r)
		}
	})

	t.Run("patch from existing run session starts new conversation on updated model", func(t *testing.T) {
		f, h, s := newFixture(t)
		f.known["prior-sess"] = true
		task := schedule.Task{
			ID:           "patrol",
			Title:        "Patrol",
			Prompt:       "Check status",
			Repeat:       schedule.RepeatDaily,
			Time:         "09:00",
			Enabled:      true,
			RunMachineID: "server",
			RunSessionID: "prior-sess",
			RunLauncher:  "claude",
			RunIf:        &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 5}},
		}
		setTasks(s, task)
		setModel(t, s, "task.patrol", ModelBinding{Provider: "launcher.claude", Model: "old-model"})
		prevExec, err := s.schedule().TaskExecution(t.Context(), task, true, ModelBinding{Provider: "launcher.claude", Model: "old-model"})
		if err != nil {
			t.Fatal(err)
		}
		prevExec.Cwd, err = s.prepareSpace(t.Context(), "server", "")
		if err != nil {
			t.Fatal(err)
		}
		task.RunExecution = &prevExec
		setTasks(s, task)

		h.onCheck = func(context.Context) {
			w := request(s, http.MethodPatch, "/api/v1/model-config/purposes/task.patrol",
				`{"revision":1,"provider":"launcher.codex","model":"new-model"}`)
			if w.Code != http.StatusOK {
				t.Errorf("PATCH model-config during run_if: %d %s", w.Code, w.Body.String())
			}
		}

		now := time.Now()
		sess, err := s.schedule().RunTask(task, now, now, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if sess.SessionID == "prior-sess" {
			t.Fatalf("run resumed incompatible prior session %q instead of starting on updated model", sess.SessionID)
		}
		sent := f.lastSend(t)
		if sent["launcher"] != "codex" || sent["model"] != "new-model" || sent["session_id"] == "prior-sess" {
			t.Fatalf("unexpected send params after run_if model change: %v", sent)
		}
		r := lastRunOf(t, s, task.ID)
		if r.Status != schedule.RunOK || r.Conversation != "new" || r.ConversationReason != "execution_changed" ||
			r.Execution == nil || r.Execution.Launcher != "codex" || r.Execution.Model != "new-model" {
			t.Fatalf("unexpected run record: %+v", r)
		}
	})

	t.Run("fresh_each_run task with source session stays in its own conversation after reload", func(t *testing.T) {
		f, h, s := newFixture(t)
		f.known["source-conv"] = true
		task := schedule.Task{
			ID:           "patrol",
			Title:        "Patrol",
			Prompt:       "Check status",
			Repeat:       schedule.RepeatDaily,
			Time:         "09:00",
			Enabled:      true,
			MachineID:    "server",
			SessionID:    "source-conv",
			FreshEachRun: true,
			RunIf:        &schedule.RoutineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "check", Timeout: 5}},
		}
		setTasks(s, task)

		h.onCheck = func(context.Context) {
			w := request(s, http.MethodPatch, "/api/v1/model-config/purposes/task.patrol",
				`{"revision":0,"provider":"launcher.codex","model":"new-model"}`)
			if w.Code != http.StatusOK {
				t.Errorf("PATCH model-config during run_if: %d %s", w.Code, w.Body.String())
			}
		}

		now := time.Now()
		sess, err := s.schedule().RunTask(task, now, now, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if sess.SessionID == "source-conv" {
			t.Fatalf("fresh_each_run task leaked back into source conversation %q after run_if reload", sess.SessionID)
		}
		sent := f.lastSend(t)
		if sent["launcher"] != "codex" || sent["model"] != "new-model" || sent["session_id"] == "source-conv" {
			t.Fatalf("unexpected send params for fresh_each_run after run_if model change: %v", sent)
		}
		r := lastRunOf(t, s, task.ID)
		if r.Status != schedule.RunOK || r.Conversation != "new" || r.Execution == nil ||
			r.Execution.Launcher != "codex" || r.Execution.Model != "new-model" {
			t.Fatalf("unexpected run record: %+v", r)
		}
	})
}
