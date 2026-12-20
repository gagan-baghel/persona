//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

func recapPushCounter(e *testEngine, told *int) {
	e.OnWritten(nil, func(_ context.Context, _ recordingwire.Recording, _ recordingwire.DayRecap) ([]string, error) {
		*told++
		return nil, nil
	})
}

func TestSilentAskDoesNotDowngradeAnExistingNormalDue(t *testing.T) {
	now := dayClock.Add(11 * time.Hour)
	e := dayEngine(t, &dayFake{}, &now)
	mustPut(t, e, dayID, dayUpload(1, "当天的事"), now)
	r := recordingNow(t, e, dayID)
	r.RecapDue = &recordingwire.RecapTarget{N: 1, Reason: recordingwire.RecapDueEvening}
	if err := e.core.PutMeta(r); err != nil {
		t.Fatal(err)
	}
	if err := e.AskMinutesSilent(dayID, true); err != nil {
		t.Fatal(err)
	}
	if r = recordingNow(t, e, dayID); r.RecapDue == nil || r.RecapDue.Silent {
		t.Fatalf("a normal queued recap was downgraded to silent: %+v", r.RecapDue)
	}
}

func TestSilentDayRecapHistoricalNeverPushes(t *testing.T) {
	now := dayClock.AddDate(0, 0, 2).Add(13 * time.Hour) // two days later, after the old day's recap time
	f := &dayFake{}
	e := dayEngine(t, f, &now)
	told := 0
	recapPushCounter(e, &told)
	mustPut(t, e, dayID, dayUpload(1, "历史的一天"), now)

	r := recordingNow(t, e, dayID)
	r.Complete, r.RecapComplete, r.RecapCutoff = true, true, true
	r.RecapEvening = "2026-11-11"
	r.RecapWait, r.RecapPush, r.RecapPushed = false, false, false
	if err := e.core.PutMeta(r); err != nil {
		t.Fatal(err)
	}
	if err := e.AskMinutesSilent(dayID, true); err != nil {
		t.Fatal(err)
	}
	if r = recordingNow(t, e, dayID); r.RecapDue == nil || !r.RecapDue.Silent {
		t.Fatalf("silent target not armed: %+v", r.RecapDue)
	}
	e.WriteDayRecaps(context.Background(), 5)
	r = recordingNow(t, e, dayID)
	if r.RecapVersion == 0 || r.RecapPush || r.RecapPushed || r.RecapWait || told != 0 {
		t.Fatalf("historical silent recap pushed: version=%d push=%v pushed=%v wait=%v told=%d",
			r.RecapVersion, r.RecapPush, r.RecapPushed, r.RecapWait, told)
	}

	// An already pushed day also stays quiet when its text is refreshed again.
	r.RecapPushed = true
	if err := e.core.PutMeta(r); err != nil {
		t.Fatal(err)
	}
	if err := e.AskMinutesSilent(dayID, true); err != nil {
		t.Fatal(err)
	}
	e.WriteDayRecaps(context.Background(), 5)
	if r = recordingNow(t, e, dayID); r.RecapPush || told != 0 {
		t.Fatalf("already pushed day emitted another push: %+v told=%d", r, told)
	}
}

func TestSilentDayRecapBeforeEveningKeepsNormalPush(t *testing.T) {
	now := dayClock.Add(11 * time.Hour) // 19:00; the recap time is 19:15 with a 19:45 evening routine
	f := &dayFake{}
	e := dayEngine(t, f, &now)
	e.DayRecapClock = func() (int, int) { return 19, 45 }
	told := 0
	recapPushCounter(e, &told)
	mustPut(t, e, dayID, dayUpload(1, "早上的事"), now)

	if err := e.AskMinutesSilent(dayID, true); err != nil {
		t.Fatal(err)
	}
	e.WriteDayRecaps(context.Background(), 5)
	if r := recordingNow(t, e, dayID); r.RecapPush || told != 0 {
		t.Fatalf("before the recap time: %+v told=%d", r, told)
	}

	now = dayClock.Add(11*time.Hour + 20*time.Minute) // 19:20, past the recap time
	e.WriteDayRecaps(context.Background(), 5)
	if r := recordingNow(t, e, dayID); told != 1 || !r.RecapPushed || r.RecapPush {
		t.Fatalf("the normal evening push was lost: told=%d %+v", told, r)
	}
}

func TestSilentDayRecapDoesNotSwallowWaitingEveningPush(t *testing.T) {
	now := dayClock.Add(13 * time.Hour) // 21:00, after the recap time
	f := &dayFake{}
	e := dayEngine(t, f, &now)
	e.DayRecapClock = func() (int, int) { return 19, 45 }
	told := 0
	recapPushCounter(e, &told)
	mustPut(t, e, dayID, dayUpload(1, "当天的事"), now)

	r := recordingNow(t, e, dayID)
	r.Complete, r.RecapComplete = true, true
	r.RecapEvening = "2026-11-11"
	r.RecapWait = true
	if err := e.core.PutMeta(r); err != nil {
		t.Fatal(err)
	}
	if err := e.AskMinutesSilent(dayID, true); err != nil {
		t.Fatal(err)
	}
	e.WriteDayRecaps(context.Background(), 5)
	if r := recordingNow(t, e, dayID); told != 1 || !r.RecapPushed || r.RecapPush || r.RecapWait {
		t.Fatalf("waiting evening push was swallowed: told=%d %+v", told, r)
	}
}
