package agenthighlights_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/agenthighlights"
	"github.com/nwverse/persona/server/internal/assistant/agenthighlights/agenthighlightstest"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
)

var baseNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
var noDelegation agenthighlights.Delegation

type candSpec struct {
	machine    string
	session    string
	slot       int
	role       agenthighlights.Role
	archive    agenthighlights.Archive
	lineage    agenthighlights.Lineage
	vis        agenthighlights.Visibility
	activity   agenthighlights.Activity
	needsYou   agenthighlights.NeedsYou
	rank       int
	muting     agenthighlights.Muting
	pin        agenthighlights.Pin
	quiet      agenthighlights.Quiet
	woke       agenthighlights.Woke
	ema        float64
	todo       agenthighlights.Todo
	direction  agenthighlights.Direction
	delegation agenthighlights.Delegation
	updated    time.Time
	opened     time.Time
	userMsg    time.Time
	seen       time.Time
}

func (s candSpec) build(t *testing.T) agenthighlights.Candidate {
	t.Helper()
	var (
		noRole      agenthighlights.Role
		noArchive   agenthighlights.Archive
		noLineage   agenthighlights.Lineage
		noVis       agenthighlights.Visibility
		noActivity  agenthighlights.Activity
		noNeedsYou  agenthighlights.NeedsYou
		noMuting    agenthighlights.Muting
		noPin       agenthighlights.Pin
		noQuiet     agenthighlights.Quiet
		noWoke      agenthighlights.Woke
		noTodo      agenthighlights.Todo
		noDirection agenthighlights.Direction
	)
	machine := s.machine
	if machine == "" {
		machine = "m1"
	}
	role := s.role
	if role == noRole {
		role = agenthighlights.RoleAgent()
	}
	archive := s.archive
	if archive == noArchive {
		archive = agenthighlights.ArchiveActive()
	}
	lineage := s.lineage
	if lineage == noLineage {
		lineage = agenthighlights.LineageRoot()
	}
	vis := s.vis
	if vis == noVis {
		vis = agenthighlights.VisibilityShown()
	}
	activity := s.activity
	if activity == noActivity {
		activity = agenthighlights.ActivityIdle()
	}
	needsYou := s.needsYou
	if needsYou == noNeedsYou {
		needsYou = agenthighlights.NeedsYouNo()
	}
	muting := s.muting
	if muting == noMuting {
		muting = agenthighlights.MutingHeard()
	}
	pin := s.pin
	if pin == noPin {
		pin = agenthighlights.PinNone()
	}
	quiet := s.quiet
	if quiet == noQuiet {
		quiet = agenthighlights.QuietNo()
	}
	woke := s.woke
	if woke == noWoke {
		woke = agenthighlights.WokeNo()
	}
	todo := s.todo
	if todo == noTodo {
		todo = agenthighlights.TodoNone()
	}
	dir := s.direction
	if dir == noDirection {
		dir = agenthighlights.DirectionNone()
	}
	delegation := s.delegation
	if delegation == noDelegation {
		delegation = agenthighlights.DelegationOwn()
	}
	ref := domaintest.Ok(t, agentref.ParseRef(machine, s.session))
	tie := domaintest.Ok(t, agenthighlights.ParseTieKey(s.session, machine))
	rank := domaintest.Ok(t, agenthighlights.ParseViewRank(s.rank))
	ema := domaintest.Ok(t, agenthighlights.ParseOpenEMA(s.ema))
	return domaintest.Ok(t, agenthighlights.NewCandidateBuilder(ref, agenthighlightstest.Slot(s.slot), tie).
		Identity(role, archive, lineage, vis).
		State(activity, needsYou, rank, muting).
		Signals(pin, quiet, woke, ema).
		Context(todo, dir, delegation).
		Times(asInstant(s.updated), asInstant(s.opened), asInstant(s.userMsg), asInstant(s.seen)).
		Build())
}

func asInstant(t time.Time) instant.Instant {
	if t.IsZero() {
		var zero instant.Instant
		return zero
	}
	return instant.At(t)
}

func TestRankEligibilityExclusionsAndDedup(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	cands := []agenthighlights.Candidate{
		candSpec{session: "asst", slot: 0, role: agenthighlights.RoleAssistant(), needsYou: agenthighlights.NeedsYouYes()}.build(t),
		candSpec{session: "arch", slot: 1, archive: agenthighlights.ArchiveArchived(), pin: agenthighlights.PinSession()}.build(t),
		candSpec{session: "fold", slot: 2, lineage: agenthighlights.LineageFolded(), activity: agenthighlights.ActivityWorking()}.build(t),
		candSpec{session: "hid", slot: 3, vis: agenthighlights.VisibilityHidden(), activity: agenthighlights.ActivityUnread()}.build(t),
		candSpec{session: "keep", slot: 4, activity: agenthighlights.ActivityWorking()}.build(t),
		candSpec{session: "keep", slot: 5, activity: agenthighlights.ActivityUnread()}.build(t), // duplicate ref ignored
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group focused folded=false",
		"  item 4 score=16.0 reason=working pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("Rank eligibility mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRankThreeTiersMutualExclusionAndNeedsYouOrder(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	cands := []agenthighlights.Candidate{
		// Tier 1: rank 2 (asks) vs rank 0 (card) vs rank 0 older -> sorted by rank asc, recency desc
		candSpec{session: "ny-ask", slot: 0, needsYou: agenthighlights.NeedsYouYes(), rank: 2, updated: baseNow.Add(-5 * time.Minute)}.build(t),
		candSpec{session: "ny-card-old", slot: 1, needsYou: agenthighlights.NeedsYouYes(), rank: 0, updated: baseNow.Add(-30 * time.Minute)}.build(t),
		candSpec{session: "ny-card-new", slot: 2, needsYou: agenthighlights.NeedsYouYes(), rank: 0, opened: baseNow.Add(-2 * time.Minute), pin: agenthighlights.PinSession()}.build(t),
		// Tier 2: focused pinned + opened 12h ago (40 + 17.5 = 57.5, reason pinned)
		candSpec{session: "foc-pin", slot: 3, pin: agenthighlights.PinSession(), opened: baseNow.Add(-12 * time.Hour)}.build(t),
		// Tier 3: quiet session opened 24h ago (score = 35 * 0.25 = 8.75 < 15 -> demoted to recent_quiet, folded=true)
		candSpec{session: "rq-old", slot: 4, opened: baseNow.Add(-24 * time.Hour)}.build(t),
		// Muted non-pinned with real last_opened_at goes to recent_quiet (not focused)
		candSpec{session: "rq-muted", slot: 5, muting: agenthighlights.MutingMuted(), opened: baseNow.Add(-1 * time.Hour)}.build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group needs_you folded=false",
		"  item 2 score=1000.0 reason=needs_you pin=session",
		"  item 1 score=1000.0 reason=needs_you pin=none",
		"  item 0 score=998.0 reason=needs_you pin=none",
		"group focused folded=false",
		"  item 3 score=57.5 reason=pinned pin=session",
		"group recent_quiet folded=true",
		"  item 5 score=33.0 reason=recent_open pin=none",
		"  item 4 score=8.8 reason=recent_open pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("Rank 3 tiers mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRankRecentQuietAutoUnfoldsWhenUpperTiersEmpty(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	cands := []agenthighlights.Candidate{
		// Quiet session opened 48h ago: score 35 * 2^-4 = 2.1875 < 15 -> falls through to recent_quiet.
		candSpec{session: "quiet-recent", slot: 0, opened: baseNow.Add(-48 * time.Hour)}.build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group recent_quiet folded=false",
		"  item 0 score=2.2 reason=recent_open pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("expected recent_quiet to unfold when upper tiers empty:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRankScoringSignalsColdStartProgressAndNoise(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	cands := []agenthighlights.Candidate{
		// 0: Cold start seen_at only (0h ago): 35 * 0.6 = 21.0
		candSpec{session: "cold-seen", slot: 0, seen: baseNow}.build(t),
		// 1: User msg just now (15.0) + opened 24h ago (8.75) + EMA 3.0 decayed 24h (3*2^(-1/7)=2.717, 2*log2(3.717)=3.79)
		candSpec{session: "msg-and-ema", slot: 1, opened: baseNow.Add(-24 * time.Hour), userMsg: baseNow, ema: 3.0}.build(t),
		// 2: Unread (24.0) + new progress (updated 0h > opened 36h -> 15.0) + open (35*0.125=4.375) = 43.375 -> 43.4, reason unread
		candSpec{session: "unread-progress", slot: 2, activity: agenthighlights.ActivityUnread(), opened: baseNow.Add(-36 * time.Hour), updated: baseNow}.build(t),
		// 3: Quiet + woke_by_task + offline >24h never opened, but has urgent todo (+12) + direction (+7) = 19 - 45 = -26 -> quiet < 15 -> dropped (not opened)
		candSpec{session: "noisy-background", slot: 3, activity: agenthighlights.ActivityOffline(), quiet: agenthighlights.QuietYes(), woke: agenthighlights.WokeYes(), todo: agenthighlights.TodoUrgent(), direction: agenthighlights.DirectionMember()}.build(t),
		// 4: Working with urgent todo (+12) + direction (+7) + working (+16) = 35.0, reason working
		candSpec{session: "work-todo-dir", slot: 4, activity: agenthighlights.ActivityWorking(), todo: agenthighlights.TodoUrgent(), direction: agenthighlights.DirectionMember()}.build(t),
		// 5: Background waiting (+6) + direction (+7) + todo (+8) = 21.0, reason todo (8 > 7 > 6)
		candSpec{session: "bgwait-todo", slot: 5, activity: agenthighlights.ActivityBackgroundWaiting(), todo: agenthighlights.TodoOpen(), direction: agenthighlights.DirectionMember()}.build(t),
		// 6: Just finished (+18) + space pin (+12) = 30.0, reason just_finished
		candSpec{session: "just-fin-space", slot: 6, activity: agenthighlights.ActivityJustFinished(), pin: agenthighlights.PinSpace()}.build(t),
		// 7: Unread woke_by_task gets NO unread bonus (0) + woke penalty (-15), stays in focused only because activity=unread is non-quiet, score -15.0
		candSpec{session: "woke-unread", slot: 7, activity: agenthighlights.ActivityUnread(), woke: agenthighlights.WokeYes()}.build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	// Verify noisy-background (slot 3) is completely dropped.
	if strings.Contains(got, "item 3 ") {
		t.Fatalf("noisy unopened offline session should be dropped, got:\n%s", got)
	}
	// Verify relative order and key exact scores.
	expectedOrder := []string{
		"item 2 score=43.4 reason=unread pin=none",
		"item 4 score=35.0 reason=working pin=none",
		"item 6 score=30.0 reason=just_finished pin=space",
		"item 1 score=27.5 reason=recent_msg pin=none",
		"item 0 score=21.0 reason=recent_open pin=none",
		"item 5 score=21.0 reason=todo pin=none",
		"item 7 score=-15.0 reason=recent_open pin=none",
	}
	lines := strings.Split(got, "\n")
	if len(lines) != 1+len(expectedOrder) {
		t.Fatalf("unexpected line count %d:\n%s", len(lines), got)
	}
	for i, wantLine := range expectedOrder {
		if strings.TrimSpace(lines[i+1]) != wantLine {
			t.Errorf("line %d:\n got: %s\nwant: %s", i+1, strings.TrimSpace(lines[i+1]), wantLine)
		}
	}
}

func TestRankQuantizedTieBreakAndCaps(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	// Two items with scores in the same 0.5-point bucket (16.0 vs 16.2 -> bucket 32), older updatedAt loses to newer updatedAt.
	// Third item has same score & same updatedAt -> lexical session ID breaks tie ("a" before "b").
	var cands []agenthighlights.Candidate
	cands = append(cands,
		candSpec{session: "b-sess", slot: 0, activity: agenthighlights.ActivityWorking(), updated: baseNow.Add(-10 * time.Minute)}.build(t),
		candSpec{session: "a-sess", slot: 1, activity: agenthighlights.ActivityWorking(), updated: baseNow.Add(-10 * time.Minute)}.build(t),
		candSpec{session: "newer", slot: 2, activity: agenthighlights.ActivityWorking(), updated: baseNow.Add(-1 * time.Minute)}.build(t),
	)
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group focused folded=false",
		"  item 2 score=16.0 reason=working pin=none",
		"  item 1 score=16.0 reason=working pin=none",
		"  item 0 score=16.0 reason=working pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("tie-break mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Verify caps: 30 focused items capped at 25; 20 recent_quiet items capped at 15.
	var many []agenthighlights.Candidate
	for i := range 30 {
		many = append(many, candSpec{
			session:  fmt.Sprintf("foc-%02d", i),
			slot:     i,
			activity: agenthighlights.ActivityWorking(),
			updated:  baseNow.Add(-time.Duration(i) * time.Minute),
		}.build(t))
	}
	for i := range 20 {
		many = append(many, candSpec{
			session: fmt.Sprintf("rq-%02d", i),
			slot:    100 + i,
			opened:  baseNow.Add(-time.Duration(36+i) * time.Hour),
		}.build(t))
	}
	out := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(many), now))
	focusedCount := 0
	recentCount := 0
	section := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "group ") {
			section = line
			continue
		}
		if strings.Contains(section, "focused") {
			focusedCount++
		} else if strings.Contains(section, "recent_quiet") {
			recentCount++
		}
	}
	if focusedCount != 25 || recentCount != 15 {
		t.Fatalf("expected caps 25/15, got focused=%d recent_quiet=%d", focusedCount, recentCount)
	}
}

func TestValidationRejectsInvalidValues(t *testing.T) {
	if got := domaintest.Fails(t, agenthighlights.ParseViewRank(-1)); !strings.Contains(got, "viewRank") {
		t.Fatalf("unexpected negative ViewRank failure: %s", got)
	}
	domaintest.Fails(t, agenthighlights.ParseOpenEMA(-0.1))
	domaintest.Fails(t, agenthighlights.ParseOpenEMA(math.NaN()))
	domaintest.Fails(t, agenthighlights.ParseOpenEMA(math.Inf(1)))
	domaintest.Fails(t, agenthighlights.ParseTieKey("", "m1"))
	domaintest.Fails(t, agenthighlights.ParseTieKey("s1", " "))
	var emptyBuilder agenthighlights.CandidateBuilder
	if got := domaintest.Fails(t, emptyBuilder.Build()); !strings.Contains(got, "tieKey") {
		t.Fatalf("unexpected zero CandidateBuilder failure: %s", got)
	}
}

func TestRankStopsNeedYouOnlyWhileFreshAndYourOwn(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	stopped := agenthighlights.ActivityError()
	cands := []agenthighlights.Candidate{
		// 0: your own session a restart cut off 2h ago, not opened since: Needs you, after every row that waits on you
		// (a stop blocks nothing): 1000 - 50 - view rank 0 = 950.
		candSpec{session: "own-fresh", slot: 0, activity: stopped, updated: baseNow.Add(-2 * time.Hour), userMsg: baseNow.Add(-3 * time.Hour)}.build(t),
		// 1: a card waiting on you (counted, view rank 10): first in Needs you, though the stop's view rank is lower.
		candSpec{session: "card", slot: 1, needsYou: agenthighlights.NeedsYouYes(), rank: 10, updated: baseNow.Add(-time.Minute)}.build(t),
		// 2: stopped 2h ago but you opened it since: Focused on the open (35 * 2^(-1/12) = 33.0), no stop penalty.
		candSpec{session: "own-seen", slot: 2, activity: stopped, updated: baseNow.Add(-2 * time.Hour), opened: baseNow.Add(-time.Hour)}.build(t),
		// 3: your own session stopped 2 days ago, untouched for a week: no longer Needs you, and nothing keeps it in view.
		candSpec{session: "own-stale", slot: 3, activity: stopped, updated: baseNow.Add(-48 * time.Hour)}.build(t),
		// 4: muted and stopped 2h ago: not Needs you, and muted sessions only come back once opened.
		candSpec{session: "own-muted", slot: 4, activity: stopped, muting: agenthighlights.MutingMuted(), updated: baseNow.Add(-2 * time.Hour)}.build(t),
		// 5: Persona's supervised session stopped 2h ago (its supervisor resumes or reports it): not Needs you; its to-do
		// and direction (8 + 7) minus the stopped penalty (20) leave it under the floor, and nobody opened it.
		candSpec{session: "persona-fresh", slot: 5, activity: stopped, delegation: agenthighlights.DelegationSupervised(), todo: agenthighlights.TodoOpen(), direction: agenthighlights.DirectionMember(), updated: baseNow.Add(-2 * time.Hour)}.build(t),
		// 6: Persona's supervised session stopped 3 days ago with an open to-do: dropped the same way.
		candSpec{session: "persona-stale", slot: 6, activity: stopped, delegation: agenthighlights.DelegationSupervised(), todo: agenthighlights.TodoUrgent(), direction: agenthighlights.DirectionMember(), updated: baseNow.Add(-72 * time.Hour)}.build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group needs_you folded=false",
		"  item 1 score=990.0 reason=needs_you pin=none",
		"  item 0 score=950.0 reason=needs_you pin=none",
		"group focused folded=false",
		"  item 2 score=33.0 reason=recent_open pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("stops mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRankYourRecentWorkComesBeforePersonasSupervisedWork(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	var cands []agenthighlights.Candidate
	// 20 sessions Persona runs for you, each on an open to-do in a direction: working (16 + 8 + 7 = 31) and never opened.
	for i := range 20 {
		cands = append(cands, candSpec{session: fmt.Sprintf("persona-work-%02d", i), slot: i, activity: agenthighlights.ActivityWorking(),
			delegation: agenthighlights.DelegationSupervised(), todo: agenthighlights.TodoOpen(), direction: agenthighlights.DirectionMember(),
			updated: baseNow.Add(-time.Duration(i) * time.Minute)}.build(t))
	}
	// 4 of Persona's finished turns nobody has read (24 + 8 + 7 = 39).
	for i := range 4 {
		cands = append(cands, candSpec{session: fmt.Sprintf("persona-unread-%d", i), slot: 20 + i, activity: agenthighlights.ActivityUnread(),
			delegation: agenthighlights.DelegationSupervised(), todo: agenthighlights.TodoOpen(), direction: agenthighlights.DirectionMember(),
			updated: baseNow.Add(-time.Duration(30+i) * time.Minute)}.build(t))
	}
	cands = append(cands,
		// 30: one you started 2 days ago (its first message then), finished and read since: open 2.2 + message 3.8 = 6.0.
		candSpec{session: "own-2d", slot: 30, opened: baseNow.Add(-48 * time.Hour), userMsg: baseNow.Add(-48 * time.Hour), updated: baseNow.Add(-47 * time.Hour)}.build(t),
		// 31: one you messaged 30h ago that has stopped since: open 6.2 + message 6.3 + progress 0.5 - stopped 20 = -7.0,
		// still yours.
		candSpec{session: "own-30h-stopped", slot: 31, activity: agenthighlights.ActivityOffline(), opened: baseNow.Add(-30 * time.Hour),
			userMsg: baseNow.Add(-30 * time.Hour), updated: baseNow.Add(-29 * time.Hour)}.build(t),
		// 32: one of yours working right now, messaged an hour ago: 16 + 33.0 + 14.6 + progress 15 = 78.6.
		candSpec{session: "own-working", slot: 32, activity: agenthighlights.ActivityWorking(), opened: baseNow.Add(-time.Hour),
			userMsg: baseNow.Add(-time.Hour), updated: baseNow}.build(t),
		// 33: one you only opened 2 days ago and never wrote in: quiet, it stays in Recently viewed.
		candSpec{session: "own-opened-only", slot: 33, opened: baseNow.Add(-48 * time.Hour), updated: baseNow.Add(-50 * time.Hour)}.build(t),
		// 34: one you messaged 4 days ago: past the few days that keep it, so it falls to Recently viewed too.
		candSpec{session: "own-4d", slot: 34, opened: baseNow.Add(-96 * time.Hour), userMsg: baseNow.Add(-96 * time.Hour), updated: baseNow.Add(-95 * time.Hour)}.build(t),
	)
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	lines := strings.Split(got, "\n")
	want := []string{
		"group focused folded=false",
		"  item 32 score=78.6 reason=recent_open pin=none",
		"  item 30 score=6.0 reason=recent_msg pin=none",
		"  item 31 score=-7.0 reason=recent_msg pin=none",
		"  item 20 score=39.0 reason=unread pin=none",
		"  item 21 score=39.0 reason=unread pin=none",
		"  item 22 score=39.0 reason=unread pin=none",
		"  item 23 score=39.0 reason=unread pin=none",
		"  item 0 score=31.0 reason=working pin=none",
	}
	if len(lines) < len(want) || strings.Join(lines[:len(want)], "\n") != strings.Join(want, "\n") {
		t.Fatalf("Focused should list your own work first:\ngot:\n%s\nwant prefix:\n%s", got, strings.Join(want, "\n"))
	}
	focused, recent := 0, []string{}
	section := ""
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "group "):
			section = line
		case strings.Contains(section, "focused"):
			focused++
		case strings.Contains(section, "recent_quiet"):
			recent = append(recent, strings.TrimSpace(line))
		}
	}
	// The cap (25) cuts Persona's working sessions, never yours.
	if focused != 25 {
		t.Fatalf("Focused should be capped at 25, got %d:\n%s", focused, got)
	}
	if want := []string{"item 33 score=2.2 reason=recent_open pin=none", "item 34 score=0.1 reason=recent_open pin=none"}; strings.Join(recent, "|") != strings.Join(want, "|") {
		t.Fatalf("Recently viewed mismatch: got %q, want %q", recent, want)
	}
}

// A start whose first message went in with it counts as your message (the hub tells the manager, hub/http.go), so a
// session you started stays in Focused for three days, stopped or not. One the assistant started for a supervised task
// has no message of yours: nothing keeps it once it stops, and while it works it comes after your own.
func TestRankYourStartStaysFocusedForThreeDaysTheAssistantsDoesNot(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	ago := func(h int) time.Time { return baseNow.Add(-time.Duration(h) * time.Hour) }
	persona := func(s candSpec) candSpec {
		s.delegation, s.todo, s.direction = agenthighlights.DelegationSupervised(), agenthighlights.TodoOpen(), agenthighlights.DirectionMember()
		return s
	}
	cands := []agenthighlights.Candidate{
		// 0: you started it 71h ago, it finished and stopped since: open 0.6 + message 1.9 - stopped 20 = -17.5, kept.
		candSpec{session: "own-start-71h", slot: 0, activity: agenthighlights.ActivityOffline(), opened: ago(71), userMsg: ago(71), updated: ago(70)}.build(t),
		// 1: you started it 73h ago: past the three days, a quiet session you opened goes to Recently viewed.
		candSpec{session: "own-start-73h", slot: 1, opened: ago(73), userMsg: ago(73), updated: ago(72)}.build(t),
		// 2: the assistant started it a day ago and it stopped: to-do + direction (15) - stopped (20), nobody opened it.
		persona(candSpec{session: "persona-start-24h", slot: 2, activity: agenthighlights.ActivityOffline(), updated: ago(23)}).build(t),
		// 3: the assistant's working one (16 + 8 + 7 = 31) still comes after yours.
		persona(candSpec{session: "persona-work", slot: 3, activity: agenthighlights.ActivityWorking(), updated: ago(0)}).build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group focused folded=false",
		"  item 0 score=-17.5 reason=recent_msg pin=none",
		"  item 3 score=31.0 reason=working pin=none",
		"group recent_quiet folded=true",
		"  item 1 score=0.5 reason=recent_open pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("starts mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// Persona's supervised work never gets the keep that holds your own recent sessions in Focused, even after you wrote
// to it; a pin, yours, puts a supervised session in your lane.
func TestRankPersonasWorkGetsNoOwnKeepAndPinsJoinYourLane(t *testing.T) {
	now := clocktest.Fixed(baseNow).Now()
	ago := func(h int) time.Time { return baseNow.Add(-time.Duration(h) * time.Hour) }
	cands := []agenthighlights.Candidate{
		// 0: yours, written to 60h ago: open 1.1 + message 2.7 = 3.7, kept in Focused.
		candSpec{session: "own-60h", slot: 0, opened: ago(60), userMsg: ago(60), updated: ago(61)}.build(t),
		// 1: Persona's, written to 60h ago, quiet: 1.1 + 2.7 + to-do 8 = 11.7 is under the floor, so it falls through.
		candSpec{session: "persona-60h", slot: 1, delegation: agenthighlights.DelegationSupervised(), todo: agenthighlights.TodoOpen(), opened: ago(60), userMsg: ago(60), updated: ago(61)}.build(t),
		// 2: Persona's, in a space you pinned: space pin 12 + to-do 8 + direction 7 = 27, listed in your lane.
		candSpec{session: "persona-pinned", slot: 2, delegation: agenthighlights.DelegationSupervised(), pin: agenthighlights.PinSpace(), todo: agenthighlights.TodoOpen(),
			direction: agenthighlights.DirectionMember(), updated: ago(2)}.build(t),
		// 3: Persona's working one (16 + 8 + 7 = 31) after your lane.
		candSpec{session: "persona-work", slot: 3, delegation: agenthighlights.DelegationSupervised(), activity: agenthighlights.ActivityWorking(), todo: agenthighlights.TodoOpen(),
			direction: agenthighlights.DirectionMember(), updated: ago(0)}.build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), now))
	want := strings.Join([]string{
		"group focused folded=false",
		"  item 2 score=27.0 reason=pinned pin=space",
		"  item 0 score=3.7 reason=recent_msg pin=none",
		"  item 3 score=31.0 reason=working pin=none",
		"group recent_quiet folded=true",
		"  item 1 score=1.1 reason=recent_open pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("lanes mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestRankExternalWork(t *testing.T) {
	opened := baseNow.Add(-60 * time.Hour)
	recent := baseNow.Add(-time.Hour)
	external := agenthighlights.DelegationExternal()
	cands := []agenthighlights.Candidate{
		candSpec{session: "own-recent", slot: 0, opened: opened, userMsg: opened}.build(t),
		candSpec{session: "external-recent", slot: 1, delegation: external, opened: opened, userMsg: opened}.build(t),
		candSpec{session: "external-work", slot: 2, delegation: external, activity: agenthighlights.ActivityWorking()}.build(t),
		candSpec{session: "external-stop", slot: 3, delegation: external, activity: agenthighlights.ActivityError(), updated: recent}.build(t),
		candSpec{session: "external-wait", slot: 4, delegation: external, needsYou: agenthighlights.NeedsYouYes(), updated: recent}.build(t),
		candSpec{session: "external-pinned", slot: 5, delegation: external, pin: agenthighlights.PinSession()}.build(t),
	}
	got := agenthighlightstest.Dump(agenthighlights.Rank(agenthighlights.NewCandidates(cands), clocktest.Fixed(baseNow).Now()))
	want := strings.Join([]string{
		"group needs_you folded=false",
		"  item 4 score=1000.0 reason=needs_you pin=none",
		"group focused folded=false",
		"  item 5 score=40.0 reason=pinned pin=session",
		"  item 0 score=3.7 reason=recent_msg pin=none",
		"  item 2 score=16.0 reason=working pin=none",
		"group recent_quiet folded=true",
		"  item 1 score=1.1 reason=recent_open pin=none",
	}, "\n")
	if got != want {
		t.Fatalf("external work mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}
