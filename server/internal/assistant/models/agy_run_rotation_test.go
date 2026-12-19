package models

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// agyRunFleet is one computer with three Antigravity accounts in mode, whose model.run answers with the account's
// name unless out[launcher] is set, which it answers with as a quota failure.
type agyRunFleet struct {
	component *Component
	mu        sync.Mutex
	profiles  assistantwire.AgyProfiles
	out       map[string]string
	fail      map[string]error
	runs      []string
}

func newAgyRunFleet(t *testing.T, mode assistantwire.AgyPoolMode) *agyRunFleet {
	t.Helper()
	component, host := launcherHealthHub(t)
	devices := newFleetDevsT5()
	node := devices.add("l4", "l4")
	host.setDevsT5(devices)
	f := &agyRunFleet{component: component, out: map[string]string{}, fail: map[string]error{}}
	f.profiles.PoolMode = mode
	for _, id := range []proto.AgyProfileID{"work", "home", "spare"} {
		f.profiles.Profiles = append(f.profiles.Profiles, assistantwire.AgyProfileView{
			ID: id, Launcher: "agy@" + string(id), Enabled: proto.BoolTrue, SignedIn: proto.BoolTrue,
		})
	}
	node.call = func(method string, params json.RawMessage) (any, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch method {
		case assistantwire.AgyProfilesListRPC:
			return f.profiles, nil
		case proto.MethodModelRun:
			var p proto.ModelRunParams
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, err
			}
			f.runs = append(f.runs, p.Launcher)
			if err, failed := f.fail[p.Launcher]; failed {
				return nil, err
			}
			if words, limited := f.out[p.Launcher]; limited {
				return nil, &rpc.Error{Code: proto.CodeModelRunQuota, Message: "model.run: " + words}
			}
			return proto.ModelRunAnswer{Text: "answer from " + p.Launcher}, nil
		}
		return struct{}{}, nil
	}
	return f
}

func (f *agyRunFleet) limit(launcher, words string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.out[launcher] = words
}

func (f *agyRunFleet) restore(launcher string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.out, launcher)
}

// takeRuns is the accounts model.run was sent to since the last call.
func (f *agyRunFleet) takeRuns() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	runs := f.runs
	f.runs = nil
	return runs
}

func (f *agyRunFleet) run(ctx context.Context, launcher string) (ai.Reply, error) {
	cfg := ai.Config{ViaMachine: "l4", RunLauncher: launcher}
	return f.component.modelRun(ctx, cfg, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hello"}}})
}

func TestAgyModelRunRotatesOnlyWhenThePoolCrossesAccounts(t *testing.T) {
	for _, test := range []struct {
		mode   assistantwire.AgyPoolMode
		answer string
		runs   []string
	}{
		{assistantwire.AgyPoolExplicit, "", []string{"agy@work"}},
		{"", "", []string{"agy@work"}}, // an older node or one that did not answer: never cross accounts
		{assistantwire.AgyPoolAutoFallback, "answer from agy@home", []string{"agy@work", "agy@home"}},
		{assistantwire.AgyPoolPooled, "answer from agy@home", []string{"agy@work", "agy@home"}},
	} {
		t.Run(string(test.mode), func(t *testing.T) {
			f := newAgyRunFleet(t, test.mode)
			f.limit("agy@work", "Individual quota reached.")
			reply, err := f.run(t.Context(), "agy@work")
			var quota *ModelQuotaError
			if test.answer == "" {
				if !errors.As(err, &quota) {
					t.Fatalf("explicit pool answered %q, %v; want the quota failure", reply.Text, err)
				}
			} else if err != nil || reply.Text != test.answer {
				t.Fatalf("got %q, %v; want %q", reply.Text, err, test.answer)
			}
			if runs := f.takeRuns(); !slices.Equal(runs, test.runs) {
				t.Fatalf("runs %v, want %v", runs, test.runs)
			}
			if _, cooling := f.component.AgyRunCooling("l4", "agy@work", "", time.Now()); !cooling {
				t.Fatal("the used-up account was not marked cooling")
			}
		})
	}
}

func TestAgyModelRunCoolingAccountIsSkippedUntilItsReset(t *testing.T) {
	f := newAgyRunFleet(t, assistantwire.AgyPoolAutoFallback)
	f.limit("agy@work", "⚠ RESOURCE_EXHAUSTED (code 429): Individual quota reached. Resets in 2h.")
	if reply, err := f.run(t.Context(), "agy@work"); err != nil || reply.Text != "answer from agy@home" {
		t.Fatalf("first run: %q, %v", reply.Text, err)
	}
	f.takeRuns()
	until, cooling := f.component.AgyRunCooling("l4", "agy@work", "", time.Now())
	if left := time.Until(until); !cooling || left > 2*time.Hour || left < 2*time.Hour-time.Minute {
		t.Fatalf("cooling %t for %v; want the CLI's 2h reset", cooling, left)
	}

	// While it cools, a run that names the account starts on the next one and never sends it a request.
	f.restore("agy@work")
	if reply, err := f.run(t.Context(), "agy@work"); err != nil || reply.Text != "answer from agy@home" {
		t.Fatalf("cooling run: %q, %v", reply.Text, err)
	}
	if runs := f.takeRuns(); !slices.Equal(runs, []string{"agy@home"}) {
		t.Fatalf("cooling run went to %v", runs)
	}
	// Conversations' limit fallbacks skip it too.
	current := ConversationExecution{Machine: "l4", Launcher: "agy@spare"}
	if order := f.component.LimitFallbackOrder(t.Context(), current, nil, true, false, 8, nil); !slices.Equal(order, []string{"agy@home"}) {
		t.Fatalf("limit fallback order %v; want the cooling account left out", order)
	}

	// After its reset the account is used again.
	f.component.agyRunCooling.mu.Lock()
	f.component.agyRunCooling.until[agyRunCooldownKey{"l4", "agy@work", ""}] = time.Now().Add(-time.Second)
	f.component.agyRunCooling.mu.Unlock()
	if reply, err := f.run(t.Context(), "agy@work"); err != nil || reply.Text != "answer from agy@work" {
		t.Fatalf("recovered run: %q, %v", reply.Text, err)
	}
	if runs := f.takeRuns(); !slices.Equal(runs, []string{"agy@work"}) {
		t.Fatalf("recovered run went to %v", runs)
	}
}

func TestAgyModelRunWithoutAResetCoolsForTheDefault(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if got := agyRunCooldownUntil("Individual quota reached.", now); !got.Equal(now.Add(agyRunCooldownDefault)) {
		t.Fatalf("no reset: %v", got)
	}
	if got := agyRunCooldownUntil("API Error: Individual quota reached. Resets in 72h.", now); !got.Equal(now.Add(72 * time.Hour)) {
		t.Fatalf("relative reset: %v", got)
	}
	if got := agyRunCooldownUntil("API Error: Individual quota reached. Resets in 400h.", now); !got.Equal(now.Add(agyRunCooldownDefault)) {
		t.Fatalf("a reset past the bound must not cool for weeks: %v", got)
	}
}

func TestAgyModelRunTriesEveryAccountOnceThenFails(t *testing.T) {
	f := newAgyRunFleet(t, assistantwire.AgyPoolPooled)
	for _, launcher := range []string{"agy@work", "agy@home", "agy@spare"} {
		f.limit(launcher, "Individual quota reached.")
	}
	_, err := f.run(t.Context(), "agy@home")
	var quota *ModelQuotaError
	if !errors.As(err, &quota) {
		t.Fatalf("all used up: %v", err)
	}
	if runs := f.takeRuns(); !slices.Equal(runs, []string{"agy@home", "agy@work", "agy@spare"}) {
		t.Fatalf("runs %v; want each account once", runs)
	}
	// Every account is cooling: the next run still goes to the one it names rather than failing without asking.
	if _, err := f.run(t.Context(), "agy@home"); !errors.As(err, &quota) {
		t.Fatalf("cooling pool: %v", err)
	}
	if runs := f.takeRuns(); !slices.Equal(runs, []string{"agy@home"}) {
		t.Fatalf("cooling pool runs %v", runs)
	}
}

func TestAgyModelRunOtherFailuresDoNotRotate(t *testing.T) {
	f := newAgyRunFleet(t, assistantwire.AgyPoolAutoFallback)
	f.mu.Lock()
	f.fail["agy@work"] = &rpc.Error{Code: proto.CodeModelRunLoggedOut, Message: "model.run: agy@work is not logged in here"}
	f.mu.Unlock()
	if _, err := f.run(t.Context(), "agy@work"); err == nil {
		t.Fatal("a signed-out account answered")
	}
	if runs := f.takeRuns(); !slices.Equal(runs, []string{"agy@work"}) {
		t.Fatalf("a sign-in failure rotated to %v", runs)
	}
	if _, cooling := f.component.AgyRunCooling("l4", "agy@work", "", time.Now()); cooling {
		t.Fatal("a sign-in failure marked the account as out of quota")
	}
}

func TestAgyModelRunConcurrentRunsShareOneCooldownBook(t *testing.T) {
	f := newAgyRunFleet(t, assistantwire.AgyPoolPooled)
	f.limit("agy@work", "Individual quota reached.")
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for range 32 {
		wg.Go(func() {
			reply, err := f.run(t.Context(), "agy@work")
			if err == nil && reply.Text == "answer from agy@work" {
				err = errors.New("a used-up account answered")
			}
			if err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if _, cooling := f.component.AgyRunCooling("l4", "agy@work", "", time.Now()); !cooling {
		t.Fatal("concurrent runs lost the cooldown")
	}
	for _, launcher := range f.takeRuns() {
		if launcher == "agy@spare" {
			t.Fatal("a run skipped the better-ranked account")
		}
	}
}

func TestAgyRunCooldownsKeepTheLaterEndAndForgetFinishedOnes(t *testing.T) {
	var book agyRunCooldowns
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	key := agyRunCooldownKey{"l4", "agy@work", "gemini"}
	old := agyRunCooldownKey{"l4", "agy@home", ""}
	book.mark(old, now.Add(time.Minute), now)
	book.mark(key, now.Add(2*time.Hour), now)
	book.mark(key, now.Add(time.Hour), now)
	if until, ok := book.cooling(key, now); !ok || !until.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("an earlier end replaced a later one: %v %t", until, ok)
	}
	if _, ok := book.cooling(agyRunCooldownKey{"l4", "agy@work", "claude"}, now); ok {
		t.Fatal("a cooldown spread to another model")
	}
	book.mark(key, now.Add(3*time.Hour), now.Add(2*time.Minute))
	if _, kept := book.until[old]; kept {
		t.Fatal("a finished cooldown stayed in the book")
	}
	book.clear(key)
	if _, ok := book.cooling(key, now); ok {
		t.Fatal("a success did not end the cooldown")
	}
}
