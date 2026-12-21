package secondopinionadapt_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	secondopinion "github.com/nwverse/persona/server/extensions/second-opinion"
	"github.com/nwverse/persona/server/internal/assistant/secondopinionadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

const reviewID = secondopinionadapt.ID

func TestMain(main *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == reviewID {
		if err := secondopinion.Run(context.Background(), "dev"); err != nil {
			panic(err)
		}
		return
	}
	extension.Official = extension.OfficialMarket{}
	os.Exit(dbtest.Main(main))
}

type storedHost struct {
	*fakeHost
	store *db.DB
}

func (host storedHost) ReviewSettings() secondopinionadapt.Settings { return host.store }

func TestSecondOpinionHandoff(test *testing.T) {
	if _, compiled := builtinext.LookupProgram(reviewID); compiled {
		testReviewProvider(test, "")
	} else {
		test.Run("FreshOfficial", func(t *testing.T) { testReviewProvider(t, "official") })
		test.Run("Untrusted", func(t *testing.T) { testReviewProvider(t, "community") })
	}
}

func testReviewProvider(test *testing.T, marketID string) {
	if os.Getenv(dbtest.Env) == "" {
		test.Skip(dbtest.Env + " not set")
	}
	ctx := test.Context()
	store, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	checkReview(test, err)
	test.Cleanup(store.Close)
	checkReview(test, store.TruncateForTest(ctx))
	lease, err := store.AcquireManagerWriterLease(ctx, "review-test", 5*time.Minute)
	checkReview(test, err)
	store.SetWriterLease(lease)
	checkReview(test, store.PutSetting(ctx, "extension_sandbox", json.RawMessage(`{"seeded":true,"on":{"second-opinion":false}}`)))
	checkReview(test, store.PutSetting(ctx, secondopinionadapt.PolicySettingKey, json.RawMessage(`{"daily_limit":4,"provider_repo_allowlist":{"launcher.reviewer":["example.com/team/project"]}}`)))
	checkReview(test, store.PutSetting(ctx, "second_opinion.quota.v1", map[string]int{"project|2026-12-06": 1}))
	var calls atomic.Int32
	started, resume := make(chan struct{}), make(chan struct{})
	fake, _ := reviewFixture(test, func(out http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/v1/messages" {
			http.NotFound(out, req)
			return
		}
		if calls.Add(1) == 4 {
			close(started)
			select {
			case <-resume:
			case <-req.Context().Done():
				return
			}
		}
		fmt.Fprintf(out, `{"model":"review-model","stop_reason":"end_turn","content":[{"type":"text","text":%q}]}`, `{"outcome":"no_blocking_found","summary":"Review complete","findings":[],"uncovered_scope":["deployment"]}`)
	})
	dir, err := os.MkdirTemp("", "so-")
	checkReview(test, err)
	test.Cleanup(func() { os.RemoveAll(dir) })
	config := &extmgr.Config{Listen: ":18660", Token: rand.Text(), PublicURL: "http://hub.example:18660"}
	config.ExtensionMarket.CAFile = reviewMarket(test, store, reviewPackage(test))
	var market marketClient
	var mux *http.ServeMux
	var client *secondopinionadapt.Client
	var stop func()
	var listedOnNotice chan struct{}
	var leaderListed chan bool
	start := func() {
		test.Helper()
		if stop != nil {
			stop()
		}
		var manager *extmgr.Manager
		notice := make(chan struct{}, 1)
		mux = http.NewServeMux()
		client = secondopinionadapt.Bind(storedHost{fake, store}, func() any { return manager }, func(context.Context) i18n.Lang { return i18n.En }, func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) })
		manager = extmgr.New(extmgr.Options{
			Dir: dir, Config: config, Store: store, ScopedReview: client, Lang: func() i18n.Lang { return i18n.En },
			BuiltinBootstraps: map[string]extension.BuiltinBootstrap{reviewID: db.BootstrapDefaultOnBuiltin}, BuiltinModuleAliases: []string{reviewID},
			MCPToolsChanged: func() {
				select {
				case notice <- struct{}{}:
				default:
				}
			},
		})
		market.host = manager
		run, cancel := context.WithCancel(ctx)
		// Before the host is ready, the assistant's tool list neither waits for it nor offers the review tool (#30586, #32110).
		quick, cancelQuick := context.WithTimeout(ctx, time.Second)
		_, listed := client.AssistantTool(quick)
		waited := quick.Err() != nil
		cancelQuick()
		if listed || waited {
			test.Fatalf("tool list before the host was ready: listed=%t, waited=%t", listed, waited)
		}
		// The assistant's discovery lists again on each of the host's tool-change notices (mcpChanges); this does the same.
		var discovery sync.WaitGroup
		listedOnNotice = make(chan struct{})
		discovery.Go(func() {
			for {
				select {
				case <-run.Done():
					return
				case <-notice:
					if tool, ok := client.AssistantTool(run); ok && tool.Name == secondopinionadapt.Alias {
						close(listedOnNotice)
						return
					}
				}
			}
		})
		// A supervised Agent may never list its tools again, so its list waits for the host and offers the review tool.
		leaderListed = make(chan bool, 1)
		discovery.Go(func() {
			tool, ok := client.Tool(run)
			leaderListed <- ok && tool.Name == secondopinionadapt.Alias
		})
		done := make(chan error, 1)
		go func() { done <- manager.Run(run) }()
		stop = sync.OnceFunc(func() {
			cancel()
			// Both lookups can still read the official market until they return.
			discovery.Wait()
			checkReview(test, <-done)
		})
		test.Cleanup(stop)
		select {
		case <-manager.Started():
		case <-time.After(15 * time.Second):
			test.Fatal("extension manager did not start")
		}
	}
	start()
	ready := func() {
		test.Helper()
		wait, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for !client.Available(wait) {
			select {
			case <-wait.Done():
				test.Fatalf("review extension unavailable: %v", wait.Err())
			case <-ticker.C:
			}
		}
	}
	httpRequest := func(method, path, body string, status int) []byte {
		test.Helper()
		req := httptest.NewRequestWithContext(ctx, method, assistantwire.SecondOpinionPath+path, strings.NewReader(body))
		req.Header.Set(assistantwire.RoleHeader, "full")
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		if out.Code != status {
			test.Fatalf("%s %s: %d want %d: %s", method, path, out.Code, status, out.Body)
		}
		return out.Body.Bytes()
	}
	web := func(body string, status int) assistantwire.SecondOpinionResponse {
		test.Helper()
		raw := httpRequest("POST", "/review", body, status)
		var report assistantwire.SecondOpinionResponse
		if status == 200 {
			checkReview(test, json.Unmarshal(raw, &report))
		}
		return report
	}
	const plan = `{"kind":"plan","plan_id":"plan"}`
	owner := connector.WithOwnerCaller(connector.WithToolCallScope(ctx, true, false))
	owner = connector.WithCallContext(owner, connector.CallContext{ConversationID: "conversation"})
	call := func(ctx context.Context, session, args string, assistant bool) assistantwire.SecondOpinionResponse {
		test.Helper()
		result := client.Call(ctx, "local", session, json.RawMessage(args), assistant)
		var report assistantwire.SecondOpinionResponse
		if result.IsError || len(result.Content) != 1 || json.Unmarshal([]byte(result.Content[0].Text), &report) != nil {
			test.Fatalf("review tool: %+v", result)
		}
		return report
	}
	if marketID != "" {
		unavailable := func() {
			test.Helper()
			httpRequest("GET", "/status", "", 404)
			httpRequest("GET", "/policy", "", 404)
			httpRequest("PUT", "/policy", `{"daily_limit":2}`, 404)
			web(plan, 404)
			if client.Available(ctx) || !client.Call(owner, "local", "conversation", json.RawMessage(plan), true).IsError {
				test.Fatal("unavailable provider exposed a tool")
			}
		}
		unavailable()
		market.install(test, marketID)
		slot, err := market.host.BuiltinInstallation(ctx, reviewID)
		if marketID == "community" {
			if !errors.Is(err, extension.ErrIdentity) {
				test.Fatalf("community package resolved as a provider: %v", err)
			}
			unavailable()
			return
		}
		if err != nil || !slot.FreshOfficial() {
			test.Fatalf("expected independent installation: %v", err)
		}
		var status assistantwire.SecondOpinionStatus
		checkReview(test, json.Unmarshal(httpRequest("GET", "/status", "", 200), &status))
		if !status.Configured || status.ProviderRepoAllowlistCount != 0 || status.DailyLimit != 10 {
			test.Fatalf("inherited policy: %+v", status)
		}
		ready()
		test.Run("Caller", func(t *testing.T) { checkReviewCaller(t, mux) })
		if tool, ok := client.Tool(ctx); !ok || tool.Name != secondopinionadapt.Alias {
			test.Fatalf("missing alias: %+v", tool)
		}
		if !client.Call(connector.WithToolCallScope(ctx, true, false), "local", "agent", json.RawMessage(`{"kind":"decision","todo_id":"decision","context_files":["file.txt"]}`), false).IsError || fake.readCalls != 0 {
			test.Fatal("inherited file access")
		}
		httpRequest("PUT", "/policy", `{"daily_limit":2}`, 200)
		var saved assistantwire.SecondOpinionPolicy
		checkReview(test, json.Unmarshal(httpRequest("GET", "/policy", "", 200), &saved))
		if saved.DailyLimit != 2 || len(saved.ProviderRepoAllowlist) != 0 {
			test.Fatalf("independent policy: %+v", saved)
		}
		first := call(owner, "conversation", plan, true)
		if first.Cached || first.Quota.Used != 1 || first.Quota.Limit != 2 || first.Summary != "Review complete" {
			test.Fatalf("fresh review: %+v", first)
		}
		start()
		ready()
		if cached := web(plan, 200); !cached.Cached || cached.OpinionID != first.OpinionID {
			test.Fatalf("lost cache on restart: %+v", cached)
		}
		const refresh = `{"kind":"plan","plan_id":"plan","force_refresh":true}`
		if next := web(refresh, 200); next.Quota.Used != 2 || next.Quota.Limit != 2 {
			test.Fatalf("shared quota: %+v", next)
		}
		web(refresh, 429)
		if !client.Call(owner, "local", "conversation", json.RawMessage(refresh), true).IsError || calls.Load() != 2 {
			test.Fatal("tool bypassed daily limit")
		}
		for _, key := range []string{"second_opinion.cache.v1", "second_opinion.reviewed.v1"} {
			var raw json.RawMessage
			if found, err := store.Setting(ctx, key, &raw); found || err != nil {
				test.Fatalf("fresh review touched %s: %v", key, err)
			}
		}
		client.RecordPlanOutcome(ctx, "plan", assistantwire.SecondOpinionActionApprovedAsIs, first.ContentHash)
		if event := fake.events[len(fake.events)-1]; event.Kind != "second_opinion_outcome" {
			test.Fatalf("fresh review outcome: %+v", event)
		}
		market.admin(test, "DELETE", reviewAdmin+"?keep_data=false", "", 200)
		unavailable()
		var policy assistantwire.SecondOpinionPolicy
		var quota map[string]int
		if ok, err := store.Setting(ctx, secondopinionadapt.PolicySettingKey, &policy); err != nil || !ok || policy.DailyLimit != 4 || len(policy.ProviderRepoAllowlist) != 1 {
			test.Fatalf("legacy policy changed: %+v %v", policy, err)
		}
		if ok, err := store.Setting(ctx, "second_opinion.quota.v1", &quota); err != nil || !ok || quota["project|2026-12-06"] != 1 {
			test.Fatalf("legacy quota changed: %+v %v", quota, err)
		}
		return
	}
	// Once the host is ready, a list it wakes offers the review tool, without waiting for the discovery's heartbeat.
	select {
	case <-listedOnNotice:
	case <-time.After(15 * time.Second):
		test.Fatal("no tool-change notice after the host was ready led to a tool list with the review tool")
	}
	select {
	case listed := <-leaderListed:
		if !listed {
			test.Fatal("a supervised Agent's tool list asked before the host was ready has no review tool")
		}
	case <-time.After(15 * time.Second):
		test.Fatal("a supervised Agent's tool list asked before the host was ready did not return once it was ready")
	}
	ready()
	test.Run("Caller", func(t *testing.T) { checkReviewCaller(t, mux) })
	web(`{"kind":"plan","plan_id":"plan","draft_tasks":[{},{}]}`, 400)
	web(`{"kind":"plan","plan_id":"plan","unknown":true}`, 400)
	web(`{"kind":"plan","plan_id":"unknown"}`, 404)
	web(`{"kind":"decision","todo_id":"decision","context_files":["file.txt"]}`, 400)
	// Web's planContentHash and decisionContentHash for the reviewFixture targets.
	const planHash = "sha256:bd423738833ec7b691873a34fd472075bce8305bb1084507425506e602170893"
	const decisionHash = "sha256:0134873aefe7b64927899a8a0c2f946c94a798efe4b1a74e493f1405ed20307b"
	first := web(plan, 200)
	if first.ContentHash != planHash || first.Cached || !first.AdvisoryOnly || first.Quota.Used != 2 || first.Quota.Limit != 4 ||
		first.Provider != fake.binding.Provider || first.Model != fake.cfg.Model || first.Summary != "Review complete" {
		test.Fatalf("legacy plan: %+v", first)
	}
	if cached := call(owner, "conversation", plan, true); !cached.Cached || cached.OpinionID != first.OpinionID || calls.Load() != 1 {
		test.Fatalf("shared cache: %+v", cached)
	}
	agent := connector.WithToolCallScope(ctx, true, false)
	if !client.Call(agent, "local", "agent", json.RawMessage(plan), false).IsError {
		test.Fatal("agent could read an owner plan")
	}
	const decision = `{"kind":"decision","todo_id":"decision","context_files":["file.txt"]}`
	fileReview := call(agent, "agent", decision, false)
	if fileReview.ContentHash != decisionHash || fileReview.Quota.Used != 3 || len(fileReview.ContextFiles) != 1 ||
		fileReview.ContextFiles[0].SHA256 != fake.trackedRes.Files[0].SHA256 {
		test.Fatalf("agent file review: %+v", fileReview)
	}
	if cached := call(agent, "agent", decision, false); !cached.Cached || cached.OpinionID != fileReview.OpinionID || calls.Load() != 2 {
		test.Fatalf("cached file review: %+v", cached)
	}
	switchTo := func(state assistantwire.ModuleSwitchState) {
		test.Helper()
		checkReview(test, market.host.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: reviewID, State: state}, "test"))
	}
	stopped := func() {
		test.Helper()
		var view assistantwire.ModuleSwitchView
		checkReview(test, market.host.ProjectModuleAliases(ctx, &view))
		if !slices.Contains(view.Disabled, reviewID) || slices.Contains(view.Loaded, reviewID) || !slices.Contains(view.HotReload, reviewID) {
			test.Fatalf("inactive review alias: %+v", view)
		}
		web(plan, 404)
		if client.Available(ctx) || !client.Call(owner, "local", "conversation", json.RawMessage(plan), true).IsError {
			test.Fatal("disabled alias remained active")
		}
	}
	start()
	ready()
	market.handoff(test)
	ready()
	if cached := web(plan, 200); !cached.Cached || cached.OpinionID != first.OpinionID {
		test.Fatalf("market handoff lost cache: %+v", cached)
	}
	if report := call(owner, "conversation", `{"kind":"plan","plan_id":"plan","force_refresh":true}`, true); report.Cached || report.Quota.Used != 4 {
		test.Fatalf("market review: %+v", report)
	}
	web(`{"kind":"plan","plan_id":"plan","force_refresh":true}`, 429)
	market.admin(test, "POST", reviewAdmin+"rollback", "{}", 200)
	ready()
	switchTo("disabled")
	stopped()
	start()
	stopped()
	switchTo("enabled")
	ready()
	if report := web(plan, 200); !report.Cached || report.Quota.Used != 4 || calls.Load() != 3 {
		test.Fatalf("rollback reset quota or cache: %+v", report)
	}
	// At the limit only an exact cache hit can succeed, through either entry point.
	web(`{"kind":"plan","plan_id":"plan","lang":"ja"}`, 429)
	if !client.Call(owner, "local", "conversation", json.RawMessage(`{"kind":"plan","plan_id":"plan","focus":"rollback"}`), true).IsError {
		test.Fatal("tool reused a review with a different focus")
	}
	var cache json.RawMessage
	_, err = store.Setting(ctx, "second_opinion.cache.v1", &cache)
	checkReview(test, err)
	checkReview(test, store.PutSetting(ctx, "second_opinion.cache.v1", json.RawMessage(strings.ReplaceAll(string(cache), planHash, decisionHash))))
	web(plan, 429)
	if !client.Call(owner, "local", "conversation", json.RawMessage(plan), true).IsError || calls.Load() != 3 {
		test.Fatal("accepted a mismatched receipt or dispatched over quota")
	}
	checkReview(test, store.PutSetting(ctx, "second_opinion.cache.v1", cache))
	client.RecordPlanOutcome(ctx, "plan", assistantwire.SecondOpinionActionApprovedAsIs, "edited-hash")
	outcome := fake.events[len(fake.events)-1]
	if outcome.Kind != "second_opinion_outcome" || outcome.Detail["stale"] != true || outcome.Detail["action"] != "edited" {
		test.Fatalf("incorrect adoption record: %+v", outcome)
	}
	fake.now = fake.now.Add(24 * time.Hour)
	_, err = client.SavePolicy(ctx, assistantwire.SecondOpinionPolicy{DailyLimit: 1})
	checkReview(test, err)
	if !client.Call(agent, "local", "agent", json.RawMessage(decision), false).IsError {
		test.Fatal("cached file review bypassed the revoked allowlist")
	}
	request := assistantwire.SecondOpinionRequest{Kind: "plan", PlanID: "plan", DraftTasks: []assistantwire.SecondOpinionDraftTask{{Prompt: "Edited plan"}}}
	events := len(fake.events)
	completed := make(chan error, 1)
	go func() {
		report, err := client.Review(ctx, assistantwire.SecondOpinionCaller{FromHTTP: true}, request)
		if report.OpinionID != "" {
			err = fmt.Errorf("retired reviewer returned a report: %s", report.OpinionID)
		}
		completed <- err
	}()
	select {
	case <-started:
	case err := <-completed:
		test.Fatalf("review did not reach the model: %v", err)
	case <-time.After(10 * time.Second):
		test.Fatal("review did not start")
	}
	// The policy route also admitted a request on this installation. Hold
	// the end of its body until the same package is running again.
	body, writer := io.Pipe()
	defer writer.Close()
	req := httptest.NewRequestWithContext(ctx, "PUT", assistantwire.SecondOpinionPath+"/policy", body)
	req.Header.Set(assistantwire.RoleHeader, "full")
	saved := make(chan int, 1)
	go func() {
		defer body.Close()
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, req)
		saved <- out.Code
	}()
	_, err = io.WriteString(writer, `{"daily_limit":2}`)
	checkReview(test, err)
	switchTo("disabled")
	web(plan, 404)
	switchTo("enabled")
	ready()
	checkReview(test, writer.Close())
	if status := <-saved; status != http.StatusServiceUnavailable {
		test.Fatalf("stale policy write returned %d", status)
	}
	web(`{"kind":"plan","plan_id":"plan","force_refresh":true}`, 429)
	close(resume)
	var failure *assistantwire.SecondOpinionError
	if err := <-completed; !errors.As(err, &failure) || failure.Code != assistantwire.SecondOpinionErrReviewerUnavailable {
		test.Fatalf("expected an unavailable reviewer after switching, got %v", err)
	}
	if len(fake.events) != events {
		test.Fatal("retired reviewer recorded a completion")
	}
	web(`{"kind":"plan","plan_id":"plan","draft_tasks":[{"prompt":"Edited plan"}]}`, 429)
	for _, keep := range []bool{true, false} {
		market.handoff(test)
		ready()
		market.admin(test, "DELETE", fmt.Sprintf("%s?keep_data=%t", reviewAdmin, keep), "", 200)
		stopped()
		start()
		stopped()
		if keep {
			switchTo("enabled")
			ready()
		}
	}
}

func checkReviewCaller(t *testing.T, mux *http.ServeMux) {
	check := func(method, path, body string, headers http.Header, want int) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), method, assistantwire.SecondOpinionPath+path, strings.NewReader(body))
		req.Header = headers.Clone()
		reply := httptest.NewRecorder()
		mux.ServeHTTP(reply, req)
		if reply.Code != want {
			t.Errorf("%s %s with %v returned %d, want %d", method, path, headers, reply.Code, want)
		}
	}
	answer := http.Header{assistantwire.RoleHeader: {"answer"}}
	check("GET", "/status", "", answer, 200)
	check("HEAD", "/policy", "", answer, 200)
	check("PUT", "/policy", `{"daily_limit":1}`, answer, 403)
	check("POST", "/review", `{"kind":"plan","plan_id":"plan"}`, answer, 403)
	for _, headers := range []http.Header{
		nil,
		{assistantwire.RoleHeader: {""}},
		{assistantwire.RoleHeader: {"full", "guest"}},
		{assistantwire.RoleHeader: {"full", "full"}},
		{assistantwire.RoleHeader: {"guest"}},
		{assistantwire.RoleHeader: {"extension"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"other"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"extension:other"}},
		{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"phone", "extension:other"}},
		{assistantwire.RoleHeader: {"answer"}, assistantwire.DeviceIDHeader: {"phone, extension:other"}},
	} {
		check("GET", "/policy", "", headers, 403)
		check("PUT", "/policy", `{"daily_limit":1}`, headers, 403)
		check("POST", "/review", `{"kind":"plan","plan_id":"plan"}`, headers, 403)
	}
}
