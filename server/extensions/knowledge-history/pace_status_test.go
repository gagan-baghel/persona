package kbhistory

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestHistoryPaceStatusIndependentRecovery(t *testing.T) {
	for _, first := range []string{"remote", "local"} {
		t.Run(first, func(t *testing.T) {
			ht := newHistoryTest(t, &fakeHistory{})
			ht.plan(true, nil)
			d := ht.d
			d.source, d.zone, d.info.HistoryFill = testSource, time.UTC, "local"
			d.remotePacer = newHistoryPacer(PaceFor(ht.cfg.Sources[0]), d.rng, d.zone, d.now(), time.Time{})
			d.localPacer = newHistoryPacer(localPaceFor(ht.cfg.Sources[0]), d.rng, d.zone, d.now(), time.Time{})
			call := func(pc *historyPacer, took time.Duration) {
				t.Helper()
				_, err := d.call(context.Background(), pc, "history", testSource, "", false, func(context.Context) (int, string, string, error) {
					ht.clock.Advance(took)
					return 0, "ok", "", nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			check := func(remote, local, latest string) {
				t.Helper()
				st := readStatus(ht.data)[testSource]
				if st.LastSlow == nil || st.LastSlow.Args["ms"] != latest {
					t.Fatalf("source slowdown = %+v, want %s ms", st.LastSlow, latest)
				}
				out, err := ht.driver.Call(context.Background(), "kb_history_status", nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"status_remote status_interval map[mult:" + remote, "status_local status_interval map[mult:" + local} {
					if !strings.Contains(out, want) {
						t.Fatalf("missing %q in %s", want, out)
					}
				}
				for _, event := range []*statusEvent{st.RemoteLastSlow, st.LocalLastSlow} {
					if event != nil && !strings.Contains(out, event.At.Format("2006-01-02 15:04")+" method:history ms:"+event.Args["ms"]+"]") {
						t.Fatalf("missing slow request %+v in %s", event, out)
					}
				}
			}

			call(d.remotePacer, time.Millisecond)
			call(d.localPacer, time.Millisecond)
			latest := "6000"
			if first == "remote" {
				call(d.remotePacer, 3*time.Second)
				check("2] status_slow_request", "1] status_no_slow", "3000")
				call(d.localPacer, 6*time.Second)
			} else {
				call(d.localPacer, 6*time.Second)
				check("1] status_no_slow", "2] status_slow_request", "6000")
				call(d.remotePacer, 3*time.Second)
				latest = "3000"
			}
			st := readStatus(ht.data)[testSource]
			if st.RemoteLastSlow == nil || st.RemoteLastSlow.Args["ms"] != "3000" ||
				st.LocalLastSlow == nil || st.LocalLastSlow.Args["ms"] != "6000" {
				t.Fatalf("slow requests crossed tracks: %+v", st)
			}
			check("2] status_slow_request", "2] status_slow_request", latest)
			// Restore the snapshots, then let each track recover on its own schedule.
			d.remotePacer = newHistoryPacer(PaceFor(ht.cfg.Sources[0]), d.rng, d.zone, d.now(), time.Time{})
			d.localPacer = newHistoryPacer(localPaceFor(ht.cfg.Sources[0]), d.rng, d.zone, d.now(), time.Time{})
			d.remotePacer.restore(*st.Pace, d.now())
			d.localPacer.restore(*st.LocalPace, d.now())
			recoverTrack := func(pc *historyPacer) {
				for range pc.pace.NormalRun {
					pc.observe("history", "ok", time.Millisecond, d.now())
				}
				d.persistPaceStates()
			}
			recoverTrack(d.localPacer)
			check("2] status_slow_request", "1] status_slow_request", latest)
			recoverTrack(d.remotePacer)
			check("1.6] status_slow_request", "1] status_slow_request", latest)
			for range 3 {
				recoverTrack(d.remotePacer)
			}
			check("1] status_slow_request", "1] status_slow_request", latest)
		})
	}
}

func TestHistoryPaceStatusMissingTracks(t *testing.T) {
	ht := newHistoryTest(t, &fakeHistory{})
	tools := ht.driver
	status := func() string {
		return tools.historyStatusText(context.Background(), testLanguage{}, ht.e, ht.cfg, testSource)
	}
	if got := status(); strings.Contains(got, "status_interval") || strings.Contains(got, "status_slow_request") {
		t.Fatalf("empty status invented a track: %s", got)
	}
	changeStatus(ht.data, testSource, func(st *sourceStatus) {
		st.Pace = &historyPaceState{Mult: 1}
		st.LastSlow = &statusEvent{At: ht.clock.Now(), historyReason: NewReason("very_slow_list", "method", "history_chats", "ms", "6500", "limit", "5000")}
	})
	if got := status(); !strings.Contains(got, "status_last_slow") || !strings.Contains(got, "6500") ||
		!strings.Contains(got, "status_interval map[mult:1] status_no_slow") || strings.Contains(got, "status_local") {
		t.Fatalf("legacy slowdown attributed to a track: %s", got)
	}
	changeStatus(ht.data, testSource, func(st *sourceStatus) {
		st.Pace = nil
		st.RemoteLastSlow = st.LastSlow
		st.LocalPace = &historyPaceState{}
	})
	if got := status(); !strings.Contains(got, "status_remote status_interval_unknown status_slow_request") ||
		!strings.Contains(got, "status_local status_interval_unknown status_no_slow") || strings.Contains(got, "mult:0") {
		t.Fatalf("missing multiplier reported as active: %s", got)
	}
}
