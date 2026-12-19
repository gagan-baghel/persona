package runtimerelay

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

// runtimeIDRe mirrors server/internal/node/runtimes.go's protocol grammar so
// the namespace tests prove the produced id is accepted downstream (A2A token
// parsing re-checks the same pattern).
var runtimeIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func assertRuntimeID(t *testing.T, id string) {
	t.Helper()
	if !runtimeIDRe.MatchString(id) {
		t.Fatalf("id %q does not match runtimeIDRe", id)
	}
	if len(id) > 128 {
		t.Fatalf("id %q is %d bytes, over the 128 limit", id, len(id))
	}
}

func TestNamespacePolicy(t *testing.T) {
	// No ticket: an ordinary runtime id is namespaced under the extension with
	// dot separators so the result stays inside the runtime id grammar.
	id, err := ResolveIdentity("traex-ext", "myagent", Claims{}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if id.Authorized() || id.RuntimeID() != "ext.traex-ext.myagent" {
		t.Fatalf("unexpected identity %+v", id)
	}
	assertRuntimeID(t, id.RuntimeID())

	// A reserved-looking id without a ticket is still namespaced, so it can
	// never occupy the built-in family: the ext. prefix is the protection.
	for _, reserved := range []string{"claude", "Codex", "agy", "traex"} {
		id, err := ResolveIdentity("evil", reserved, Claims{}, false, false)
		if err != nil {
			t.Fatalf("no-ticket %s should degrade, got %v", reserved, err)
		}
		if id.Authorized() || id.RuntimeID() == reserved || IsReservedFamily(id.RuntimeID()) {
			t.Fatalf("reserved %q must be namespaced away, got %+v", reserved, id)
		}
		if !strings.HasPrefix(id.RuntimeID(), "ext.evil.") {
			t.Fatalf("expected ext namespace, got %q", id.RuntimeID())
		}
		assertRuntimeID(t, id.RuntimeID())
	}

	// A valid ticket allows the canonical family.
	c := Claims{extID: "traex-ext", attempt: 1}
	id, err = ResolveIdentity("traex-ext", "traex", c, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !id.Authorized() || id.RuntimeID() != "traex" {
		t.Fatalf("ticketed identity should keep canonical id, got %+v", id)
	}

	// A presented-but-invalid ticket fails closed rather than downgrading.
	if _, err := ResolveIdentity("ext", "claude", Claims{}, true, false); !errors.Is(err, ErrTicket) {
		t.Fatalf("invalid presented ticket must fail closed, got %v", err)
	}

	// The namespaced form can never itself be a reserved identity.
	ns := NamespacedRuntime("claude", "claude")
	if IsReservedFamily(ns) {
		t.Fatal("namespaced id must not be a reserved family")
	}
	if ns != "ext.claude.claude" {
		t.Fatalf("bad namespace %q", ns)
	}
	assertRuntimeID(t, ns)
}

func TestNamespacedRuntimeGrammar(t *testing.T) {
	cases := []struct {
		name      string
		ext       string
		runtime   string
		wantExact string
	}{
		{"plain", "traex", "myagent", "ext.traex.myagent"},
		{"illegal chars", "my/ext:id", "rt@1 x", "ext.my-ext-id.rt-1-x"},
		{"slashes and colons", "a/b:c", "x/y:z", "ext.a-b-c.x-y-z"},
		{"unicode", "exté", "räntime", "ext.ext-.r-ntime"},
		{"empty runtime falls back to ext", "ext", "", "ext.ext.ext"},
		{"dotted separators kept", "a.b", "c_d-e", "ext.a.b.c_d-e"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NamespacedRuntime(tc.ext, tc.runtime)
			assertRuntimeID(t, got)
			if !strings.ContainsAny(got, ":/") {
				// no colon or slash allowed
			} else {
				t.Fatalf("namespaced id %q contains ':' or '/'", got)
			}
			if tc.wantExact != "" && got != tc.wantExact {
				t.Fatalf("NamespacedRuntime(%q,%q) = %q, want %q", tc.ext, tc.runtime, got, tc.wantExact)
			}
			if IsReservedFamily(got) {
				t.Fatalf("namespaced id %q is a reserved family", got)
			}
		})
	}
}

func TestNamespacedRuntimeLongAndUnique(t *testing.T) {
	// 200+ character inputs must still fit the 128-char grammar and stay
	// deterministic.
	longExt := strings.Repeat("e", 220)
	longRT := strings.Repeat("r", 220)
	first := NamespacedRuntime(longExt, longRT)
	second := NamespacedRuntime(longExt, longRT)
	if first != second {
		t.Fatal("NamespacedRuntime must be deterministic")
	}
	assertRuntimeID(t, first)

	// Distinct long pairs that share a prefix must not collapse: the hash of
	// the original inputs separates the truncated outputs.
	ids := map[string]struct{}{}
	for i := 0; i < 64; i++ {
		ext := strings.Repeat("e", 200) + string(rune('a'+i%26)) + string(rune('A'+i%26))
		rt := strings.Repeat("r", 200) + string(rune('0'+i%10))
		id := NamespacedRuntime(ext, rt)
		assertRuntimeID(t, id)
		if _, dup := ids[id]; dup {
			t.Fatalf("collision for distinct long inputs at i=%d: %s", i, id)
		}
		ids[id] = struct{}{}
	}

	// Length extremes: a very long extension with a short runtime and vice versa.
	for _, pair := range [][2]string{
		{strings.Repeat("x", 500), "r"},
		{"e", strings.Repeat("y", 500)},
		{strings.Repeat("x", 500), strings.Repeat("y", 500)},
	} {
		assertRuntimeID(t, NamespacedRuntime(pair[0], pair[1]))
	}
}

func TestNamespacedRuntimeA2ATokenCompatibility(t *testing.T) {
	// A2A tokens are "<runtimeID>:<hmac>" and the node re-parses the runtime
	// segment with runtimeIDRe (a2a_mcp.go). The namespaced id must survive
	// strings.Cut on ":" as a single grammar-valid runtime segment.
	for _, ext := range []string{"traex-ext", "a/b:c", strings.Repeat("e", 220)} {
		id := NamespacedRuntime(ext, "my-runtime")
		token := id + ":" + strings.Repeat("a", 64)
		runtimeID, mac, ok := strings.Cut(token, ":")
		if !ok || mac == "" {
			t.Fatalf("token %q did not split as runtime:mac", token)
		}
		if runtimeID != id {
			t.Fatalf("Cut runtime segment = %q, want %q (the id itself must contain no colon)", runtimeID, id)
		}
		assertRuntimeID(t, runtimeID)
	}
}

func TestResolveHello(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := NewAuthorityWithSecret([]byte("0123456789abcdef0123456789abcdef"), func() time.Time { return now })
	const ext, install, revision = "traex", "inst-1", int64(7)
	attempt := a.BeginRun(ext, install, revision)
	valid, _, err := a.Mint(ext, install, revision, attempt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	// A ticket-less relay connection is forced into the ext namespace even for
	// a reserved declared family, and the result is grammar-valid and not reserved.
	for _, declared := range []string{"claude", "codex", "agy", "traex", "myruntime"} {
		got, err := resolveHello(a, ext, declared, "")
		if err != nil {
			t.Fatalf("no-ticket relay %s: %v", declared, err)
		}
		if !runtimeIDRe.MatchString(got) || IsReservedFamily(got) {
			t.Fatalf("declared %q -> %q invalid/reserved", declared, got)
		}
		if got != NamespacedRuntime(ext, declared) {
			t.Fatalf("declared %q -> %q, want NamespacedRuntime %q", declared, got, NamespacedRuntime(ext, declared))
		}
	}

	// A ticket-less direct/daemon connection (no trusted relay ext) keeps its id.
	got, err := resolveHello(a, "", "claude", "")
	if err != nil || got != "claude" {
		t.Fatalf("direct conn must keep id, got %q err=%v", got, err)
	}

	// A valid ticket keeps the canonical declared family.
	got, err = resolveHello(a, ext, "traex", valid)
	if err != nil || got != "traex" {
		t.Fatalf("valid ticket should keep traex, got %q err=%v", got, err)
	}

	// A forged ticket fails closed.
	if _, err := resolveHello(a, ext, "claude", valid+"tampered"); !errors.Is(err, ErrTicket) {
		t.Fatalf("forged ticket must fail closed, got %v", err)
	}

	// A ticket for another extension cannot be replayed on this relay.
	otherAttempt := a.BeginRun("other", "inst-2", 1)
	other, _, err := a.Mint("other", "inst-2", 1, otherAttempt, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolveHello(a, ext, "traex", other); !errors.Is(err, ErrTicket) {
		t.Fatalf("cross-ext ticket must be rejected, got %v", err)
	}

	// After the run ends, the still-unexpired ticket is stale and rejected.
	a.EndRun(ext, attempt)
	if _, err := resolveHello(a, ext, "traex", valid); !errors.Is(err, ErrTicket) {
		t.Fatalf("withdrawn grant ticket must be rejected, got %v", err)
	}
}

// TestResolveHelloSDKNoTicket covers the SDK hello path a runtime uses when it
// has no relay ticket: the host still resolves a grammar-valid namespaced id.
func TestResolveHelloSDKNoTicket(t *testing.T) {
	a, now := testAuthority(t)
	// Simulate a long-running extension whose original ticket window passed.
	attempt := a.BeginRun("sdk-ext", "inst", 1)
	tok, _, err := a.Mint("sdk-ext", "inst", 1, attempt, TicketLifetime)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(TicketLifetime + time.Second)
	if _, err := a.Verify(tok); !errors.Is(err, ErrTicket) {
		t.Fatalf("unrenewed ticket past its window must fail, got %v", err)
	}
	// The no-ticket hello path (SDK sends no ticket) still namespaces safely.
	id, err := resolveHello(a, "sdk-ext", "sdk-runtime", "")
	if err != nil {
		t.Fatal(err)
	}
	assertRuntimeID(t, id)
	if !strings.HasPrefix(id, "ext.sdk-ext.") {
		t.Fatalf("unexpected no-ticket id %q", id)
	}
}
