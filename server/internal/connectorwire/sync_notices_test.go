package connectorwire

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestSyncNoticeThresholdsAndRestart(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	one := SyncIncident{Source: "mail", Category: SyncCategoryMail, BlocksInbox: true, InboxSince: start}
	one.Health = SyncHealth{Subject: "account", Stage: SyncInboxAccount, State: SyncPartial, Sustained: true, FailureSince: start}
	archive := one
	archive.BlocksInbox, archive.Health.Stage = false, SyncArchiveAccount
	incidents := []SyncIncident{one, archive}
	levels := func(at time.Time, reserve bool) []SyncNoticeLevel {
		var out []SyncNoticeLevel
		for _, n := range SyncNotices(incidents, at, reserve) {
			out = append(out, n.Level)
		}
		return out
	}
	check := func(at time.Time, reserve bool, want ...SyncNoticeLevel) {
		t.Helper()
		if got := levels(at, reserve); !slices.Equal(got, want) {
			t.Errorf("%v reserve=%v got %v want %v", at, reserve, got, want)
		}
	}
	check(start.Add(time.Hour-time.Second), true)
	check(start.Add(time.Hour), true, SyncNoticeImportant)
	raw, err := json.Marshal(incidents)
	if err != nil {
		t.Fatal(err)
	}
	incidents = nil
	if err := json.Unmarshal(raw, &incidents); err != nil {
		t.Fatal(err)
	}
	check(start.Add(2*time.Hour), false, SyncNoticeImportant)
	check(start.Add(23*time.Hour), true)
	check(start.Add(24*time.Hour), true, SyncNoticeUrgent)
	check(start.Add(25*time.Hour), true)
	for i := range incidents {
		incidents[i].Health = incidents[i].Health.Observe(start.Add(26*time.Hour), time.Minute, "")
	}
	check(start.Add(26*time.Hour), false)
	for i := range incidents {
		incidents[i].Health = incidents[i].Health.Observe(start.Add(27*time.Hour), time.Minute, SyncReadLoginRefused)
	}
	check(start.Add(27*time.Hour), true)
	check(start.Add(28*time.Hour), true, SyncNoticeImportant)
	check(start.Add(36*time.Hour), true, SyncNoticeUrgent)
}

func TestSyncNoticeCriticalInboxAndScheduledGrace(t *testing.T) {
	first := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	base := SyncIncident{Source: "scheduled", Category: SyncCategorySubscription,
		Health: (SyncHealth{Stage: SyncSubscription}).Observe(first, 0, SyncReadFailed)}
	for _, entry := range []bool{false, true} {
		t.Run(map[bool]string{false: "archive", true: "inbox"}[entry], func(t *testing.T) {
			i := base
			i.BlocksInbox, i.InboxSince = entry, first
			rows := []SyncIncident{i}
			for _, tc := range []struct {
				at     time.Time
				p0, p1 bool
			}{
				{first.Add(time.Hour), false, true},
				{first.Add(24*time.Hour - time.Second), false, false},
				{first.Add(24 * time.Hour), entry, false},
			} {
				var p0, p1 bool
				for _, n := range SyncNotices(rows, tc.at, true) {
					p0 = p0 || n.Level == SyncNoticeUrgent
					p1 = p1 || n.Level == SyncNoticeImportant
				}
				if p0 != tc.p0 || p1 != tc.p1 {
					t.Fatalf("%v: P0=%v P1=%v, want %v %v", tc.at, p0, p1, tc.p0, tc.p1)
				}
			}
			i.Health = (SyncHealth{Stage: SyncSubscription}).Observe(first, 0, SyncReadLoginRefused)
			got := SyncNotices([]SyncIncident{i}, first, true)
			if entry && (len(got) != 1 || got[0].Level != SyncNoticeUrgent) || !entry && len(got) != 0 {
				t.Fatalf("immediate auth notice = %v", got)
			}
		})
	}
}

func TestSyncNoticeOverlappingStagesDoNotRestartOutage(t *testing.T) {
	at := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	first := SyncIncident{Source: "mail", Category: SyncCategoryMail, Health: (SyncHealth{Subject: "account", Stage: SyncInboxAccount}).Observe(at, 0, SyncReadFailed)}
	other := SyncIncident{Source: "mail", Category: SyncCategoryMail, Health: SyncHealth{Subject: "account", Stage: SyncArchiveAccount}}
	rows := []SyncIncident{first, other}
	if got := SyncNotices(rows, at.Add(time.Hour), true); len(got) != 1 {
		t.Fatalf("first notice = %v", got)
	}
	observe := func(i int, at time.Time, code SyncReadCode) {
		before := append([]SyncIncident(nil), rows...)
		rows[i].Health = rows[i].Health.Observe(at, 0, code)
		for j := range rows {
			rows[j].OutageSince = time.Time{}
		}
		start := SyncOutageStart(before, rows, at)
		for j := range rows {
			rows[j].OutageSince = start
		}
	}
	observe(1, at.Add(90*time.Minute), SyncReadFailed)
	observe(0, at.Add(2*time.Hour), "")
	if replay := SyncNotices(rows, at.Add(2*time.Hour), false); len(replay) != 1 || replay[0].Level != SyncNoticeImportant {
		t.Fatalf("a queued P1 must survive an uninterrupted outage across stages, got %v", replay)
	}
	observe(0, at.Add(3*time.Hour), SyncReadFailed)
	observe(1, at.Add(4*time.Hour), "")
	observe(1, at.Add(5*time.Hour), SyncReadFailed)
	observe(0, at.Add(6*time.Hour), "")
	if got := SyncNotices(rows, at.Add(13*time.Hour), true); len(got) != 0 {
		t.Fatalf("overlapping outage notified twice: %v", got)
	}
	observe(1, at.Add(14*time.Hour), "")
	observe(0, at.Add(15*time.Hour), SyncReadFailed)
	if got := SyncNotices(rows, at.Add(16*time.Hour), true); len(got) != 1 {
		t.Fatalf("new incident after all stages recovered: %v", got)
	}
}

func TestSyncNoticeFutureStageCannotKeepOldP1(t *testing.T) {
	start := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	queued := start.Add(time.Hour)
	now := queued.Add(time.Minute)
	full := SyncHealth{Subject: "binding", Stage: SyncFull, State: SyncPartial, Sustained: true,
		FailureSince: start.Add(2 * time.Hour), LastP1At: queued}
	rows := []SyncIncident{{Source: "lark", Category: SyncCategoryLark, Health: full, OutageSince: start}}
	if got := SyncNotices(rows, now, false); len(got) != 0 {
		t.Fatalf("a daily stage cannot keep a previous alert alive before it is due: %+v", got)
	}
}
