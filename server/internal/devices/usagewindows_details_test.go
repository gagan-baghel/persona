package devices

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// docs/server/usage-windows.md "Account details": one email is one account on every computer, also after its windows
// rolled over; two emails are never one; a collector that could not name its account keeps a row of its own.
func TestMergeUsageAccountsGroupsByCollectorEmail(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	h5, later5 := now.Add(2*time.Hour), now.Add(4*time.Hour)
	seat := func(email, plan string, used float64, resets time.Time, ago time.Duration) proto.UsageAccount {
		a := proto.UsageAccount{Provider: "claude", Name: "Claude", SampledAt: now.Add(-ago), Windows: []proto.UsageWindow{uw("5h", 300, used, resets)}}
		if email != "" || plan != "" {
			a.Details = &proto.UsageAccountDetails{Email: email, Plan: plan}
		}
		return a
	}
	got := mergeUsageAccounts([]proto.UsageAccount{
		seat("Seat@example.com", "max", 10, h5, time.Hour), // read on one computer before the window rolled over
		seat("seat@example.com", "max", 40, later5, time.Minute),
		seat("other@example.com", "pro", 20, later5, time.Minute), // another account, the same reset second
		seat("", "pro", 30, later5, time.Minute),                  // named no account
		seat("", "", 50, later5, 2*time.Minute),                   // an ordinary drop on a second two seats share: neither
	}, now)
	if len(got) != 4 {
		t.Fatalf("want 4 accounts, got %+v", got)
	}
	byUsed := map[float64]proto.UsageAccount{}
	for _, a := range got {
		byUsed[a.Windows[0].UsedPercent] = a
		if named := a.Windows[0].UsedPercent != 50; a.HasAccountDetails != named || (a.Details != nil) != named {
			t.Errorf("details: %+v", a)
		}
	}
	if a, ok := byUsed[40]; !ok || usageDetailsEmail(a) != "seat@example.com" || !a.SampledAt.Equal(now.Add(-time.Minute)) {
		t.Errorf("the named seat is one account with its newest sample: %+v", got)
	}
	if a, ok := byUsed[30]; !ok || a.Details.Email != "" || a.Details.Plan != "pro" {
		t.Errorf("the unnamed collector keeps its own row: %+v", got)
	}
	_, seatMerged := byUsed[40]
	_, otherMerged := byUsed[20]
	if !seatMerged || !otherMerged {
		t.Errorf("two emails stay two accounts: %+v", got)
	}

	shown := usageAccountDetails(got)
	for i, a := range shown {
		if a.Details == nil {
			if a.Name != got[i].Name || a.Plan != got[i].Plan {
				t.Errorf("an unnamed account changed in the projection: %+v", a)
			}
			continue
		}
		if a.Details.Email != "" && (a.AccountLabel != a.Details.Email || a.Plan != a.Details.Plan) {
			t.Errorf("details projection: %+v", a)
		}
		if got[i].AccountLabel == a.AccountLabel && a.Details.Email != "" {
			t.Errorf("the projection changed the merged list: %+v", got[i])
		}
	}
}

// usageMac is a machine whose node answers usage.windows with kept and usage.windows.refresh with fresh (nil: a node
// from before the method, which answers "unknown method"), and says which it was asked.
func usageMac(t *testing.T, d *Devices, id string, kept proto.UsageSnapshot, fresh *proto.UsageSnapshot) func() []string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h2nR, h2nW := io.Pipe()
	n2hR, n2hW := io.Pipe()
	hubSide, nodeSide := rpc.New("h", h2nW), rpc.New("n", n2hW)
	var mu sync.Mutex
	var asked []string
	nodeSide.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		mu.Lock()
		asked = append(asked, method)
		mu.Unlock()
		switch {
		case method == "usage.windows":
			return kept, nil
		case method == "usage.windows.refresh" && fresh != nil:
			return *fresh, nil
		case method == "node.configure":
			return map[string]any{}, nil
		}
		return nil, &rpc.Error{Message: "unknown method " + method}
	}
	go func() { _ = hubSide.Serve(ctx, n2hR) }()
	go func() { _ = nodeSide.Serve(ctx, h2nR) }()
	t.Cleanup(func() { cancel(); _ = h2nW.Close(); _ = n2hW.Close() })
	m := newMachine(d, MachineConfig{ID: id, Name: id})
	m.peer, m.online, m.info = hubSide, true, proto.NodeInfo{OS: "linux"}
	d.addEntry(m)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

func usageAnswerAccounts(t *testing.T, body map[string]any, field string) []map[string]any {
	t.Helper()
	list, ok := body[field].([]any)
	if !ok {
		t.Fatalf("%s: %v", field, body)
	}
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, a.(map[string]any))
	}
	return out
}

func accountOf(t *testing.T, accounts []map[string]any, provider string) map[string]any {
	t.Helper()
	for _, a := range accounts {
		if a["provider"] == provider {
			return a
		}
	}
	t.Fatalf("no %s account in %v", provider, accounts)
	return nil
}

func firstUsed(a map[string]any) float64 {
	return a["windows"].([]any)[0].(map[string]any)["used_percent"].(float64)
}

func TestUsageDetailsAndRefreshRoutes(t *testing.T) {
	d, c := usageTestDevices(t, "")
	now := time.Now().UTC().Truncate(time.Second)
	claude := func(used float64) proto.UsageSnapshot {
		return proto.UsageSnapshot{Enabled: true, CollectedAt: now, Accounts: []proto.UsageNodeAccount{{
			UsageAccount: proto.UsageAccount{Provider: "claude", Name: "Claude", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, used, now.Add(2*time.Hour))}},
			Details:      &proto.UsageAccountDetails{Email: "seat@example.com", Plan: "max"},
		}}}
	}
	codex := proto.UsageSnapshot{Enabled: true, CollectedAt: now, Accounts: []proto.UsageNodeAccount{{
		UsageAccount: proto.UsageAccount{Provider: "codex", Name: "Codex Pro", Plan: "pro", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 30, now.Add(3*time.Hour))}},
	}}}
	fresh := claude(60)
	askedNew := usageMac(t, d, "new", claude(10), &fresh)
	askedOld := usageMac(t, d, "old", codex, nil)

	// The shared answer says only that there are details.
	code, body, w := c.do("GET", "/api/v1/usage/windows", "")
	if code != http.StatusOK || strings.Contains(w.Body.String(), "@") || strings.Contains(w.Body.String(), "persona_account") {
		t.Fatalf("shared answer: %d %s", code, w.Body.String())
	}
	if a := accountOf(t, usageAnswerAccounts(t, body, "accounts"), "claude"); a["name"] != "Claude" || a["has_account_details"] != true {
		t.Fatalf("shared claude account: %v", a)
	}
	if body["can_refresh"] != true {
		t.Fatalf("the answer does not announce Refresh now: %v", body)
	}

	code, body, w = c.do("GET", "/api/v1/usage/windows/details", "")
	if code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("details: %d %q", code, w.Header().Get("Cache-Control"))
	}
	if a := accountOf(t, usageAnswerAccounts(t, body, "accounts"), "claude"); a["account_label"] != "seat@example.com" || a["name"] != "Claude Max" || a["plan"] != "max" {
		t.Fatalf("details claude account: %v", a)
	}

	code, body, w = c.do("POST", "/api/v1/usage/windows/refresh", "")
	if code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("refresh: %d %v", code, body)
	}
	shared := usageAnswerAccounts(t, body, "accounts")
	if a := accountOf(t, shared, "claude"); a["name"] != "Claude" || firstUsed(a) != 60 {
		t.Fatalf("refreshed shared claude account: %v", a)
	}
	if a := accountOf(t, shared, "codex"); firstUsed(a) != 30 {
		t.Fatalf("the older node's kept answer: %v", a)
	}
	if a := accountOf(t, usageAnswerAccounts(t, body, "details"), "claude"); a["account_label"] != "seat@example.com" || a["name"] != "Claude Max" || firstUsed(a) != 60 {
		t.Fatalf("refreshed details: %v", a)
	}
	if got := askedNew(); !slices.Equal(got, []string{"usage.windows", "usage.windows.refresh"}) {
		t.Errorf("new node asked %v", got)
	}
	if got := askedOld(); !slices.Equal(got, []string{"usage.windows", "usage.windows.refresh", "usage.windows"}) {
		t.Errorf("old node asked %v", got)
	}
	// The ordinary route answers the refreshed accounts too.
	if _, body, _ = c.do("GET", "/api/v1/usage/windows", ""); firstUsed(accountOf(t, usageAnswerAccounts(t, body, "accounts"), "claude")) != 60 {
		t.Errorf("the refresh did not replace the kept answer: %v", body)
	}
}

func TestUsageRefreshWithoutAnyComputerFails(t *testing.T) {
	_, c := usageTestDevices(t, "")
	if code, body, _ := c.do("POST", "/api/v1/usage/windows/refresh", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d %v", code, body)
	}
}

func namedClaude(email string, used float64, sampled time.Time, windows ...proto.UsageWindow) proto.UsageAccount {
	a := proto.UsageAccount{Provider: "claude", Name: "Claude", SampledAt: sampled, Local: true, Windows: windows}
	if email != "" {
		a.Details = &proto.UsageAccountDetails{Email: email}
	}
	a.Windows[0].UsedPercent = used
	return a
}

// Two named seats whose windows reset in the same second (Claude's resets are on the hour) keep their own rows and IDs
// in any order and however full they are, and an unnamed reading of that second is neither of them: it groups only
// with other unnamed readings.
func TestMergeUsageAccountsLeavesAnAmbiguousUnnamedSampleAlone(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	h5, d7 := now.Add(2*time.Hour), now.Add(3*24*time.Hour)
	a := namedClaude("a@example.com", 10, now.Add(-time.Minute), uw("5h", 300, 0, h5), uw("7d", 10080, 20, d7))
	b := namedClaude("b@example.com", 70, now.Add(-time.Minute), uw("5h", 300, 0, h5), uw("7d", 10080, 30, d7))
	cli := namedClaude("", 40, now, uw("5h", 300, 0, h5))
	cli2 := namedClaude("", 41, now.Add(-30*time.Second), uw("5h", 300, 0, h5))
	ids := map[string]string{}
	for _, in := range [][]proto.UsageAccount{{a, b, cli, cli2}, {cli, b, cli2, a}, {cli2, cli, a, b}} {
		got := mergeUsageAccounts(in, now)
		if len(got) != 3 {
			t.Fatalf("want a, b and one unnamed row, got %+v", got)
		}
		for _, acct := range got {
			email := usageDetailsEmail(acct)
			switch {
			case email == "a@example.com" && acct.Windows[0].UsedPercent != 10, email == "b@example.com" && acct.Windows[0].UsedPercent != 70:
				t.Fatalf("an unnamed reading was taken for %s: %+v", email, acct)
			case email == "" && acct.Windows[0].UsedPercent != 40:
				t.Fatalf("the two unnamed readings are one row, the newer first: %+v", acct)
			}
			if prev, ok := ids[email]; ok && prev != acct.ID {
				t.Fatalf("%q changed its ID with the input order: %s -> %s", email, prev, acct.ID)
			}
			ids[email] = acct.ID
		}
	}
	if ids["a@example.com"] == ids["b@example.com"] {
		t.Fatalf("named IDs: %v", ids)
	}
	// The numbers of a shared ID follow the seats, not how full they are.
	b.Windows[0].UsedPercent = 5
	for _, acct := range mergeUsageAccounts([]proto.UsageAccount{a, b}, now) {
		if acct.ID != ids[usageDetailsEmail(acct)] {
			t.Fatalf("%s moved from %s to %s", usageDetailsEmail(acct), ids[usageDetailsEmail(acct)], acct.ID)
		}
	}
	// With only one named seat on that second, the unnamed reading is that seat.
	if got := mergeUsageAccounts([]proto.UsageAccount{a, cli}, now); len(got) != 1 || got[0].Windows[0].UsedPercent != 40 || usageDetailsEmail(got[0]) != "a@example.com" {
		t.Fatalf("unambiguous: %+v", got)
	}
}

// An unnamed reading that matches seat A on a second of its own but also has a second A and B share does not reach A,
// nor does another unnamed reading through it.
func TestMergeUsageAccountsKeepsAmbiguousReadingsFromNamedSeatsTransitively(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	h5, d7, other7 := now.Add(2*time.Hour), now.Add(3*24*time.Hour), now.Add(5*24*time.Hour)
	a := namedClaude("a@example.com", 10, now.Add(-time.Minute), uw("5h", 300, 0, h5), uw("7d", 10080, 20, d7))
	b := namedClaude("b@example.com", 70, now.Add(-time.Minute), uw("5h", 300, 0, h5), uw("7d", 10080, 30, other7))
	x := namedClaude("", 11, now.Add(-30*time.Second), uw("5h", 300, 0, h5), uw("7d", 10080, 21, d7))
	y := namedClaude("", 90, now, uw("5h", 300, 0, h5))
	for _, in := range [][]proto.UsageAccount{{a, b, x, y}, {y, x, b, a}} {
		got := mergeUsageAccounts(in, now)
		if len(got) != 3 {
			t.Fatalf("want a, b and one unnamed row, got %+v", got)
		}
		for _, acct := range got {
			if email := usageDetailsEmail(acct); email != "" && len(acct.Windows) > 0 && acct.Windows[0].UsedPercent == 90 {
				t.Fatalf("an unnamed reading reached %s: %+v", email, acct)
			}
		}
	}
}

// Two seats a collector named are never folded into one usage extension row, though both match its windows.
func TestMergeUsageAccountsKeepsNamedSeatsOutOfOneExtensionRow(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	five, week := now.Add(2*time.Hour), now.Add(3*24*time.Hour)
	ext := proto.UsageAccount{Provider: "claude", Name: "Pool seat", Pass: true, Origin: "ext-src#0", Sources: []string{"Extension"},
		SampledAt: now.Add(-4 * time.Minute), Windows: []proto.UsageWindow{uw("5h", 300, 25, five), uw("7d", 10080, 40, week)}}
	local := func(email, machine string) proto.UsageAccount {
		a := namedClaude(email, 28, now.Add(-time.Minute), uw("5h", 300, 0, five), uw("7d", 10080, 42, week))
		a.Origin, a.Machines = machine+"/0", []string{machine}
		return a
	}
	got := mergeUsageAccounts([]proto.UsageAccount{ext, local("a@example.com", "m1"), local("b@example.com", "m2")}, now)
	if len(got) != 3 {
		t.Fatalf("want the extension row and both seats, got %+v", got)
	}
	// An unnamed reading kept apart from the named seats (a reset second both share) does not reach a seat through the
	// extension row it also matches.
	h5Only := namedClaude("", 95, now, uw("5h", 300, 0, five))
	h5Only.Origin, h5Only.Machines = "m3/0", []string{"m3"}
	other := local("b@example.com", "m2")
	other.Windows[1].ResetsAt = ptrTime(week.Add(48 * time.Hour))
	for _, acct := range mergeUsageAccounts([]proto.UsageAccount{ext, local("a@example.com", "m1"), other, h5Only}, now) {
		if usageDetailsEmail(acct) != "" && acct.Windows[0].UsedPercent == 95 {
			t.Fatalf("an unnamed reading reached %s through the extension row: %+v", usageDetailsEmail(acct), acct)
		}
	}
	// One named seat alone still joins the extension row, as any local sample does.
	if got := mergeUsageAccounts([]proto.UsageAccount{ext, local("a@example.com", "m1")}, now); len(got) != 1 || !got[0].Pass || !got[0].Local ||
		!got[0].HasAccountDetails || usageDetailsEmail(got[0]) != "a@example.com" {
		t.Fatalf("one seat: %+v", got)
	}
}

// A second press joins the Refresh now in flight (each computer is asked once), and an ordinary read that has an
// answer does not wait for it.
func TestUsageRefreshNowJoinsAPressInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().Truncate(time.Second)
		release := make(chan struct{})
		var asked atomic.Int32
		src := usageSource{id: "m1", online: true, ask: func(context.Context) (proto.UsageSnapshot, error) {
			asked.Add(1)
			<-release
			return proto.UsageSnapshot{Enabled: true, Accounts: []proto.UsageNodeAccount{{UsageAccount: proto.UsageAccount{
				Provider: "claude", Name: "Claude", SampledAt: now, Windows: []proto.UsageWindow{uw("5h", 300, 50, now.Add(time.Hour))}}}}}, nil
		}}
		var u usageWindowsHub
		u.merged, u.at = []proto.UsageAccount{{Provider: "codex", Name: "kept"}}, now.Add(-time.Hour)
		type result struct {
			accounts []proto.UsageAccount
			err      error
		}
		results := make(chan result, 2)
		press := func() {
			a, err := u.refreshNow(context.Background(), []usageSource{src})
			results <- result{a, err}
		}
		go press()
		synctest.Wait() // the first press's round is asking the computer
		go press()
		synctest.Wait() // the second press waits for that round
		if got := u.read(context.Background(), []usageSource{src}, now.Add(time.Minute)); len(got) != 1 || got[0].Name != "kept" {
			t.Fatalf("a read during Refresh now: %+v", got)
		}
		close(release)
		for range 2 {
			r := <-results
			if r.err != nil || len(r.accounts) != 1 || r.accounts[0].Windows[0].UsedPercent != 50 {
				t.Fatalf("press: %+v %v", r.accounts, r.err)
			}
		}
		if asked.Load() != 1 {
			t.Fatalf("the computer was asked %d times", asked.Load())
		}
	})
}

func TestMergeUsageAccountsDoesNotLeakUnnamedPlanOntoNamedSeat(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	five, week := now.Add(2*time.Hour), now.Add(3*24*time.Hour)

	namedSeat := func(email, plan string, at time.Time, used float64) proto.UsageAccount {
		a := proto.UsageAccount{
			Provider: "claude", Name: "Claude", Local: true, Origin: "m1/0", Machines: []string{"m1"}, SampledAt: at,
			Windows: []proto.UsageWindow{uw("5h", 300, used, five), uw("7d", 10080, used, week)},
			Details: &proto.UsageAccountDetails{Email: email, Plan: plan},
		}
		return a
	}
	unnamedCLI := func(at time.Time, used float64) proto.UsageAccount {
		return proto.UsageAccount{
			Provider: "claude", Name: "Claude Max 20x", Plan: "max 20x", Local: true, Origin: "m2/0", Machines: []string{"m2"}, SampledAt: at,
			Windows: []proto.UsageWindow{uw("5h", 300, used, five), uw("7d", 10080, used, week)},
		}
	}

	// 1. Newer unnamed CLI merged with older named drop (Details.Plan == ""): never leak "max 20x".
	gotNewerCLI := mergeUsageAccounts([]proto.UsageAccount{
		namedSeat("other@example.com", "", now.Add(-10*time.Minute), 12),
		unnamedCLI(now.Add(-time.Minute), 26),
	}, now)
	if len(gotNewerCLI) != 1 || gotNewerCLI[0].Plan != "" || gotNewerCLI[0].Name != "Claude" {
		t.Fatalf("newer unnamed CLI leaked plan onto named seat: %+v", gotNewerCLI)
	}
	if det := usageAccountDetails(gotNewerCLI); det[0].AccountLabel != "other@example.com" || det[0].Plan != "" {
		t.Fatalf("details view leaked plan with newer unnamed CLI: %+v", det)
	}

	// 2. Older unnamed CLI merged with newer named drop (Details.Plan == ""): never fill "max 20x".
	gotOlderCLI := mergeUsageAccounts([]proto.UsageAccount{
		namedSeat("other@example.com", "", now.Add(-time.Minute), 12),
		unnamedCLI(now.Add(-10*time.Minute), 26),
	}, now)
	if len(gotOlderCLI) != 1 || gotOlderCLI[0].Plan != "" || gotOlderCLI[0].Name != "Claude" {
		t.Fatalf("older unnamed CLI leaked plan onto named seat: %+v", gotOlderCLI)
	}
	if det := usageAccountDetails(gotOlderCLI); det[0].AccountLabel != "other@example.com" || det[0].Plan != "" {
		t.Fatalf("details view leaked plan with older unnamed CLI: %+v", det)
	}

	// 3. Named drop with explicit Details.Plan == "pro" + newer unnamed CLI ("max 20x"): Details.Plan wins in details.
	gotExplicitPlan := mergeUsageAccounts([]proto.UsageAccount{
		namedSeat("other@example.com", "pro", now.Add(-10*time.Minute), 12),
		unnamedCLI(now.Add(-time.Minute), 26),
	}, now)
	if len(gotExplicitPlan) != 1 || gotExplicitPlan[0].Plan != "" || gotExplicitPlan[0].Name != "Claude" {
		t.Fatalf("shared view leaked unnamed plan over named seat: %+v", gotExplicitPlan)
	}
	if det := usageAccountDetails(gotExplicitPlan); det[0].AccountLabel != "other@example.com" || det[0].Plan != "pro" {
		t.Fatalf("details view lost explicit Details.Plan: %+v", det)
	}

	// 4. Unnamed status drop + unnamed CLI still adopts "max 20x" normally.
	unnamedDrop := proto.UsageAccount{
		Provider: "claude", Name: "Claude", Local: true, Origin: "m1/0", Machines: []string{"m1"}, SampledAt: now.Add(-time.Minute),
		Windows: []proto.UsageWindow{uw("5h", 300, 12, five), uw("7d", 10080, 12, week)},
	}
	gotUnnamed := mergeUsageAccounts([]proto.UsageAccount{unnamedDrop, unnamedCLI(now.Add(-5*time.Minute), 26)}, now)
	if len(gotUnnamed) != 1 || gotUnnamed[0].Plan != "max 20x" || gotUnnamed[0].Name != "Claude Max 20x" {
		t.Fatalf("unnamed group failed to adopt unnamed CLI plan: %+v", gotUnnamed)
	}

	// 5. Legacy/contaminated named sample (older node or restored windows.json with top-level Plan="max 20x"
	//    and Details.Plan==""): hub must ignore heuristic top-level Plan both standalone and merged, and
	//    usageAccountDetails must never fall back to it.
	contaminated := namedSeat("other@example.com", "", now.Add(-5*time.Minute), 18)
	contaminated.Name, contaminated.Plan = "Claude Max 20x", "max 20x"
	for name, samples := range map[string][]proto.UsageAccount{
		"standalone":     {contaminated},
		"with newer CLI": {contaminated, unnamedCLI(now.Add(-time.Minute), 26)},
		"with older CLI": {contaminated, unnamedCLI(now.Add(-10*time.Minute), 26)},
	} {
		merged := mergeUsageAccounts(samples, now)
		if len(merged) != 1 || merged[0].Plan != "" || merged[0].Name != "Claude" {
			t.Fatalf("%s: contaminated named seat kept heuristic plan: %+v", name, merged)
		}
		if det := usageAccountDetails(merged); det[0].AccountLabel != "other@example.com" || det[0].Plan != "" {
			t.Fatalf("%s: details view leaked contaminated plan: %+v", name, det)
		}
	}
	if direct := usageAccountDetails([]proto.UsageAccount{contaminated}); direct[0].AccountLabel != "other@example.com" || direct[0].Plan != "" {
		t.Fatalf("direct usageAccountDetails leaked contaminated top-level plan: %+v", direct)
	}

	// 6. Gateway/extension row with a folded named seat keeps the gateway's own Plan when Details.Plan == "".
	gw := proto.UsageAccount{
		Provider: "claude", Name: "Pool seat", Plan: "max", Sources: []string{"Extension"}, Origin: "ext#0",
		SampledAt: now.Add(-2 * time.Minute), Windows: []proto.UsageWindow{uw("5h", 300, 25, five), uw("7d", 10080, 40, week)},
	}
	mergedGW := mergeUsageAccounts([]proto.UsageAccount{gw, namedSeat("a@example.com", "", now.Add(-time.Minute), 28)}, now)
	if len(mergedGW) != 1 || mergedGW[0].Plan != "max" {
		t.Fatalf("gateway row lost its own plan: %+v", mergedGW)
	}
	if det := usageAccountDetails(mergedGW); det[0].AccountLabel != "a@example.com" || det[0].Plan != "max" {
		t.Fatalf("gateway details projection lost gateway plan: %+v", det)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
