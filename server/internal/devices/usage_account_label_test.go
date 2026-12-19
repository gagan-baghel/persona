package devices

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestUsagePollGatewayEmailWithPlan(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"accounts":[{"id":"seat","provider":"codex","name":"seat@example.com","plan":"prolite",
			"windows":[{"label":"5h","used_percent":22}]}]}`)
	}))
	defer gate.Close()
	var gateway usageGateways
	gateway.init(UsageConfig{Sources: []UsageSourceConfig{{ID: "pool", Name: "Gateway", Type: "generic", URL: gate.URL, Key: "k"}}}, func() {}, t.Logf)
	gateway.pollDue(t.Context(), now)

	manager := usageWindowsHub{gateways: gateway.accounts}
	got := manager.poll(t.Context(), nil, now)
	if len(got) != 1 {
		t.Fatalf("want one gateway account, got %+v", got)
	}
	row := got[0]
	if row.Name != "Codex Prolite" || row.Plan != "prolite" || row.AccountLabel != "seat@example.com" {
		t.Errorf("want a product and plan title with an email label, got %+v", row)
	}
	if row.ID != usageRowID("codex", "codex|source|pool:seat") || row.CodexAccountKey != "" {
		t.Errorf("gateway identity changed: %+v", row)
	}
}

func TestMergeUsageAccountsGatewayEmailTitle(t *testing.T) {
	const email = "seat@example.com"
	now := time.Unix(1_800_000_000, 0).UTC()
	reset := now.Add(time.Hour)
	local := proto.UsageAccount{
		Provider: "codex", Name: "Codex Prolite", Plan: "prolite", Local: true, Origin: "computer/0",
		CodexAccountKey: "verified-key", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 28, reset)},
	}
	for _, tc := range []struct {
		name, gatewayName, gatewayPlan, gatewayLabel string
		mergeLocal, pass                             bool
		wantTitle, wantPlan, wantLabel               string
	}{
		{"same verified key", email, "prolite", "", true, false, "Codex Prolite", "prolite", email},
		{"verified local plan fallback", email, "", "", true, false, "Codex Prolite", "prolite", email},
		{"extension only", email, "Codex Prolite", "", false, true, "Codex Prolite", "Codex Prolite", email},
		{"extension merges with local sample", email, "prolite", "", true, true, "Codex Prolite", "prolite", email},
		{"extension uses local plan", email, "", "", true, true, "Codex Prolite", "prolite", email},
		{"alias wins over local title", "Team-A", "", "", true, false, "Team-A", "prolite", ""},
		{"extension alias remains a title", "#alpha", "prolite", "", true, true, "#alpha", "prolite", ""},
		{"alias may contain at sign", "Team@HQ", "prolite", "", false, false, "Team@HQ", "prolite", ""},
		{"no plan keeps readable title", email, "", "", false, false, email, "", ""},
		{"explicit secondary label", email, "prolite", "Work seat", false, false, "Codex Prolite", "prolite", "Work seat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := proto.UsageAccount{
				Provider: "codex", Name: tc.gatewayName, Plan: tc.gatewayPlan, AccountLabel: tc.gatewayLabel,
				Pass: tc.pass, Sources: []string{"Gateway"}, Origin: "pool#0",
				SampledAt: now.Add(-time.Minute), Windows: []proto.UsageWindow{uw("5h", 300, 22, reset)},
			}
			wantID, wantKey := usageRowID("codex", "codex|source|pool#0"), ""
			if tc.pass {
				wantID = usageRowID("codex", "extension|pool#0")
			} else if tc.mergeLocal {
				gateway.CodexAccountKey = local.CodexAccountKey
				wantKey = local.CodexAccountKey
				wantID = usageRowID("codex", "codex|account|"+wantKey)
			}
			in := []proto.UsageAccount{gateway}
			wantPercent := 22.0
			if tc.mergeLocal {
				in = append(in, local)
				wantPercent = 28
			}
			got := mergeUsageAccounts(in, now)
			if len(got) != 1 {
				t.Fatalf("want one account, got %+v", got)
			}
			row := got[0]
			if row.Name != tc.wantTitle || row.Plan != tc.wantPlan || row.AccountLabel != tc.wantLabel {
				t.Errorf("want title %q, plan %q and label %q, got %+v", tc.wantTitle, tc.wantPlan, tc.wantLabel, row)
			}
			if row.ID != wantID || row.CodexAccountKey != wantKey || row.Local != tc.mergeLocal ||
				len(row.Windows) != 1 || row.Windows[0].UsedPercent != wantPercent {
				t.Errorf("account identity, source or newest reading changed: %+v", row)
			}
		})
	}
}

func TestMergeUsageAccountsGatewayProviderTitles(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	for _, tc := range []struct {
		provider, plan, title string
	}{
		{"agy", "Google AI Ultra", "Google AI Ultra"},
		{"claude", "claude_max_20x", "Claude Max 20x"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			got := mergeUsageAccounts([]proto.UsageAccount{{
				Provider: tc.provider, Name: "seat@example.com", Plan: tc.plan, Sources: []string{"Gateway"},
				Origin: "pool#0", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 22, now.Add(time.Hour))},
			}}, now)
			if len(got) != 1 || got[0].Name != tc.title || got[0].Plan != tc.plan || got[0].AccountLabel != "seat@example.com" {
				t.Fatalf("want title %q, plan %q and a separate email label, got %+v", tc.title, tc.plan, got)
			}
		})
	}
}

func TestUsageAccountLabelsSurviveMergeWithoutChangingCodexIdentity(t *testing.T) {
	now := time.Now()
	a := proto.UsageAccount{Provider: "codex", Name: "Codex Prolite", Plan: "prolite", AccountLabel: "seat@example.com", Local: true, CodexAccountKey: "account-a", Origin: "m1/source/a", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 25, now.Add(time.Hour))}}
	older := a
	older.Origin = "m2/source/a"
	older.SampledAt = now.Add(-time.Minute)
	older.AccountLabel = ""
	other := a
	other.CodexAccountKey = "account-b"
	other.Origin = "m3/source/b"
	got := mergeUsageAccounts([]proto.UsageAccount{older, a, other}, now)
	if len(got) != 2 {
		t.Fatalf("display labels merged distinct account keys: %+v", got)
	}
	for _, row := range got {
		if row.AccountLabel != "seat@example.com" {
			t.Fatalf("label dropped: %+v", row)
		}
	}
}

func TestAntigravityTitlesDoNotReplaceAccountIdentity(t *testing.T) {
	now := time.Now()
	modern := proto.UsageAccount{Provider: "agy", Name: "Google AI Ultra", Plan: "Google AI Ultra", AccountLabel: "a@example.com", Local: true, Origin: "m1/0", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 25, now.Add(time.Hour))}}
	legacy := modern
	legacy.Name = modern.AccountLabel
	legacy.AccountLabel = ""
	legacy.Origin = "m2/0"
	legacy.SampledAt = now.Add(-time.Minute)
	other := modern
	other.AccountLabel = "b@example.com"
	other.Origin = "m3/0"
	if !sameAntigravityAccountIdentity(modern, legacy) || sameAntigravityAccountIdentity(modern, other) {
		t.Fatal("legacy account identity changed")
	}
	unknown := modern
	unknown.AccountLabel = ""
	if antigravityAccountIdentity(unknown) != "" {
		t.Fatal("plan title became an account identity")
	}
	got := mergeUsageAccounts([]proto.UsageAccount{legacy, modern, other}, now)
	if len(got) != 2 {
		t.Fatalf("unexpected account count: %+v", got)
	}
	for _, row := range got {
		if row.AccountLabel == "" {
			t.Fatalf("label lost: %+v", row)
		}
	}
}

func TestUsageAccountLabelFallsBackToNewestLabeledMember(t *testing.T) {
	now := time.Now()
	newest := proto.UsageAccount{Provider: "codex", Name: "Codex Prolite", Plan: "prolite", Local: true, CodexAccountKey: "account-a", Origin: "m1/source/a", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 25, now.Add(time.Hour))}}
	older := newest
	older.AccountLabel, older.Origin, older.SampledAt = "current@example.com", "m2/source/a", now.Add(-time.Minute)
	older.Windows = []proto.UsageWindow{uw("5h", 300, 60, now.Add(time.Hour))}
	oldest := older
	oldest.AccountLabel, oldest.Origin, oldest.SampledAt = "old@example.com", "m3/source/a", now.Add(-2*time.Minute)
	oldest.Windows = []proto.UsageWindow{uw("5h", 300, 80, now.Add(time.Hour))}
	other := newest
	other.CodexAccountKey, other.Origin = "account-b", "m4/source/b"
	for _, members := range [][]proto.UsageAccount{{oldest, newest, other, older}, {older, other, oldest, newest}} {
		got := mergeUsageAccounts(members, now)
		if len(got) != 2 {
			t.Fatalf("expected two distinct accounts, got %+v", got)
		}
		for _, row := range got {
			want := ""
			if row.CodexAccountKey == "account-a" {
				want = "current@example.com"
			}
			if row.AccountLabel != want {
				t.Fatalf("label = %q, want %q for %s", row.AccountLabel, want, row.CodexAccountKey)
			}
			if !row.SampledAt.Equal(now) || row.Windows[0].UsedPercent != 25 {
				t.Fatalf("label fallback changed newest quota: %+v", row)
			}
		}
	}
}

func TestUsageAccountDetailsClaudeTitleDoesNotRepeatProduct(t *testing.T) {
	for _, tc := range []struct{ plan, want string }{
		{"max", "Claude Max"}, {"Claude Max", "Claude Max"}, {"cLaUdE Pro", "Claude Pro"},
		{"  CLAUDE   Max 20x ", "Claude Max 20x"}, {"Claude", "Claude"}, {"", "Claude"},
	} {
		t.Run(tc.plan, func(t *testing.T) {
			a := proto.UsageAccount{Provider: "claude", Name: "Claude", Details: &proto.UsageAccountDetails{Email: "seat@example.com", Plan: tc.plan}}
			got := usageAccountDetails([]proto.UsageAccount{a})[0]
			if got.Name != tc.want || got.Plan != tc.plan || got.AccountLabel != "seat@example.com" {
				t.Fatalf("unexpected details: %+v", got)
			}
			if a.Name != "Claude" || a.AccountLabel != "" {
				t.Fatal("details projection mutated the source")
			}
		})
	}
}

func TestUsageAccountLabelFallbackDoesNotOverrideClaudeDetails(t *testing.T) {
	now := time.Now()
	newest := proto.UsageAccount{Provider: "claude", Name: "Claude", Local: true, Origin: "m1/0", SampledAt: now, Details: &proto.UsageAccountDetails{Email: "seat@example.com", Plan: "max"}, Windows: []proto.UsageWindow{uw("5h", 300, 25, now.Add(time.Hour))}}
	older := newest
	older.Origin, older.SampledAt, older.AccountLabel = "m2/0", now.Add(-time.Minute), "unrelated@example.com"
	got := mergeUsageAccounts([]proto.UsageAccount{older, newest}, now)
	if len(got) != 1 || got[0].AccountLabel != "" {
		t.Fatalf("private Claude details inherited a public label: %+v", got)
	}
	details := usageAccountDetails(got)
	if details[0].AccountLabel != "seat@example.com" {
		t.Fatalf("private label lost: %+v", details)
	}
}
