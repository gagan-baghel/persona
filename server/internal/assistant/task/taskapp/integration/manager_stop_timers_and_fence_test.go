package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/dbpools"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func registerAskCard(t *testing.T, s *assistant.Service, hub *stopGateHub, ix proto.Interaction) func() {
	t.Helper()
	ready := make(chan struct{})
	var once sync.Once
	hub.hookMu.Lock()
	prev := hub.onTell
	hub.onTell = func(event string, params any) {
		if event == assistantwire.EventFleetInteraction {
			if fi, ok := params.(assistantwire.FleetInteraction); ok && fi.Interaction.ID == ix.ID {
				once.Do(func() { close(ready) })
			}
		}
		if prev != nil {
			prev(event, params)
		}
	}
	hub.hookMu.Unlock()
	askCtx, cancelAsk := context.WithCancel(t.Context())
	t.Cleanup(cancelAsk)
	go func() { _, _ = s.AskCard(askCtx, ix) }()
	waitChan(t, "AskCard registered "+ix.ID, 5*time.Second, ready)
	return cancelAsk
}

func feishuReadyStatusJSON() json.RawMessage {
	raw, _ := json.Marshal(assistantwire.FeishuStatus{
		Ready:    true,
		Enabled:  true,
		Owner:    "ou_owner",
		PairedAt: time.Unix(100, 0),
		Features: assistantwire.FeishuFeatures{Main: true, Reports: true, ReportSteps: true, Cards: true, Agents: true},
	})
	return raw
}

// TestManagerStopDisarmsReportTimersAndCancelsPostReportAsks proves that reports.go disarms pending report timers on
// stop, refuses requeueReports timers after stop, and cancels in-flight postReportAsks with the stop context.
func TestManagerStopDisarmsReportTimersAndCancelsPostReportAsks(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	t.Run("disarms_pending_timer_and_blocks_requeue", func(t *testing.T) {
		database := openIsolatedManagerDB(t)
		if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
			t.Fatal(err)
		}
		hub := newStopGateHub(t)
		s0 := newStopGateService(t, hub, database, nil, nil)
		todoID := createStopGateTodo(t, s0, hub, "01a27901-rpt-a", "Report timer disarm task")
		s0.Close()
		_ = todoID

		var postStopPosts atomic.Int64
		var stoppedFlag atomic.Bool
		postEntered, postRelease := make(chan struct{}), make(chan struct{})
		var enteredOnce, releaseOnce sync.Once
		rel := func() { releaseOnce.Do(func() { close(postRelease) }) }
		t.Cleanup(rel)

		ix := proto.Interaction{
			ID: "ix-rpt-requeue-1", MachineID: "box", SessionID: "01a27901-rpt-a",
			Kind: "question", Questions: []proto.Question{{Question: "Proceed with migration?", Options: []proto.QuestionOption{{Label: "Yes"}}}},
			CreatedAt: time.Now().UTC(),
		}
		hub.hookMu.Lock()
		hub.onDeviceCall = func(ctx context.Context, p assistant.DeviceCall) (bool, json.RawMessage, error) {
			if p.Method == assistantwire.DeviceInteractionsList {
				raw, _ := json.Marshal(map[string]any{"interactions": []proto.Interaction{ix}})
				return true, raw, nil
			}
			return false, nil, nil
		}
		hub.onAppCall = func(ctx context.Context, p assistant.AppCall) (bool, json.RawMessage, error) {
			if p.AppID == assistantwire.AppFeishu {
				switch p.Method {
				case assistantwire.FeishuStatusGet:
					return true, feishuReadyStatusJSON(), nil
				case assistantwire.FeishuPost:
					if stoppedFlag.Load() {
						postStopPosts.Add(1)
					}
					enteredOnce.Do(func() { close(postEntered) })
					select {
					case <-ctx.Done():
						return true, nil, ctx.Err()
					case <-postRelease:
						return true, nil, errors.New("transport failed")
					}
				}
			}
			return false, nil, nil
		}
		hub.hookMu.Unlock()

		s1 := newStopGateService(t, hub, database, map[string]time.Duration{
			"report_delay": 15 * time.Millisecond,
			"report_retry": 15 * time.Millisecond,
		}, nil)
		stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))

		// Put ix into s1's live fleet interactions via AskCard and wait for registration so taskWaits is deterministic.
		cancelAsk := registerAskCard(t, s1, hub, ix)
		defer cancelAsk()
		waitRow := rr5Codex("01a27901-rpt-a", "box", "Parent", proto.StatusIdle, proto.StateNeedsYou, time.Now().UTC(), 15)
		waitRow.PendingInteractions = 1
		hub.setSessions("box", waitRow)
		rr5NodeSessions(s1, "box", waitRow)
		s1.InteractionRaised(t.Context(), assistant.InteractionRaised{Interaction: ix})
		s1.InteractionAnnounced(t.Context(), assistant.InteractionAnnounced{Interaction: ix})
		waitChan(t, "sendReports FeishuPost", 8*time.Second, postEntered)

		// Stop Manager 1 while FeishuPost is in flight: post fails, requeueReports must NOT arm a retry timer.
		stopMgr()
		waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
		stoppedFlag.Store(true)
		rel()

		// Wait long enough that a requeued 15ms retry timer would have fired multiple times if armed.
		firedAfterStop := pollUntil(120*time.Millisecond, func() bool { return postStopPosts.Load() > 0 })
		s1.Close()
		if firedAfterStop {
			t.Fatalf("report retry timer fired %d FeishuPost call(s) after BusHub.Run stopped", postStopPosts.Load())
		}
	})

	t.Run("cancels_inflight_postReportAsks", func(t *testing.T) {
		database := openIsolatedManagerDB(t)
		if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
			t.Fatal(err)
		}
		hub := newStopGateHub(t)
		s0 := newStopGateService(t, hub, database, nil, nil)
		_ = createStopGateTodo(t, s0, hub, "01a27901-rpt-b", "Report ask cancel task")
		s0.Close()

		askEntered, askRelease := make(chan struct{}), make(chan struct{})
		var enteredOnce, releaseOnce sync.Once
		var askCancelled atomic.Bool
		var postCount atomic.Int64
		rel := func() { releaseOnce.Do(func() { close(askRelease) }) }
		t.Cleanup(rel)

		ix := proto.Interaction{
			ID: "ix-rpt-ask-1", MachineID: "box", SessionID: "01a27901-rpt-b",
			Kind: "question", Questions: []proto.Question{{Question: "Choose option?", Options: []proto.QuestionOption{{Label: "A"}}}},
			CreatedAt: time.Now().UTC(),
		}
		hub.hookMu.Lock()
		hub.onDeviceCall = func(ctx context.Context, p assistant.DeviceCall) (bool, json.RawMessage, error) {
			if p.Method == assistantwire.DeviceInteractionsList {
				raw, _ := json.Marshal(map[string]any{"interactions": []proto.Interaction{ix}})
				return true, raw, nil
			}
			return false, nil, nil
		}
		hub.onAppCall = func(ctx context.Context, p assistant.AppCall) (bool, json.RawMessage, error) {
			if p.AppID == assistantwire.AppFeishu {
				switch p.Method {
				case assistantwire.FeishuStatusGet:
					// ReportSteps=false + Reports=true routes reportNeeds straight into postReportAsks.
					raw, _ := json.Marshal(assistantwire.FeishuStatus{
						Ready: true, Enabled: true, Owner: "ou_owner", PairedAt: time.Unix(100, 0),
						Features: assistantwire.FeishuFeatures{Main: true, Reports: true, ReportSteps: false, Cards: false, Agents: true},
					})
					return true, raw, nil
				case assistantwire.FeishuPost:
					postCount.Add(1)
					enteredOnce.Do(func() { close(askEntered) })
					select {
					case <-ctx.Done():
						askCancelled.Store(true)
						return true, nil, ctx.Err()
					case <-askRelease:
						return true, json.RawMessage(`{"message_id":"om_ask_1"}`), nil
					}
				}
			}
			return false, nil, nil
		}
		hub.hookMu.Unlock()

		s1 := newStopGateService(t, hub, database, map[string]time.Duration{
			"report_delay": 15 * time.Millisecond,
			"report_retry": 15 * time.Millisecond,
		}, nil)
		stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))

		cancelAsk := registerAskCard(t, s1, hub, ix)
		defer cancelAsk()
		waitRow := rr5Codex("01a27901-rpt-b", "box", "Parent", proto.StatusIdle, proto.StateNeedsYou, time.Now().UTC(), 15)
		waitRow.PendingInteractions = 1
		hub.setSessions("box", waitRow)
		rr5NodeSessions(s1, "box", waitRow)
		s1.InteractionRaised(t.Context(), assistant.InteractionRaised{Interaction: ix})
		s1.InteractionAnnounced(t.Context(), assistant.InteractionAnnounced{Interaction: ix})
		waitChan(t, "postReportAsks FeishuPost", 8*time.Second, askEntered)

		stopMgr()
		waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
		rel()
		s1.Close()

		if !askCancelled.Load() {
			t.Fatalf("postReportAsks FeishuPost context was NOT cancelled when BusHub.Run stopped (posts=%d)", postCount.Load())
		}
	})
}

// TestManagerStopDrainsReportLineAndCancelsModelCall proves that report_line.go goReportLine cancels its setting read
// (reportLines.Report) and model paraphrase call on stop and is drained by drainInflight before BusHub.Run returns.
func TestManagerStopDrainsReportLineAndCancelsModelCall(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newStopGateHub(t)
	s0 := newStopGateService(t, hub, database, nil, nil)
	_ = createStopGateTodo(t, s0, hub, "01a27901-rline-a", "Report line drain task")
	s0.Close()

	// Hold Setting("assistant.report_lines") inside reportLines.Report: on merge base report_line.go passes
	// context.Background() so stopTasks never cancels it; on head judging.Ctx cancels it immediately.
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	var settingCancelled atomic.Bool
	rel := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(rel)

	st1 := &holdingSettingStore{
		DB:  database,
		key: "assistant.report_lines",
		onRead: func(ctx context.Context) {
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-ctx.Done():
				settingCancelled.Store(true)
			case <-release:
			}
		},
	}

	s1 := newStopGateService(t, hub, st1, nil, nil)
	stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))

	doneTool := make(chan error, 1)
	go func() {
		_, err := runAgentToolOn(t, s1, "box", "01a27901-rline-a", "report_to_supervisor", map[string]any{
			"kind": "progress", "text": "Migration step 3 completed with 0 errors",
		})
		doneTool <- err
	}()
	waitChan(t, "reportLines.Report Setting read", 8*time.Second, entered)

	stopMgr()
	waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
	rel()
	if err := <-doneTool; err != nil {
		t.Fatalf("report_to_supervisor: %v", err)
	}
	s1.Close()

	if !settingCancelled.Load() {
		t.Fatal("reportLines.Report Setting context was NOT cancelled when BusHub.Run stopped (still using context.Background)")
	}
}

type holdingSettingStore struct {
	*db.DB
	key    string
	onRead func(ctx context.Context)
}

func (s *holdingSettingStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == s.key && s.onRead != nil {
		s.onRead(ctx)
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	return s.DB.Setting(ctx, key, out)
}

// TestManagerStopCancelsAcceptanceRetryAndReminder proves that acceptance_loop.go retryAcceptance (:143) and
// remindAcceptance (:261) cancel in-flight Feishu card posts when BusHub.Run stops instead of using context.Background.
func TestManagerStopCancelsAcceptanceRetryAndReminder(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	runCase := func(t *testing.T, reminder bool) {
		database := openIsolatedManagerDB(t)
		if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
			t.Fatal(err)
		}
		hub := newStopGateHub(t)
		s0 := newStopGateService(t, hub, database, nil, nil)
		todoID := createStopGateTodo(t, s0, hub, "01a27901-acc-"+map[bool]string{false: "retry", true: "rem"}[reminder], "Acceptance loop stop task")
		s0.Close()

		now := time.Now().UTC()
		ask := map[string]any{
			"asked_at": now.Add(-10 * time.Minute).Format(time.RFC3339Nano),
			"changed":  "Deployed build 42",
			"how":      "Check live",
		}
		if reminder {
			// Prior-day ask with an existing message_id triggers remindAcceptance once past the morning briefing hour.
			ask["asked_at"] = now.Add(-48 * time.Hour).Format(time.RFC3339Nano)
			ask["message_id"] = "om_existing_1"
			// Set morning briefing routine to 00:00 so any local time of day is past briefing + grace.
			if err := database.PutSetting(t.Context(), schedule.TasksKey, []schedule.Task{{
				ID: "morning", Title: "Morning briefing", Enabled: true, Repeat: schedule.RepeatDaily, Time: "00:00",
			}}); err != nil {
				t.Fatalf("seed morning routine: %v", err)
			}
		}
		if err := database.PutSetting(t.Context(), "assistant.acceptance", map[string]any{
			todoID: ask,
		}); err != nil {
			t.Fatalf("seed assistant.acceptance: %v", err)
		}

		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce, releaseOnce sync.Once
		var postCancelled atomic.Bool
		rel := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(rel)

		hub.hookMu.Lock()
		hub.onAppCall = func(ctx context.Context, p assistant.AppCall) (bool, json.RawMessage, error) {
			if p.AppID == assistantwire.AppFeishu {
				switch p.Method {
				case assistantwire.FeishuStatusGet:
					return true, feishuReadyStatusJSON(), nil
				case assistantwire.FeishuPost:
					enteredOnce.Do(func() { close(entered) })
					select {
					case <-ctx.Done():
						postCancelled.Store(true)
						return true, nil, ctx.Err()
					case <-release:
						return true, json.RawMessage(`{"message_id":"om_acc_1"}`), nil
					}
				}
			}
			return false, nil, nil
		}
		hub.hookMu.Unlock()

		s1 := newStopGateService(t, hub, database, map[string]time.Duration{
			"accept_tick": 15 * time.Millisecond,
		}, nil)
		stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))
		waitChan(t, "acceptance FeishuPost", 8*time.Second, entered)

		stopMgr()
		waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
		rel()
		s1.Close()

		if !postCancelled.Load() {
			t.Fatalf("reminder=%v: acceptance FeishuPost context was NOT cancelled when BusHub.Run stopped", reminder)
		}
	}

	t.Run("retryAcceptance", func(t *testing.T) { runCase(t, false) })
	t.Run("remindAcceptance", func(t *testing.T) { runCase(t, true) })
}

// TestManagerStopCancelsParkDeployParkReplyAndPRFollowupSweeps proves that park_deploy.go (:91), park_reply.go (:38)
// and pr_followup.go (:92) cancel in-flight external calls on stop instead of running on context.Background.
func TestManagerStopCancelsParkDeployParkReplyAndPRFollowupSweeps(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	t.Run("park_deploy", func(t *testing.T) {
		database := openIsolatedManagerDB(t)
		if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
			t.Fatal(err)
		}
		hub := newStopGateHub(t)
		hub.hubCommit = strings.Repeat("b", 40)
		s0 := newStopGateService(t, hub, database, nil, nil)
		todoID := createStopGateTodo(t, s0, hub, "01a27901-pdep-a", "Park deploy cancel task")
		rows, err := database.ListTodoSupervision(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		parkAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
		for _, r := range rows {
			if r.TodoID == todoID {
				r.State = "parked"
				r.Reviews = json.RawMessage(`[{"verdict":"parked","at":"` + parkAt + `","waiting_on":"external_event","evidence":{"kind":"deploy","deploy_contains":{"environment":"local_hub","repository":"nwverse/persona","commit":"` + strings.Repeat("a", 40) + `"}}}]`)
				if err := database.PutTodoSupervision(t.Context(), r); err != nil {
					t.Fatal(err)
				}
			}
		}
		s0.Close()

		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce, releaseOnce sync.Once
		var cancelled atomic.Bool
		rel := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(rel)

		s1 := newStopGateService(t, hub, database, map[string]time.Duration{"deploy_tick": 15 * time.Millisecond}, nil)
		s1.SetExtensions(&stopGateGitHubExt{
			connected: true,
			onGet: func(ctx context.Context, path string, out any) (bool, error) {
				if strings.Contains(path, "/compare/") {
					enteredOnce.Do(func() { close(entered) })
					select {
					case <-ctx.Done():
						cancelled.Store(true)
						return true, ctx.Err()
					case <-release:
						return true, json.Unmarshal([]byte(`{"status":"ahead"}`), out)
					}
				}
				return true, nil
			},
		})
		stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))
		waitChan(t, "sweepParkDeployments forge compare", 8*time.Second, entered)

		stopMgr()
		waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
		rel()
		s1.Close()

		if !cancelled.Load() {
			t.Fatal("sweepParkDeployments forge call context was NOT cancelled when BusHub.Run stopped")
		}
	})

	t.Run("park_reply", func(t *testing.T) {
		database := openIsolatedManagerDB(t)
		if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
			t.Fatal(err)
		}
		hub := newStopGateHub(t)
		s0 := newStopGateService(t, hub, database, nil, nil)
		todoID := createStopGateTodo(t, s0, hub, "01a27901-prep-a", "Park reply cancel task")
		rows, err := database.ListTodoSupervision(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		parkAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
		sentAt := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
		watch := connectorwire.LarkReplyWatch{
			Source: "larkcli", Brand: "feishu", AppID: "cli_a1234567890",
			AccountOpenID: "ou_account123456", PersonOpenID: "ou_person123456",
			ChatID: "oc_chat12345678", ThreadID: "omt_thread123456", RequestMessageID: "om_msg123456789",
		}
		watchJSON, _ := json.Marshal(watch)
		contactURL := "https://applink.feishu.cn/client/thread/open?open_chat_id=oc_chat12345678&open_thread_id=omt_thread123456&message_id=om_msg123456789"
		for _, r := range rows {
			if r.TodoID == todoID {
				r.State = "parked"
				r.Reviews = json.RawMessage(`[{"verdict":"parked","at":"` + parkAt + `","waiting_on":"someone_else","evidence":{"kind":"person_reply","contact":{"name":"Alex","url":"` + contactURL + `","status":"sent","sent_at":"` + sentAt + `"},"reply":` + string(watchJSON) + `}}]`)
				if err := database.PutTodoSupervision(t.Context(), r); err != nil {
					t.Fatal(err)
				}
			}
		}
		s0.Close()

		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce, releaseOnce sync.Once
		var cancelled atomic.Bool
		rel := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(rel)

		hub.hookMu.Lock()
		hub.onAppCall = func(ctx context.Context, p assistant.AppCall) (bool, json.RawMessage, error) {
			if p.AppID == assistantwire.AppConnectors && p.Method == assistantwire.ConnectorsLarkReply {
				enteredOnce.Do(func() { close(entered) })
				select {
				case <-ctx.Done():
					cancelled.Store(true)
					return true, nil, ctx.Err()
				case <-release:
					return true, json.RawMessage(`{}`), nil
				}
			}
			return false, nil, nil
		}
		hub.hookMu.Unlock()

		s1 := newStopGateService(t, hub, database, map[string]time.Duration{"deploy_tick": 15 * time.Millisecond}, nil)
		stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))
		waitChan(t, "sweepParkRepliesBounded ConnectorsLarkReply", 8*time.Second, entered)

		stopMgr()
		waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
		rel()
		s1.Close()

		if !cancelled.Load() {
			t.Fatal("sweepParkRepliesBounded ConnectorsLarkReply context was NOT cancelled when BusHub.Run stopped")
		}
	})

	t.Run("pr_followup", func(t *testing.T) {
		database := openIsolatedManagerDB(t)
		if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
			t.Fatal(err)
		}
		hub := newStopGateHub(t)
		s0 := newStopGateService(t, hub, database, nil, nil)
		todoID := createStopGateTodo(t, s0, hub, "01a27901-prfu-a", "PR followup cancel task")
		prURL := "https://github.com/org/repo/pull/888"
		if err := database.PutSetting(t.Context(), db.TodoStagesKey, map[string]any{
			todoID: map[string]any{"stage": "merge", "pr": prURL},
		}); err != nil {
			t.Fatal(err)
		}
		if code, body := resumeHTTPJSON(t, s0, http.MethodPatch, "/api/v1/todos/"+todoID, map[string]any{"done": true}); code != http.StatusOK {
			t.Fatalf("close todo: %d %s", code, body)
		}
		repoStore := repositorystore.New(database)
		if err := repoStore.UpsertPRFollowups(t.Context(), todoID, "main0001", "main0001", []string{prURL}, time.Now().UTC().Add(-time.Hour)); err != nil {
			t.Fatalf("UpsertPRFollowups: %v", err)
		}
		s0.Close()

		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce, releaseOnce sync.Once
		var cancelled atomic.Bool
		rel := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(rel)

		s1 := newStopGateService(t, hub, repoStore, map[string]time.Duration{"deploy_tick": 15 * time.Millisecond}, nil)
		s1.SetExtensions(&stopGateGitHubExt{
			connected: true,
			onGet: func(ctx context.Context, path string, out any) (bool, error) {
				if strings.Contains(path, "/pulls/888") {
					enteredOnce.Do(func() { close(entered) })
					select {
					case <-ctx.Done():
						cancelled.Store(true)
						return true, ctx.Err()
					case <-release:
						return true, json.Unmarshal([]byte(`{"state":"open","draft":false,"title":"PR 888"}`), out)
					}
				}
				return true, nil
			},
		})
		stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))
		waitChan(t, "sweepPRFollowupsBounded GitHubGet", 8*time.Second, entered)

		stopMgr()
		waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
		rel()
		s1.Close()

		if !cancelled.Load() {
			t.Fatal("sweepPRFollowupsBounded GitHubGet context was NOT cancelled when BusHub.Run stopped")
		}
	})
}

// TestWriterLeaseFenceCancelsTaskSupervisionModelNodeAndCardCalls proves that task supervision's model, node and card
// outbound calls bind to s.writerLease.Bind (#36004): when a real Postgres 18 writer lease fence ends (without calling
// stopTasks), in-flight calls cancel with db.ErrWriterLeaseLost and new calls refuse to send.
func TestWriterLeaseFenceCancelsTaskSupervisionModelNodeAndCardCalls(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	sess, err := dbpools.StartWriterLeaseSession(t.Context(), database, "mgr-fence-test", 15*time.Second, 20*time.Millisecond, time.Second, nil, safeTestLogf(t))
	if err != nil {
		t.Fatalf("StartWriterLeaseSession: %v", err)
	}
	t.Cleanup(sess.StopAndRelease)

	hub := newStopGateHub(t)
	parentID, peerID := "01a27901-wlf-parent", "01a27901-wlf-peer"
	t0 := time.Now().UTC().Add(-2 * time.Minute)
	hub.setConnectedAt("box", t0)
	hub.setSessions("box",
		rr5Codex(parentID, "box", "Parent", proto.StatusIdle, proto.StateIdle, t0, 10),
		rr5Codex(peerID, "box", "Peer", proto.StatusIdle, proto.StateIdle, t0, 10),
	)
	hub.setItems(parentID, closedCodexItems(t0, "wlf-p0", "Ready.")...)
	hub.setItems(peerID, closedCodexItems(t0, "wlf-a0", "Ready.")...)

	modelEntered, modelRelease := make(chan struct{}), make(chan struct{})
	var modelEnteredOnce, modelReleaseOnce sync.Once
	var modelCancelled atomic.Bool
	relModel := func() { modelReleaseOnce.Do(func() { close(modelRelease) }) }
	t.Cleanup(relModel)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "Fence test report") {
			modelEnteredOnce.Do(func() { close(modelEntered) })
			select {
			case <-r.Context().Done():
				modelCancelled.Store(true)
				return
			case <-modelRelease:
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []any{map[string]any{"type": "text", "text": "Fenced summary."}}, "stop_reason": "end_turn",
		})
	}))
	t.Cleanup(srv.Close)
	hub.resumeFakeHub.mu.Lock()
	hub.hello.Models.AI.BaseURL = srv.URL
	hub.resumeFakeHub.mu.Unlock()

	var postFenceNodeReads, postFenceCards atomic.Int64
	var fenceEnded atomic.Bool
	hub.hookMu.Lock()
	hub.onDeviceCall = func(ctx context.Context, p assistant.DeviceCall) (bool, json.RawMessage, error) {
		if fenceEnded.Load() && p.Method == assistantwire.DeviceSessionItems {
			if ctx.Err() != nil {
				return true, nil, ctx.Err()
			}
			postFenceNodeReads.Add(1)
		}
		return false, nil, nil
	}
	hub.onAppCall = func(ctx context.Context, p assistant.AppCall) (bool, json.RawMessage, error) {
		if p.AppID == assistantwire.AppFeishu {
			switch p.Method {
			case assistantwire.FeishuStatusGet:
				return true, feishuReadyStatusJSON(), nil
			case assistantwire.FeishuPost:
				if fenceEnded.Load() {
					if ctx.Err() != nil {
						return true, nil, ctx.Err()
					}
					postFenceCards.Add(1)
				}
				return true, json.RawMessage(`{"message_id":"om_wlf_1"}`), nil
			}
		}
		return false, nil, nil
	}
	hub.hookMu.Unlock()

	s1 := newStopGateService(t, hub, database, map[string]time.Duration{
		"report_delay": 15 * time.Millisecond,
		"accept_tick":  15 * time.Millisecond,
	}, sess.Fence())
	stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))
	todoID := createStopGateTodo(t, s1, hub, parentID, "Writer lease fence task")

	// 1. Start an in-flight model call (goReportLine) while the fence holds.
	if _, err := runAgentToolOn(t, s1, "box", parentID, "report_to_supervisor", map[string]any{
		"kind": "progress", "text": "Fence test report",
	}); err != nil {
		t.Fatalf("report_to_supervisor: %v", err)
	}
	waitChan(t, "fenced model call", 8*time.Second, modelEntered)

	// End the writer lease fence WITHOUT stopping BusHub.Run (unstopped manager that lost its lease).
	fenceEnded.Store(true)
	sess.TriggerLost()

	// The in-flight model call must cancel immediately from WriterLeaseFence alone.
	if !pollUntil(3*time.Second, modelCancelled.Load) {
		t.Errorf("in-flight task-supervision model call was NOT cancelled when WriterLeaseFence ended")
	}
	relModel()

	// 2. Node call (markRound via PUT .../agents/...) must see ended fence context and send 0 unfenced node reads.
	_, _ = resumeHTTPJSON(t, s1, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/box/"+peerID, nil)
	if n := postFenceNodeReads.Load(); n > 0 {
		t.Errorf("unstopped manager with ended WriterLeaseFence sent %d unfenced DeviceSessionItems node RPC(s)", n)
	}

	// 3. Card call (taskReport -> sendReports) must see ended fence and send 0 unfenced Feishu posts.
	waitRow := rr5Codex(parentID, "box", "Parent", proto.StatusIdle, proto.StateNeedsYou, time.Now().UTC(), 15)
	waitRow.PendingInteractions = 1
	hub.setSessions("box", waitRow, rr5Codex(peerID, "box", "Peer", proto.StatusIdle, proto.StateIdle, t0, 10))
	rr5NodeSessions(s1, "box", waitRow, rr5Codex(peerID, "box", "Peer", proto.StatusIdle, proto.StateIdle, t0, 10))
	cardIx := proto.Interaction{
		ID: "ix-wlf-card-1", MachineID: "box", SessionID: parentID,
		Kind: "question", Questions: []proto.Question{{Question: "Confirm?", Options: []proto.QuestionOption{{Label: "Yes"}}}},
		CreatedAt: time.Now().UTC(),
	}
	cancelAsk := registerAskCard(t, s1, hub, cardIx)
	defer cancelAsk()
	s1.InteractionRaised(t.Context(), assistant.InteractionRaised{Interaction: cardIx})
	s1.InteractionAnnounced(t.Context(), assistant.InteractionAnnounced{Interaction: cardIx})
	if pollUntil(120*time.Millisecond, func() bool { return postFenceCards.Load() > 0 }) {
		t.Errorf("unstopped manager with ended WriterLeaseFence sent %d unfenced FeishuPost card(s)", postFenceCards.Load())
	}

	stopMgr()
	waitChan(t, "Manager 1 BusHub.Run stop", 8*time.Second, stopped)
	s1.Close()
}

// TestCloseBoundsWaitTaskTimers proves Nit 1: Service.Close bounds waitTaskTimers with shutdown's timeout instead of
// hanging indefinitely when a receipt recheck callback ignores context cancellation.
func TestCloseBoundsWaitTaskTimers(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newStopGateHub(t)
	parentID := "01a27901-clb-a"
	s0 := newStopGateService(t, hub, database, nil, nil)
	todoID := createStopGateTodo(t, s0, hub, parentID, "Close timeout bound task")
	s0.Close()

	// Seed a due receipt recheck whose link mismatches so runReceiptRecheck claims and calls completeReceiptRecheck.
	rec := schedule.ReceiptRecheckFor("box", parentID)
	rec.TodoID = todoID
	rec.LinkedAt = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	doc := schedule.DelayedWaitDoc{
		Revision: 1,
		Waits: []schedule.DelayedWait{{
			ID:      "rcpt-close-bound-1",
			Kind:    schedule.DelayedReceiptRecheck,
			At:      time.Now().UTC().Add(20 * time.Millisecond),
			Receipt: rec,
		}},
	}
	if err := database.PutSetting(t.Context(), schedule.DelayedWaitsKey, doc); err != nil {
		t.Fatalf("seed delayed_waits: %v", err)
	}

	// Block the receipt recheck callback after ClaimDelayedWait (ignoring ctx.Done()) so waitTaskTimers MUST time out.
	st1 := &uninterruptibleWaitsStore{DB: database}
	entered, release := st1.armAfterClaim()
	t.Cleanup(release)

	s1 := newStopGateService(t, hub, st1, nil, nil)
	runCtx, cancelRun := context.WithCancel(t.Context())
	runDone := make(chan struct{})
	go func() { defer close(runDone); s1.Run(runCtx) }()
	waitChan(t, "stuck receipt recheck callback", 8*time.Second, entered)

	// Call s1.Close() while the recheck callback is stuck ignoring ctx.Done().
	closeDone := make(chan struct{})
	go func() { defer close(closeDone); s1.Close() }()
	tm := time.NewTimer(5 * time.Second)
	defer tm.Stop()
	select {
	case <-closeDone:
	case <-tm.C:
		release()
		cancelRun()
		<-runDone
		t.Fatal("Service.Close hung past 5s waiting unboundedly on waitTaskTimers")
	}
	release()
	cancelRun()
	<-runDone
}

type uninterruptibleWaitsStore struct {
	*db.DB
	mu           sync.Mutex
	armOnClaim   bool
	holdNextRead bool
	entered      chan struct{}
	release      chan struct{}
}

func (s *uninterruptibleWaitsStore) armAfterClaim() (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armOnClaim = true
	s.holdNextRead = false
	s.entered = make(chan struct{})
	s.release = make(chan struct{})
	rel := s.release
	var once sync.Once
	return s.entered, func() { once.Do(func() { close(rel) }) }
}

func (s *uninterruptibleWaitsStore) maybeArm(key string, v any) {
	if key != schedule.DelayedWaitsKey {
		return
	}
	raw, _ := json.Marshal(v)
	if !strings.Contains(string(raw), `"claim":"`) {
		return
	}
	s.mu.Lock()
	if s.armOnClaim {
		s.armOnClaim = false
		s.holdNextRead = true
	}
	s.mu.Unlock()
}

func (s *uninterruptibleWaitsStore) CompareSetting(ctx context.Context, key string, expected int64, v any) (bool, error) {
	ok, err := s.DB.CompareSetting(ctx, key, expected, v)
	if err == nil && ok {
		s.maybeArm(key, v)
	}
	return ok, err
}

func (s *uninterruptibleWaitsStore) PutSetting(ctx context.Context, key string, v any) error {
	err := s.DB.PutSetting(ctx, key, v)
	if err == nil {
		s.maybeArm(key, v)
	}
	return err
}

func (s *uninterruptibleWaitsStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	match := s.holdNextRead && key == schedule.DelayedWaitsKey
	var entered, release chan struct{}
	if match {
		s.holdNextRead = false
		entered, release = s.entered, s.release
	}
	s.mu.Unlock()
	if match {
		close(entered)
		<-release // deliberately ignores ctx.Done() to test Close's drain timeout
		return false, context.Canceled
	}
	return s.DB.Setting(ctx, key, out)
}

// TestManagerStopDrainsPruneQuietPublishSessions proves Nit 2: task_turns.go pruneTurns runs publishSessions via
// Judging.Go so drainInflight waits for it before BusHub.Run returns.
func TestManagerStopDrainsPruneQuietPublishSessions(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newStopGateHub(t)
	parentID := "01a27901-pq-a"
	t0 := time.Now().UTC().Add(-2 * time.Minute)
	hub.setConnectedAt("box", t0)
	hub.setSessions("box", rr5Codex(parentID, "box", "Parent", proto.StatusIdle, proto.StateIdle, t0, 10))
	hub.setItems(parentID, closedCodexItems(t0, "pq-t0", "Ready.")...)

	s1 := newStopGateService(t, hub, database, map[string]time.Duration{
		"quiet_mark_keep": time.Nanosecond,
	}, nil)
	todoID := createStopGateTodo(t, s1, hub, parentID, "Prune quiet publish drain task")
	_ = todoID

	// Record a silent turn end so quiet.marks has an entry for box/parentID.
	now := time.Now().UTC()
	hub.setConnectedAt("box", now)
	working := rr5Codex(parentID, "box", "Parent", proto.StatusWorking, proto.StateWorking, now, 11)
	hub.setSessions("box", working)
	rr5NodeSessions(s1, "box", working)
	s1.TurnStarted(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: parentID})

	// Silent turn: user message only, no assistant reply or tool call.
	endAt := now.Add(20 * time.Millisecond)
	hub.setItems(parentID,
		proto.Item{ID: "u-pq-silent", Role: "user", Kind: proto.KindText, Text: "Do work", TS: now},
		proto.Item{ID: "end-pq-silent", Kind: "turn_duration", TS: endAt, TurnDuration: &proto.TurnDuration{TurnID: "pq-silent"}},
	)
	doneRow := rr5Codex(parentID, "box", "Parent", proto.StatusIdle, proto.StateIdle, endAt, 12)
	hub.setSessions("box", doneRow)
	rr5NodeSessions(s1, "box", doneRow)

	// Install Tell watcher AFTER rr5NodeSessions and BEFORE TurnEnded; wait specifically until markQuietTurn publishes
	// TurnErrorNoOutput for parentID so the quiet mark is guaranteed to exist before BusHub.Run runs pruneTurns.
	var quietMarked atomic.Bool
	hub.hookMu.Lock()
	hub.onTell = func(event string, params any) {
		if event == "fleet.sessions" {
			raw, _ := json.Marshal(params)
			if strings.Contains(string(raw), proto.TurnErrorNoOutput) {
				quietMarked.Store(true)
			}
		}
	}
	hub.hookMu.Unlock()
	s1.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: parentID})

	if !pollUntil(5*time.Second, quietMarked.Load) {
		t.Fatal("silent turn never marked quiet or published TurnErrorNoOutput")
	}

	// Arm a hold on the next fleet.sessions Tell (from pruneTurns -> judging.Go -> publishSessions).
	entered, release := make(chan struct{}), make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	rel := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(rel)
	hub.hookMu.Lock()
	hub.onTell = func(event string, params any) {
		if event == "fleet.sessions" {
			enteredOnce.Do(func() { close(entered) })
			<-release
		}
	}
	hub.hookMu.Unlock()

	stopMgr, stopped, _ := startBusHubRun(t, s1, helloHub(t))
	waitChan(t, "pruneTurns publishSessions Tell", 8*time.Second, entered)

	// Stop Manager 1 while publishSessions is held: BusHub.Run must NOT return until publishSessions is released.
	stopMgr()
	tm := time.NewTimer(1500 * time.Millisecond)
	defer tm.Stop()
	select {
	case <-stopped:
		rel()
		t.Fatal("BusHub.Run returned while pruneTurns publishSessions goroutine was still running (undrained)")
	case <-tm.C:
	}
	rel()
	waitChan(t, "Manager 1 BusHub.Run stop after release", 8*time.Second, stopped)
	s1.Close()
}

// TestAgentWaitSweepDoesNotRaceShutdownDrain proves Scope 5: concurrent superviseWatch -> startAgentWaitSweep and
// shutdown drainInflight -> agentWaitWg.Wait never race under -race.
func TestAgentWaitSweepDoesNotRaceShutdownDrain(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	database := openIsolatedManagerDB(t)
	if err := database.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newStopGateHub(t)
	parentID := "01a27901-awrace-a"
	s0 := newStopGateService(t, hub, database, nil, nil)
	todoID := createStopGateTodo(t, s0, hub, parentID, "AgentWaitWg shutdown race task")
	s0.Close()

	// Rapidly race watch-stop (startAgentWaitSweep -> agentWaitWg.Add) and BusHub.Run startup superviseWatch against
	// shutdown drainInflight (agentWaitWg.Wait) across multiple cycles under -race.
	parkAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	until := time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
	for range 12 {
		rows, err := database.ListTodoSupervision(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.TodoID == todoID {
				r.State = "parked"
				r.Reviews = json.RawMessage(`[{"verdict":"parked","at":"` + parkAt + `","until":"` + until + `","waiting_on":"external_event","agent_wait":{"machine":"box","session":"` + parentID + `"}}]`)
				if err := database.PutTodoSupervision(t.Context(), r); err != nil {
					t.Fatal(err)
				}
			}
		}

		s := newStopGateService(t, hub, database, nil, nil)
		stopMgr, stopped, _ := startBusHubRun(t, s, helloHub(t))
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = resumeHTTPJSON(t, s, http.MethodPost, "/api/v1/todos/"+todoID+"/watch/stop", nil)
		}()
		stopMgr()
		waitChan(t, "BusHub.Run stop", 8*time.Second, stopped)
		wg.Wait()
		s.Close()
	}
}
