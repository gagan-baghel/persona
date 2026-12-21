package cardpolicy

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRevokedStandingScopesThreeState(t *testing.T) {
	appID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/real/app", Root: "/real/app", CommonDir: "/real/app/.git"}
	wtID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/wt/app/sub", Root: "/wt/app", CommonDir: "/real/app/.git"}
	otherID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/real/other", Root: "/real/other", CommonDir: "/real/other/.git"}

	sc, ok := NewRevokedScope("box", "/code/app", &appID)
	if !ok {
		t.Fatal("expected valid revoked scope")
	}
	scopes := AppendRevokedScope(nil, sc)
	// Round-trip JSON through Postgres jsonb representation.
	raw, err := json.Marshal(scopes)
	if err != nil {
		t.Fatal(err)
	}
	var loaded []RevokedScope
	if err := json.Unmarshal(raw, &loaded); err != nil || len(loaded) != 1 {
		t.Fatalf("unmarshal revoked scopes: %+v %v", loaded, err)
	}

	read := func(dir string) (proto.RepositoryIdentity, bool) {
		switch dir {
		case "/wt/app/sub":
			return wtID, true
		case "/code/other":
			return otherID, true
		default:
			return proto.RepositoryIdentity{}, false
		}
	}
	if got := MatchRevokedScopes(loaded, "box", []string{"/code/app"}, read); got != ScopeMatch {
		t.Fatalf("exact match = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(loaded, "box", []string{"/wt/app/sub"}, read); got != ScopeMatch {
		t.Fatalf("linked worktree match = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(loaded, "box", []string{"/code/other"}, read); got != ScopeNoMatch {
		t.Fatalf("disjoint repo = %v, want ScopeNoMatch", got)
	}
	if got := MatchRevokedScopes(loaded, "box", []string{"/code/other", "/wt/app/sub"}, read); got != ScopeMatch {
		t.Fatalf("multi-repo container with one revoked repo = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(loaded, "box", []string{"/code/unknown"}, read); got != ScopeUnknown {
		t.Fatalf("unverifiable path on machine with revocation = %v, want ScopeUnknown", got)
	}
	// Machine with no revocations does not call readIdentity and returns ScopeNoMatch.
	called := false
	if got := MatchRevokedScopes(loaded, "other-box", []string{"/code/unknown"}, func(string) (proto.RepositoryIdentity, bool) {
		called = true
		return proto.RepositoryIdentity{}, false
	}); got != ScopeNoMatch || called {
		t.Fatalf("unrelated machine = %v (called=%v), want ScopeNoMatch without RPC", got, called)
	}

	// Narrower subdirectory regrant does NOT clear a repo-root revocation; equal-scope linked worktree regrant DOES clear it.
	if kept := ClearRegrantedScope(loaded, "box", "/wt/app/sub", &wtID); len(kept) != 1 {
		t.Fatalf("narrower regrant cleared root revocation: %+v", kept)
	}
	// Moved symlink regrant with a DIFFERENT physical identity must NOT silently clear the prior physical denial.
	movedLinkID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/real/other", Root: "/real/other", CommonDir: "/real/other/.git"}
	if kept := ClearRegrantedScope(loaded, "box", "/code/app", &movedLinkID); len(kept) != 1 {
		t.Fatalf("repointed symlink with different physical identity cleared prior revocation: %+v", kept)
	}
	wtRootID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/wt/app", Root: "/wt/app", CommonDir: "/real/app/.git"}
	if cleared := ClearRegrantedScope(loaded, "box", "/wt/app", &wtRootID); len(cleared) != 0 {
		t.Fatalf("regrant did not clear revoked scope: %+v", cleared)
	}

	// Physical containment is preserved even when .git is moved aside (task reports IsRepo: false inside revoked repo root).
	movedGitChild := proto.RepositoryIdentity{Version: 1, IsRepo: false, Cwd: "/real/app/sub"}
	if got := MatchRevokedScopes(loaded, "box", []string{"/alias/app-sub"}, func(string) (proto.RepositoryIdentity, bool) {
		return movedGitChild, true
	}); got != ScopeMatch {
		t.Fatalf("physical child after .git moved aside = %v, want ScopeMatch", got)
	}
	// Independent sibling clone and same-prefix sibling remain ScopeNoMatch.
	siblingClone := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/real/app-clone", Root: "/real/app-clone", CommonDir: "/real/app-clone/.git"}
	if got := MatchRevokedScopes(loaded, "box", []string{"/real/app-clone"}, func(string) (proto.RepositoryIdentity, bool) {
		return siblingClone, true
	}); got != ScopeNoMatch {
		t.Fatalf("independent sibling clone = %v, want ScopeNoMatch", got)
	}
	// Missing required path on a machine with revocations returns ScopeUnknown (never skipped).
	if got := MatchRevokedScopes(loaded, "box", []string{""}, read); got != ScopeUnknown {
		t.Fatalf("empty required path on revoked machine = %v, want ScopeUnknown", got)
	}
	if got := MatchRevokedScopes(loaded, "box", nil, read); got != ScopeUnknown {
		t.Fatalf("no target paths on revoked machine = %v, want ScopeUnknown", got)
	}
	// Invalid repository identity (cwd outside root) fails closed as ScopeUnknown.
	badID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/outside", Root: "/real/other", CommonDir: "/real/other/.git"}
	if got := MatchRevokedScopes(loaded, "box", []string{"/outside"}, func(string) (proto.RepositoryIdentity, bool) {
		return badID, true
	}); got != ScopeUnknown {
		t.Fatalf("inconsistent repo identity = %v, want ScopeUnknown", got)
	}
	// Same-edit replacement of identical (machine, dir) produces no false revocation even when offline (read == nil).
	if updated := UpdateRevokedScopes(nil, [][2]string{{"box", "/code/app"}}, [][2]string{{"box", "/code/app"}}, nil); len(updated) != 0 {
		t.Fatalf("same-edit replacement left false revocation: %+v", updated)
	}
	// Verified compaction subsumes narrower revoked scopes when a broader parent is revoked.
	subID := proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: "/real/app/sub", Root: "/real/app", CommonDir: "/real/app/.git"}
	subScope, _ := NewRevokedScope("box", "/code/app/sub", &subID)
	compacted := AppendRevokedScope(AppendRevokedScope(nil, subScope), sc)
	if len(compacted) != 1 {
		t.Fatalf("expected broader scope to compact narrower scope, got %d: %+v", len(compacted), compacted)
	}
	// Capacity bound rejects additions past MaxRevokedScopes.
	extraScope, _ := NewRevokedScope("box", "/code/extra", &otherID)
	if err := CheckRevokedScopeCapacity(make([]RevokedScope, MaxRevokedScopes), []RevokedScope{extraScope}); err == nil {
		t.Fatal("expected capacity error when revoked + active exceeds MaxRevokedScopes")
	}
	// Legacy node returning IsRepo=false without NonRepoVerified fails closed as ScopeUnknown when repo revocation exists.
	legacyNonRepo := proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: false, Cwd: "/wt/broken"}
	if got := MatchRevokedScopes(loaded, "box", []string{"/wt/broken"}, func(string) (proto.RepositoryIdentity, bool) {
		return legacyNonRepo, true
	}); got != ScopeUnknown {
		t.Fatalf("legacy ambiguous non-repo = %v, want ScopeUnknown", got)
	}
	verifiedNonRepo := proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: false, NonRepoVerified: true, Cwd: "/tmp/plain"}
	if got := MatchRevokedScopes(loaded, "box", []string{"/tmp/plain"}, func(string) (proto.RepositoryIdentity, bool) {
		return verifiedNonRepo, true
	}); got != ScopeNoMatch {
		t.Fatalf("verified disjoint non-repo = %v, want ScopeNoMatch", got)
	}
	// Non-Git parent revocation/regrant must NOT compact or clear a child Git repo's linked-worktree denial.
	parentNonGit := proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: false, NonRepoVerified: true, Cwd: "/real"}
	parentScope, _ := NewRevokedScope("box", "/real", &parentNonGit)
	if kept := AppendRevokedScope(loaded, parentScope); len(kept) != 2 {
		t.Fatalf("non-Git parent compacted child Git repo revocation: %+v", kept)
	}
	if kept := ClearRegrantedScope(loaded, "box", "/real", &parentNonGit); len(kept) != 1 {
		t.Fatalf("non-Git parent regrant cleared child Git repo revocation: %+v", kept)
	}
	// Repointed alias under same spelling preserves both distinct identities.
	aliasA, _ := NewRevokedScope("box", "/code/current", &appID)
	aliasB, _ := NewRevokedScope("box", "/code/current", &otherID)
	if both := AppendRevokedScope(AppendRevokedScope(nil, aliasA), aliasB); len(both) != 2 {
		t.Fatalf("repointed alias overwrote prior identity: %+v", both)
	} else if rem, gone := RemoveRevokedScopes(both, []RevokedScopeSelector{NewRevokedScopeSelector("box", "/code/current", "/real/other")}); len(rem) != 1 || len(gone) != 1 {
		t.Fatalf("selective RemoveRevokedScopes failed: rem=%+v gone=%+v", rem, gone)
	}
	// Unresolved identity-less revocation never re-resolves today's alias to prove disjointness.
	noIDScope, _ := NewRevokedScope("box", "/code/current", nil)
	if got := MatchRevokedScopes([]RevokedScope{noIDScope}, "box", []string{"/code/other"}, read); got != ScopeUnknown {
		t.Fatalf("unresolved identity-less revocation = %v, want ScopeUnknown", got)
	}
	// Scope keys remain deterministic across JSON round-trip and filter only confirmed scopes.
	scOther, _ := NewRevokedScope("box", "/code/other", &otherID)
	both := []RevokedScope{loaded[0], scOther}
	state, matchedKeys := MatchedRevokedScopeKeys(both, "box", []string{"/code/app"}, read)
	wantKeys := []string{loaded[0].Key(), UnverifiedTargetKey("box", "/code/app")}
	if state != ScopeMatch || len(matchedKeys) != len(wantKeys) || matchedKeys[0] != wantKeys[0] || matchedKeys[1] != wantKeys[1] {
		t.Fatalf("MatchedRevokedScopeKeys(/code/app) = (%v, %v), want (ScopeMatch, %v)", state, matchedKeys, wantKeys)
	}
	filtered := FilterRevokedScopes(both, matchedKeys)
	if len(filtered) != 1 || filtered[0].Key() != scOther.Key() {
		t.Fatalf("FilterRevokedScopes kept %+v, want only scOther", filtered)
	}
	if got := MatchRevokedScopes(filtered, "box", []string{"/wt/app/sub"}, read); got != ScopeNoMatch {
		t.Fatalf("confirmed repo worktree after filtering = %v, want ScopeNoMatch", got)
	}
	if got := MatchRevokedScopes(filtered, "box", []string{"/code/other"}, read); got != ScopeMatch {
		t.Fatalf("unconfirmed revoked repo B after filtering = %v, want ScopeMatch", got)
	}
	// Unreadable target paths record exact-path ut_ keys: owner confirmation exempts only that exact
	// still-unreadable path, never a drifted path and never a path whose identity later becomes readable.
	unreadableState, unreadableKeys := MatchedRevokedScopeKeysWith(both, nil, "box", []string{"/code/tools"}, read)
	wantToolKey := UnverifiedTargetKey("box", "/code/tools")
	if unreadableState != ScopeUnknown || len(unreadableKeys) != 1 || unreadableKeys[0] != wantToolKey {
		t.Fatalf("unreadable target = (%v, %v), want (ScopeUnknown, [%s])", unreadableState, unreadableKeys, wantToolKey)
	}
	if got, _ := MatchedRevokedScopeKeysWith(both, unreadableKeys, "box", []string{"/code/tools"}, read); got != ScopeNoMatch {
		t.Fatalf("confirmed exact unreadable target = %v, want ScopeNoMatch", got)
	}
	if got, keys := MatchedRevokedScopeKeysWith(both, unreadableKeys, "box", []string{"/code/tools2"}, read); got != ScopeUnknown || len(keys) != 1 || keys[0] != UnverifiedTargetKey("box", "/code/tools2") {
		t.Fatalf("drifted unreadable target = (%v, %v), want ScopeUnknown with new ut_ key", got, keys)
	}
	if got, _ := MatchedRevokedScopeKeysWith(both, unreadableKeys, "box", []string{"/code/tools"}, func(string) (proto.RepositoryIdentity, bool) {
		return appID, true
	}); got != ScopeMatch {
		t.Fatalf("previously unreadable path resolving to revoked repo = %v, want ScopeMatch", got)
	}
	if got, emptyKeys := MatchedRevokedScopeKeysWith(both, nil, "box", nil, read); got != ScopeUnknown || len(emptyKeys) != 1 || emptyKeys[0] != UnverifiedTargetKey("box", "") {
		t.Fatalf("empty target paths = (%v, %v), want ScopeUnknown with empty-path ut_ key", got, emptyKeys)
	} else if got2, _ := MatchedRevokedScopeKeysWith(both, emptyKeys, "box", nil, read); got2 != ScopeNoMatch {
		t.Fatalf("confirmed empty target paths = %v, want ScopeNoMatch", got2)
	}
	// Online same-edit repoint records the previous identity as identity-only so the re-granted alias path
	// (now pointing to B) does not false-match by directory string while A's identity remains blocked.
	repointedRevoked := UpdateRevokedScopesWithSnapshots(nil, []RevokedScopeInput{NewRevokedScopeInput("box", "/code/app", &appID)}, [][2]string{{"box", "/code/app"}}, func(string, string) (proto.RepositoryIdentity, bool) {
		return otherID, true
	})
	if len(repointedRevoked) != 1 {
		t.Fatalf("repointed same-edit revoked = %+v, want 1", repointedRevoked)
	}
	if got := MatchRevokedScopes(repointedRevoked, "box", []string{"/code/app"}, func(string) (proto.RepositoryIdentity, bool) {
		return otherID, true
	}); got != ScopeNoMatch {
		t.Fatalf("re-granted alias pointing to B = %v, want ScopeNoMatch", got)
	}
	if got := MatchRevokedScopes(repointedRevoked, "box", []string{"/wt/app/sub"}, read); got != ScopeMatch {
		t.Fatalf("prior repointed repo A worktree = %v, want ScopeMatch", got)
	}
	// Same-edit replacement of identical (machine, dir) while offline produces no false revocation even with a saved identity.
	offlineRead := func(string, string) (proto.RepositoryIdentity, bool) { return proto.RepositoryIdentity{}, false }
	if updated := UpdateRevokedScopesWithSnapshots(nil, []RevokedScopeInput{NewRevokedScopeInput("box", "/code/app", &appID)}, [][2]string{{"box", "/code/app"}}, offlineRead); len(updated) != 0 {
		t.Fatalf("offline same-edit replacement left false revocation: %+v", updated)
	}
	if carried := CarryForwardGrantIdentity("box", "/code/app", []RevokedScopeInput{NewRevokedScopeInput("box", "/code/app", &appID)}, offlineRead); carried == nil || !SameVerifiedIdentity(*carried, appID) {
		t.Fatalf("CarryForwardGrantIdentity offline = %+v, want appID", carried)
	}
	// Legacy node non-repo revocation without a saved identity scopes to that directory only, not the whole machine.
	legacyNotes := proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: false, Cwd: "/home/example/notes"}
	legacyRevoked := UpdateRevokedScopesWithSnapshots(nil, []RevokedScopeInput{NewRevokedScopeInput("box", "/home/example/notes", nil)}, nil, func(string, string) (proto.RepositoryIdentity, bool) {
		return legacyNotes, true
	})
	if len(legacyRevoked) != 1 {
		t.Fatalf("legacy non-repo revoked = %+v, want 1", legacyRevoked)
	}
	if got := MatchRevokedScopes(legacyRevoked, "box", []string{"/home/example/notes/sub"}, func(string) (proto.RepositoryIdentity, bool) {
		return proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: false, Cwd: "/home/example/notes/sub"}, true
	}); got != ScopeMatch {
		t.Fatalf("legacy non-repo child = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(legacyRevoked, "box", []string{"/code/other"}, read); got != ScopeNoMatch {
		t.Fatalf("unrelated repo after legacy non-repo revocation = %v, want ScopeNoMatch", got)
	}
}

func TestCheckStandingGrantFieldsRejectsInvalidInputs(t *testing.T) {
	for _, dir := range []string{"/", "/code", "~/code/example", "relative/path", "/code/*", "/code/app/../other", "/code/example/"} {
		if err := CheckStandingGrantFields(false, "box", dir, []string{"merge"}, nil, "quote", "main"); err == nil {
			t.Errorf("broad/ambiguous directory accepted: %q", dir)
		}
	}
	for _, tc := range []struct {
		name, machine, quote, source string
		actions                      []string
	}{
		{"machine", "", "quote", "main", []string{"merge"}},
		{"actions", "box", "quote", "main", []string{"all"}},
		{"quote", "box", "", "main", []string{"merge"}},
		{"source", "box", "quote", "", []string{"merge"}},
	} {
		if err := CheckStandingGrantFields(false, tc.machine, "/code/example", tc.actions, nil, tc.quote, tc.source); err == nil {
			t.Errorf("invalid %s accepted", tc.name)
		}
	}
}

func TestUnverifiedWorktreeKeyAndUnverifiedSkipBoundaries(t *testing.T) {
	repo := func(cwd, root, common string) proto.RepositoryIdentity {
		return proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: true, Cwd: cwd, Root: root, CommonDir: common}
	}
	appID := repo("/code/app", "/code/app", "/code/app/.git")
	revA, _ := NewRevokedScope("box", "/code/app", &appID)
	unreadable := func(string) (proto.RepositoryIdentity, bool) { return proto.RepositoryIdentity{}, false }

	// First attempt: engine-created worktree /worktrees/tools-1 is unreadable; emits both ut_ and utw_ keys.
	wtKey := UnverifiedWorktreeKey("box", "/code/tools", "feat/x")
	aliases1 := map[string]string{"/worktrees/tools-1": wtKey}
	state, keys := MatchedRevokedScopeKeysWithAliases([]RevokedScope{revA}, nil, "box", []string{"/worktrees/tools-1", "/code/tools"}, aliases1, func(dir string) (proto.RepositoryIdentity, bool) {
		if dir == "/code/tools" {
			return repo("/code/tools", "/code/tools", "/code/tools/.git"), true
		}
		return proto.RepositoryIdentity{}, false
	})
	if state != ScopeUnknown {
		t.Fatalf("first unreadable worktree = (%v, %v), want ScopeUnknown", state, keys)
	}
	wantUt1 := UnverifiedTargetKey("box", "/worktrees/tools-1")
	if len(keys) != 2 || keys[0] != wantUt1 || keys[1] != wtKey {
		t.Fatalf("emitted keys = %v, want [%s %s]", keys, wantUt1, wtKey)
	}

	// Second attempt: engine creates a fresh path /worktrees/tools-2 for the same (machine, sourceDir, branch).
	aliases2 := map[string]string{"/worktrees/tools-2": wtKey}
	if got, gotKeys := MatchedRevokedScopeKeysWithAliases([]RevokedScope{revA}, keys, "box", []string{"/worktrees/tools-2", "/code/tools"}, aliases2, func(dir string) (proto.RepositoryIdentity, bool) {
		if dir == "/code/tools" {
			return repo("/code/tools", "/code/tools", "/code/tools/.git"), true
		}
		return proto.RepositoryIdentity{}, false
	}); got != ScopeNoMatch || len(gotKeys) != 0 {
		t.Fatalf("fresh path with confirmed utw_ key = (%v, %v), want ScopeNoMatch", got, gotKeys)
	}

	// Different branch must NOT be exempted by the confirmed utw_ key.
	otherBranchAliases := map[string]string{"/worktrees/tools-2": UnverifiedWorktreeKey("box", "/code/tools", "feat/other")}
	if got, _ := MatchedRevokedScopeKeysWithAliases([]RevokedScope{revA}, keys, "box", []string{"/worktrees/tools-2"}, otherBranchAliases, unreadable); got != ScopeUnknown {
		t.Fatalf("different branch = %v, want ScopeUnknown", got)
	}

	// Readable checkout resolving into revoked repo A must STILL return ScopeMatch despite confirmed utw_ key.
	if got, _ := MatchedRevokedScopeKeysWithAliases([]RevokedScope{revA}, keys, "box", []string{"/worktrees/tools-2"}, aliases2, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/wt/app", "/wt/app", "/code/app/.git"), true
	}); got != ScopeMatch {
		t.Fatalf("readable revoked repo checkout = %v, want ScopeMatch", got)
	}

	// Literal match against revoked /code/app must STILL return ScopeMatch even while unreadable.
	if got, _ := MatchedRevokedScopeKeysWithAliases([]RevokedScope{revA}, keys, "box", []string{"/code/app"}, map[string]string{"/code/app": wtKey}, unreadable); got != ScopeMatch {
		t.Fatalf("literal revoked directory = %v, want ScopeMatch", got)
	}

	// Documented behavior: confirmed ut_ path skips offline_both and overflowed while unreadable; a
	// machine_fallback marker also needs its own current key (the caller filters confirmed scopes out).
	var legacy, overflowed, fallback RevokedScope
	_ = json.Unmarshal([]byte(`{"machine_id":"box","directory":"/srv/offline"}`), &legacy)
	_ = json.Unmarshal([]byte(`{"machine_id":"box","directory":"/srv/big","common_dir_hash":"x","is_repo":true,"has_identity":true,"overflowed":true}`), &overflowed)
	_ = json.Unmarshal([]byte(`{"machine_id":"box","directory":"*","overflowed":true,"machine_fallback":true}`), &fallback)
	confirmedTools := []string{UnverifiedTargetKey("box", "/code/tools")}
	for name, sc := range map[string]RevokedScope{"offline_both": legacy, "overflowed": overflowed} {
		if got, _ := MatchedRevokedScopeKeysWith([]RevokedScope{sc}, confirmedTools, "box", []string{"/code/tools"}, unreadable); got != ScopeNoMatch {
			t.Fatalf("confirmed ut_ vs %s while unreadable = %v, want ScopeNoMatch", name, got)
		}
	}
	if got, keys := MatchedRevokedScopeKeysWith([]RevokedScope{fallback}, confirmedTools, "box", []string{"/code/tools"}, unreadable); got != ScopeUnknown || !slices.Contains(keys, fallback.Key()) {
		t.Fatalf("confirmed ut_ vs unconfirmed machine_fallback = (%v, %v), want ScopeUnknown with the marker key", got, keys)
	}
	both := append(slices.Clone(confirmedTools), fallback.Key())
	if got, _ := MatchedRevokedScopeKeysWith(FilterRevokedScopes([]RevokedScope{fallback}, both), both, "box", []string{"/code/tools"}, unreadable); got != ScopeNoMatch {
		t.Fatalf("confirmed ut_ and marker key while unreadable = %v, want ScopeNoMatch", got)
	}
}

func TestRevokedScopeCapReservationCompactionAndIsolation(t *testing.T) {
	repo := func(cwd, root, common string) proto.RepositoryIdentity {
		return proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: true, Cwd: cwd, Root: root, CommonDir: common}
	}

	// 1. Offline byte-cap reservation rejects 24 offline 200-char dirs whose identity fields would exceed 16 KiB.
	offlineBig := make([]RevokedScope, 0, 24)
	for i := range 24 {
		dir := fmt.Sprintf("/code/%02d-%s", i, strings.Repeat("x", 192))
		sc, _ := NewRevokedScope("box", dir, nil)
		offlineBig = append(offlineBig, sc)
	}
	if err := CheckRevokedScopeCapacity(nil, offlineBig); err == nil {
		t.Fatal("expected byte-cap rejection for 24 offline 200-char directory grants")
	}

	// 2. Retargeted online grants count ONCE each (64 grants -> 64 entries, <= 16 KiB, both A and B blocked, unrelated cardless).
	var retargeted []RevokedScope
	for i := range MaxRevokedScopes {
		dir := fmt.Sprintf("/code/%02d", i)
		idA := repo(fmt.Sprintf("/real/a%02d", i), fmt.Sprintf("/real/a%02d", i), fmt.Sprintf("/real/a%02d/.git", i))
		idB := repo(fmt.Sprintf("/real/b%02d", i), fmt.Sprintf("/real/b%02d", i), fmt.Sprintf("/real/b%02d/.git", i))
		retargeted = UpdateRevokedScopesWithSnapshots(retargeted, []RevokedScopeInput{NewRevokedScopeInput("box", dir, &idA)}, nil, func(string, string) (proto.RepositoryIdentity, bool) {
			return idB, true
		})
	}
	rawRetargeted, err := json.Marshal(retargeted)
	if err != nil {
		t.Fatal(err)
	}
	if len(retargeted) != MaxRevokedScopes || len(rawRetargeted) > MaxRevokedScopesBytes {
		t.Fatalf("64 retargeted grants: len=%d bytes=%d, want <= %d and <= %d", len(retargeted), len(rawRetargeted), MaxRevokedScopes, MaxRevokedScopesBytes)
	}
	if got := MatchRevokedScopes(retargeted, "box", []string{"/wt/a00"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/wt/a00", "/wt/a00", "/real/a00/.git"), true
	}); got != ScopeMatch {
		t.Fatalf("retargeted saved floor A worktree = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(retargeted, "box", []string{"/wt/b63"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/wt/b63", "/wt/b63", "/real/b63/.git"), true
	}); got != ScopeMatch {
		t.Fatalf("retargeted current target B worktree = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(retargeted, "box", []string{"/code/unrelated"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/code/unrelated", "/code/unrelated", "/code/unrelated/.git"), true
	}); got != ScopeNoMatch {
		t.Fatalf("unrelated repo after 64 retargeted revocations = %v, want ScopeNoMatch", got)
	}

	// 3. Overflow shrinks deep repo_rel to "" (whole repo) without blocking unrelated repos on the same machine.
	var deepScopes []RevokedScope
	deepSub := strings.Repeat("a/", 350) + "pkg"
	for i := range 24 {
		dir := fmt.Sprintf("/code/%02d", i)
		root := fmt.Sprintf("/data/m%02d", i)
		id := repo(root+"/"+deepSub, root, root+"/.git")
		deepScopes = UpdateRevokedScopesWithSnapshots(deepScopes, []RevokedScopeInput{NewRevokedScopeInput("box", dir, nil)}, nil, func(string, string) (proto.RepositoryIdentity, bool) {
			return id, true
		})
	}
	rawDeep, _ := json.Marshal(deepScopes)
	if len(deepScopes) != 24 || len(rawDeep) > MaxRevokedScopesBytes {
		t.Fatalf("24 deep repo_rel scopes: len=%d bytes=%d, want 24 and <= %d", len(deepScopes), len(rawDeep), MaxRevokedScopesBytes)
	}
	// Whole repo (including sibling subdir outside deepSub) is blocked; unrelated repo stays ScopeNoMatch.
	if got := MatchRevokedScopes(deepScopes, "box", []string{"/data/m00/other"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/data/m00/other", "/data/m00", "/data/m00/.git"), true
	}); got != ScopeMatch {
		t.Fatalf("compacted repo sibling dir = %v, want ScopeMatch", got)
	}
	if got := MatchRevokedScopes(deepScopes, "box", []string{"/code/unrelated"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/code/unrelated", "/code/unrelated", "/code/unrelated/.git"), true
	}); got != ScopeNoMatch {
		t.Fatalf("unrelated repo after repo_rel overflow = %v, want ScopeNoMatch", got)
	}

	// 4. Re-approving an existing compacted/overflowed repo root at 64 entries succeeds; adding a 65th fails.
	var compacted64 []RevokedScope
	for i := range MaxRevokedScopes {
		dir := fmt.Sprintf("/code/%02d", i)
		root := fmt.Sprintf("/data/%s-%02d", strings.Repeat("p", 300), i)
		id := repo(root+"/sub", root, root+"/.git")
		compacted64 = UpdateRevokedScopesWithSnapshots(compacted64, []RevokedScopeInput{NewRevokedScopeInput("box", dir, nil)}, nil, func(string, string) (proto.RepositoryIdentity, bool) {
			return id, true
		})
	}
	if len(compacted64) != MaxRevokedScopes {
		t.Fatalf("compacted64 len = %d, want %d", len(compacted64), MaxRevokedScopes)
	}
	root0 := fmt.Sprintf("/data/%s-00", strings.Repeat("p", 300))
	regrant0 := repo(root0, root0, root0+"/.git")
	afterRegrant, err := VerifyAndApplyStandingApproval(
		compacted64, nil,
		[]RevokedScopeInput{NewRevokedScopeInput("box", "/code/00", &regrant0)},
		[]RevokedScopeInput{NewRevokedScopeInput("box", "/code/00", &regrant0)},
		false, nil,
		func(string, string) (proto.RepositoryIdentity, bool) { return regrant0, true },
		fmt.Errorf("stale"),
	)
	if err != nil || len(afterRegrant) != MaxRevokedScopes-1 {
		t.Fatalf("re-approving compacted repo 0 at capacity failed: len=%d err=%v", len(afterRegrant), err)
	}

	// 5. True unshrinkable overflow collapses the heaviest machine into ONE machine-level fallback marker.
	var unshrinkable []RevokedScope
	for i := range 50 {
		dir := fmt.Sprintf("/code/%02d-%s", i, strings.Repeat("z", 340))
		root := fmt.Sprintf("/r/%02d", i)
		id := repo(root, root, root+"/.git")
		sc, _ := NewRevokedScope("box", dir, &id)
		unshrinkable = append(unshrinkable, sc)
	}
	box2ID := repo("/r/b2", "/r/b2", "/r/b2/.git")
	scBox2, _ := NewRevokedScope("box2", "/code/b2", &box2ID)
	unshrinkable = append(unshrinkable, scBox2)
	bounded := boundRevokedScopes(unshrinkable)
	rawBounded, _ := json.Marshal(bounded)
	if len(bounded) != 2 || len(rawBounded) > MaxRevokedScopesBytes {
		t.Fatalf("unshrinkable overflow should collapse box to 1 marker + keep box2: len=%d bytes=%d raw=%s", len(bounded), len(rawBounded), rawBounded)
	}
	if got := MatchRevokedScopes(bounded, "box", []string{"/code/unrelated"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/code/unrelated", "/code/unrelated", "/code/unrelated/.git"), true
	}); got != ScopeUnknown {
		t.Fatalf("unrelated repo on machine with fallback marker = %v, want ScopeUnknown", got)
	}
	if got := MatchRevokedScopes(bounded, "box2", []string{"/code/unrelated"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/code/unrelated", "/code/unrelated", "/code/unrelated/.git"), true
	}); got != ScopeNoMatch {
		t.Fatalf("unrelated repo on other machine box2 = %v, want ScopeNoMatch", got)
	}
}

func TestParentPreservesChildAliasAndRepointedAliasRegrant(t *testing.T) {
	repo := func(cwd, root, common string) proto.RepositoryIdentity {
		return proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: true, Cwd: cwd, Root: root, CommonDir: common}
	}
	appRoot := repo("/real/app", "/real/app", "/real/app/.git")
	appSub := repo("/real/app/sub", "/real/app", "/real/app/.git")
	otherRepo := repo("/real/other", "/real/other", "/real/other/.git")

	// Revoking parent /code/app must NOT drop child's distinct alias spelling /alias/app-sub.
	childAlias, _ := NewRevokedScope("box", "/alias/app-sub", &appSub)
	parentScope, _ := NewRevokedScope("box", "/code/app", &appRoot)
	both := AppendRevokedScope(AppendRevokedScope(nil, childAlias), parentScope)
	if len(both) != 2 {
		t.Fatalf("revoking parent erased distinct child alias spelling: len=%d scopes=%+v", len(both), both)
	}
	if got := MatchRevokedScopes(both, "box", []string{"/alias/app-sub"}, func(string) (proto.RepositoryIdentity, bool) {
		return otherRepo, true
	}); got != ScopeMatch {
		t.Fatalf("repointed child alias after parent revoke = %v, want ScopeMatch", got)
	}

	// Repointed alias: revoke A -> repoint to B -> explicitly re-approve B.
	// A must stay blocked (identity_only) without blocking newly approved /code/current -> B,
	// and revoking B later must NOT overwrite A's block.
	aID := repo("/real/A", "/real/A", "/real/A/.git")
	bID := repo("/real/B", "/real/B", "/real/B/.git")
	revA, _ := NewRevokedScope("box", "/code/current", &aID)
	afterGrantB := ClearRegrantedScope([]RevokedScope{revA}, "box", "/code/current", &bID)
	if len(afterGrantB) != 1 || !afterGrantB[0].identityOnly {
		t.Fatalf("regranting repointed alias should retain A as identity_only: %+v", afterGrantB)
	}
	if got := MatchRevokedScopes(afterGrantB, "box", []string{"/code/current"}, func(string) (proto.RepositoryIdentity, bool) {
		return bID, true
	}); got != ScopeNoMatch {
		t.Fatalf("newly re-approved /code/current -> B = %v, want ScopeNoMatch", got)
	}
	if got := MatchRevokedScopes(afterGrantB, "box", []string{"/wt/A"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/wt/A", "/wt/A", "/real/A/.git"), true
	}); got != ScopeMatch {
		t.Fatalf("prior target A linked worktree = %v, want ScopeMatch", got)
	}
	afterRevokeB := UpdateRevokedScopesWithSnapshots(afterGrantB, []RevokedScopeInput{NewRevokedScopeInput("box", "/code/current", &bID)}, nil, func(string, string) (proto.RepositoryIdentity, bool) {
		return bID, true
	})
	if len(afterRevokeB) != 2 {
		t.Fatalf("revoking B overwrote A: len=%d %+v", len(afterRevokeB), afterRevokeB)
	}
	if got := MatchRevokedScopes(afterRevokeB, "box", []string{"/wt/A"}, func(string) (proto.RepositoryIdentity, bool) {
		return repo("/wt/A", "/wt/A", "/real/A/.git"), true
	}); got != ScopeMatch {
		t.Fatalf("A linked worktree after B revoked = %v, want ScopeMatch", got)
	}
}

func TestIdentityOnlyRevokedScopeLabel(t *testing.T) {
	aID := proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: true, Cwd: "/real/A", Root: "/real/A", CommonDir: "/real/A/.git"}
	bID := proto.RepositoryIdentity{Version: 1, PathResolved: true, IsRepo: true, Cwd: "/real/B", Root: "/real/B", CommonDir: "/real/B/.git"}

	// Normal alias scope shows both alias and physical path.
	normal, _ := NewRevokedScope("box", "/code/app", &aID)
	if got := normal.Label(); got != "box:/code/app (/real/A)" {
		t.Fatalf("normal alias Label() = %q, want %q", got, "box:/code/app (/real/A)")
	}

	// identity_only scope from same-edit repoint shows ONLY physical path, never the re-granted alias.
	repointed := UpdateRevokedScopesWithSnapshots(nil, []RevokedScopeInput{NewRevokedScopeInput("box", "/code/app", &aID)}, [][2]string{{"box", "/code/app"}}, func(string, string) (proto.RepositoryIdentity, bool) {
		return bID, true
	})
	if len(repointed) != 1 {
		t.Fatalf("repointed len = %d, want 1", len(repointed))
	}
	if got := repointed[0].Label(); got != "box:/real/A" {
		t.Fatalf("identity_only Label() = %q, want %q", got, "box:/real/A")
	}
	// Selective removal accepts the displayed physical path as well as the original alias.
	if rem, gone := RemoveRevokedScopes(repointed, []RevokedScopeSelector{NewRevokedScopeSelector("box", "/real/A", "")}); len(rem) != 0 || len(gone) != 1 {
		t.Fatalf("RemoveRevokedScopes by displayed physical path failed: rem=%+v gone=%+v", rem, gone)
	}
	// Overflowed identity_only scope still omits the re-granted alias spelling.
	ov := repointed[0]
	ov.overflowed = true
	ov.resolvedCwd = ""
	if got := ov.Label(); strings.Contains(got, "/code/app") || !strings.HasPrefix(got, "box:repo#") {
		t.Fatalf("overflowed identity_only Label() = %q, want box:repo#<hash> without /code/app", got)
	}
}
