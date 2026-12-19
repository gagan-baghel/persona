package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// 设置 › 模型供应商 with a bash machine, an offline one and one too slow to answer (#2854): the bash machine's
// launchers come with their rc file, plain claude shows as the built-in launcher by machine, every machine says how
// its list came in, and the page never waits past the per-machine timeout.
func TestLauncherListSaysHowEachMachineSynced(t *testing.T) {
	s, f, _ := modelService(t)
	h := useHostM7(s, f)
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 300 * time.Millisecond
	t.Cleanup(func() { LauncherSyncTimeout = old })
	f.mu.Lock()
	f.devices = []assistantwire.Device{
		{ID: "box", Name: "Box", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "slow", Name: "Slow", Online: true, Reachable: true},
		{ID: "away", Name: "Away"},
	}
	f.zshrc = map[string][]proto.Launcher{"box": {{Name: "claude", Model: "默认"}, {Name: "codex", Model: "默认", Agent: "codex", Source: "zshrc"},
		{Name: "kcc", BaseURL: "https://gw.example.com", Source: "zshrc"}}}
	h.rcFiles = map[string]string{"box": "~/.bashrc"}
	h.slowLaunchers = map[string]bool{"slow": true}
	for _, id := range []string{"box", "slow", "away"} {
		f.sessions[id] = nil
	}
	f.mu.Unlock()

	started := time.Now()
	code, raw := launcherCall(t, f, "GET", "/api/v1/launchers", "")
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("the list waited %v for the slow machine", took)
	}
	var res launcherSyncReplyM7
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &res) != nil {
		t.Fatalf("%d %s", code, raw)
	}
	byName := map[string]LauncherView{}
	for _, v := range res.Launchers {
		byName[v.Name] = v
	}
	if v := byName["kcc"]; v.Source != "zshrc" || !slices.Equal(v.RCFiles, []string{"~/.bashrc"}) || !slices.Equal(v.Machines, []string{"box"}) || len(v.Stale) != 0 {
		t.Errorf("kcc: %+v", v)
	}
	if v := byName["claude"]; v.Source != "builtin" || !slices.Equal(v.Machines, []string{"box"}) || v.Versions["box"] != "2.1.0" {
		t.Errorf("claude: %+v", v)
	}
	states := map[string]LauncherSync{}
	for _, st := range res.Sync {
		states[st.Machine] = st
	}
	if st := states["box"]; st.State != "ok" || st.RCFile != "~/.bashrc" || st.Shell != "bash" || st.SyncedAt == nil || st.Name != "Box" {
		t.Errorf("box: %+v", st)
	}
	if st := states["slow"]; st.State != "timeout" {
		t.Errorf("slow: %+v", st)
	}
	if st := states["away"]; st.State != "offline" {
		t.Errorf("away: %+v", st)
	}

	// The built-in claude has its own page, and hides like an rc-file launcher (#4384): out of the computer's picker,
	// listed as hidden, back with restore.
	if code, raw := launcherCall(t, f, "GET", "/api/v1/launchers/claude", ""); code != http.StatusOK {
		t.Errorf("detail: %d %s", code, raw)
	}
	picker := func() string {
		_, raw := launcherCall(t, f, "GET", "/api/v1/machines/box/launchers", "")
		return raw
	}
	if !strings.Contains(picker(), `"name":"claude"`) {
		t.Fatalf("claude not in the picker before hiding: %s", picker())
	}
	if code, raw := launcherCall(t, f, "DELETE", "/api/v1/launchers/claude", ""); code != http.StatusOK {
		t.Errorf("hide claude: %d %s", code, raw)
	}
	if code, raw := launcherCall(t, f, "GET", "/api/v1/launchers/claude", ""); code != http.StatusOK || !strings.Contains(raw, `"hidden":true`) {
		t.Errorf("hidden detail: %d %s", code, raw)
	}
	if strings.Contains(picker(), `"name":"claude"`) || !strings.Contains(picker(), `"name":"codex"`) {
		t.Errorf("picker with claude hidden: %s", picker())
	}
	if code, raw := launcherCall(t, f, "POST", "/api/v1/launchers/claude/restore", ""); code != http.StatusOK {
		t.Errorf("restore claude: %d %s", code, raw)
	}
	if !strings.Contains(picker(), `"name":"claude"`) {
		t.Errorf("claude not back in the picker: %s", picker())
	}
	// 模型配置's 「Claude Code 默认」 says where it is.
	for _, p := range s.ModelProviders(t.Context()) {
		if p.ID == "launcher.claude" && !slices.Equal(p.Machines, []string{"box"}) {
			t.Errorf("launcher.claude machines %v", p.Machines)
		}
	}
}

// A machine that answered before and is offline now keeps its launchers, marked stale, with its rc file.
func TestOfflineMachinesLaunchersAreStale(t *testing.T) {
	_, f, _ := modelService(t)
	f.mu.Lock()
	f.devices = []assistantwire.Device{{ID: "away", Name: "Away", Online: true, Reachable: true}}
	f.zshrc = map[string][]proto.Launcher{"away": {{Name: "kcc", BaseURL: "https://gw.example.com", Source: "zshrc"}}}
	f.sessions["away"] = nil
	f.mu.Unlock()
	if code, raw := launcherCall(t, f, "GET", "/api/v1/launchers", ""); code != 200 {
		t.Fatal(code, raw)
	}
	f.mu.Lock()
	f.devices = []assistantwire.Device{{ID: "away", Name: "Away"}}
	f.mu.Unlock()
	var raw string
	waitForT5(t, "the offline launcher refresh", func() bool {
		_, raw = launcherCall(t, f, "GET", "/api/v1/launchers", "")
		var res launcherSyncReplyM7
		_ = json.Unmarshal([]byte(raw), &res)
		i := slices.IndexFunc(res.Launchers, func(v LauncherView) bool { return v.Name == "kcc" })
		return i >= 0 && slices.Equal(res.Launchers[i].Stale, []string{"away"}) && slices.Equal(res.Launchers[i].RCFiles, []string{"~/.zshrc"}) &&
			len(res.Sync) == 1 && res.Sync[0].State == "offline" && res.Sync[0].SyncedAt != nil
	})
}

// A slow node never holds the list: the last snapshot answers while one refresh runs behind it (#3198).
func TestLauncherListAnswersLastSeenWhileRefreshRuns(t *testing.T) {
	s, f, _ := modelService(t)
	h := useHostL2(s, f)
	f.mu.Lock()
	f.devices = []assistantwire.Device{{ID: "box", Online: true, Reachable: true}, {ID: "slow", Online: true, Reachable: true}}
	f.zshrc = map[string][]proto.Launcher{"box": {{Name: "before"}}, "slow": {}}
	for _, id := range []string{"box", "slow"} {
		f.sessions[id] = nil
	}
	f.mu.Unlock()
	_ = s.ZshrcLaunchers(t.Context(), true) // prime the last-seen snapshot without the route under test
	s.models.ZshrcMu.Lock()
	s.models.Zshrc, s.models.ZshrcSync = nil, nil // a restart keeps the persisted snapshot, not the memory
	s.models.ZshrcMu.Unlock()

	gate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	t.Cleanup(release)
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{"box": {{Name: "after"}}, "slow": {}}
	h.gate = gate
	f.mu.Unlock()

	type answer struct {
		code int
		raw  string
	}
	asyncCall := func() <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			r := httptest.NewRequest("GET", "/api/v1/launchers", strings.NewReader(""))
			ctx, cancel := context.WithCancel(r.Context())
			recorder := httptest.NewRecorder()
			f.ServeHTTP(recorder, r.WithContext(ctx))
			cancel() // the background refresh must outlive the client request
			ch <- answer{recorder.Code, recorder.Body.String()}
		}()
		return ch
	}
	await := func(ch <-chan answer) answer {
		t.Helper()
		select {
		case a := <-ch:
			return a
		case <-time.After(2 * time.Second):
			t.Fatal("the list waited for the gated node instead of answering last seen")
			return answer{}
		}
	}

	countCalls := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		calls := 0
		for _, call := range f.calls {
			if call.Method == assistantwire.DeviceLaunchersList {
				calls++
			}
		}
		return calls
	}
	first := await(asyncCall())
	waitForT5(t, "the background refresh to reach both nodes", func() bool { return countCalls() >= 4 })
	second := await(asyncCall())
	for _, a := range []answer{first, second} {
		if a.code != http.StatusOK || !strings.Contains(a.raw, "before") || strings.Contains(a.raw, "after") {
			t.Fatalf("cached answer: %d %s", a.code, a.raw)
		}
	}
	if calls := countCalls(); calls != 4 { // two to prime, then one per machine for the single background refresh
		t.Fatalf("launchers.list calls = %d, want 4 (concurrent reads started another refresh)", calls)
	}

	release()
	waitForT5(t, "the refreshed launcher snapshot", func() bool {
		snapshot, _ := s.ZshrcLaunchersLastSeen(t.Context())
		for _, machine := range snapshot {
			for _, launcher := range machine.Launchers {
				if launcher.Name == "after" {
					return true
				}
			}
		}
		return false
	})
	code, raw := launcherCall(t, f, "GET", "/api/v1/launchers", "")
	if code != http.StatusOK || !strings.Contains(raw, "after") {
		t.Fatalf("the refreshed snapshot did not reach the route: %d %s", code, raw)
	}
}
