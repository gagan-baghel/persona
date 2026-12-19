package node

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgyProfileRuntimeScopeSurvivesUpdatesHistoryAndReconnect(t *testing.T) {
	host := &runtimeConn{hello: runtimeHello{Runtime: agyRuntimeID, Agent: agyAgent}}
	node := &Node{state: newState()}
	row := proto.Session{SessionID: "agy-limited", Launcher: "agy", TurnErrorKind: proto.TurnErrorUsageLimit}
	offline := normalizeRuntimeSessions(host, []proto.Session{row})[0]
	node.state.merge(map[string]sessionState{row.SessionID: {Launcher: "agy@work"}})
	node.decorateState(&offline, false)
	live := node.normalizeRuntimeSessionsWithForkDenied(host, []proto.Session{row}, nil)[0]
	history := node.normalizeRuntimeRowsWithForkDenied(host, []proto.Session{row}, func(_, text string) string { return text }, nil)[0]
	row.Launcher, row.TurnErrorKind = "", ""
	recovered := node.normalizeRuntimeSessionsWithForkDenied(host, []proto.Session{row}, nil)[0]
	for _, session := range []proto.Session{offline, live, history, recovered} {
		if session.Launcher != "agy@work" || session.QuotaScope() != "agy-profile:work" {
			t.Fatalf("launcher %q, scope %q", session.Launcher, session.QuotaScope())
		}
	}
}

func TestLauncherQuotaScopesUseConfiguredAccountInstances(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	rows := launcherQuotaScopes([]proto.Launcher{
		{Name: "claude-first", ConfigDir: first},
		{Name: "claude-same", ConfigDir: first},
		{Name: "claude-second", ConfigDir: second},
		{Name: "unknown"},
	})
	if rows[0].QuotaScope == "" || rows[0].QuotaScope != rows[1].QuotaScope ||
		rows[0].QuotaScope == rows[2].QuotaScope || rows[3].QuotaScope != "" {
		t.Fatalf("Claude accounts: %+v", rows)
	}
	aliases, _ := parseCodexAliases("one\x1fCODEX_HOME=" + first + "\x1fcodex\x1f\x1etwo\x1fCODEX_HOME=" + second + "\x1fcodex\x1f")
	if len(aliases) != 2 || aliases[0].QuotaScope != quotaProfileScope("codex", first) ||
		aliases[1].QuotaScope != quotaProfileScope("codex", second) || aliases[0].QuotaScope == aliases[1].QuotaScope {
		t.Fatalf("Codex accounts: %+v", aliases)
	}
	if runtimeQuotaScope("runtime-a", "same-launcher") == runtimeQuotaScope("runtime-b", "same-launcher") {
		t.Fatal("two registered runtime instances share a quota scope")
	}
}

func TestNodeRuntimeQuotaScopeFollowsAgyAccountSignIn(t *testing.T) {
	home := t.TempDir()
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(agyDir, "antigravity-oauth-token")
	n := &Node{home: home}

	if err := os.WriteFile(tokenPath, []byte(`{"id_token_email":"a@example.com","refresh_token":"rt-a","access_token":"at-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	scopeA1 := n.runtimeQuotaScope(agyRuntimeID, agyAgent)

	// Access-token refresh of the same account keeps the quota scope stable.
	if err := os.WriteFile(tokenPath, []byte(`{"id_token_email":"a@example.com","refresh_token":"rt-a","access_token":"at-2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	scopeA2 := n.runtimeQuotaScope(agyRuntimeID, agyAgent)
	if scopeA1 != scopeA2 {
		t.Fatalf("same account access-token refresh changed quota scope: %q != %q", scopeA1, scopeA2)
	}
	if !proto.MatchesRuntimeQuotaScope(scopeA1, agyRuntimeID, agyAgent) {
		t.Fatalf("signed-in scope %q does not match runtime:agy base scope", scopeA1)
	}
	if scopeA1 == proto.RuntimeQuotaScope(agyRuntimeID, agyAgent) {
		t.Fatalf("signed-in scope %q equals bare unscoped value", scopeA1)
	}

	// Switching accounts produces a distinct quota scope that still matches runtime:agy.
	if err := os.WriteFile(tokenPath, []byte(`{"id_token_email":"b@example.com","refresh_token":"rt-b","access_token":"at-3"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	scopeB := n.runtimeQuotaScope(agyRuntimeID, agyAgent)
	if scopeB == scopeA1 {
		t.Fatalf("account switch kept same quota scope %q", scopeB)
	}
	if !proto.MatchesRuntimeQuotaScope(scopeB, agyRuntimeID, agyAgent) {
		t.Fatalf("switched-account scope %q does not match runtime:agy base scope", scopeB)
	}
}
