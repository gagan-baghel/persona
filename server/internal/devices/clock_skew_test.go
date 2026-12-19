package devices

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMetricsSkewFreshnessReplayGuardAndNMinus1ResumeBacklog(t *testing.T) {
	d := New(Options{})
	mgrNow := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	d.metrics.nowFn = func() time.Time { return mgrNow }

	send := func(machine string, mgrEpoch, nodeEpoch, seq uint64, nodeT int64, cpu float64) {
		payload := map[string]any{"sample": proto.MetricSample{T: nodeT, CPU: &cpu, MemTotal: 1024}}
		if seq > 0 {
			payload["seq"] = seq
		}
		if nodeEpoch > 0 {
			payload["conn_epoch"] = nodeEpoch
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		d.onMetricsForEpoch(machine, mgrEpoch, raw)
	}

	// 1. Node wall clock +10m fast and -10m slow both stay fresh under manager receipt time.
	d.metrics.onConnect("fast", 1)
	send("fast", 1, 1, 1, mgrNow.Add(10*time.Minute).Unix(), 21)
	if got := d.metrics.now("fast", mgrNow.Add(10*time.Second)); got == nil || *got.CPU != 21 || got.T != mgrNow.Add(10*time.Minute).Unix() || !got.ObservedAt().Equal(mgrNow) {
		t.Fatalf("+10m skewed node rejected or lost T/ObservedAt: %+v", got)
	}
	if got := d.metrics.now("fast", mgrNow.Add(31*time.Second)); got != nil {
		t.Fatalf("+10m skewed node stayed fresh past 30s: %+v", got)
	}

	d.metrics.onConnect("slow", 1)
	send("slow", 1, 1, 1, mgrNow.Add(-10*time.Minute).Unix(), 33)
	if got := d.metrics.now("slow", mgrNow.Add(5*time.Second)); got == nil || *got.CPU != 33 || got.T != mgrNow.Add(-10*time.Minute).Unix() || !got.ObservedAt().Equal(mgrNow) {
		t.Fatalf("-10m skewed node rejected: %+v", got)
	}

	// 2. Replay guard: older/duplicate seq and older nodeEpoch are dropped; new mgrEpoch resets cleanly.
	send("fast", 1, 1, 2, mgrNow.Add(10*time.Minute+10*time.Second).Unix(), 44)
	mgrNow = mgrNow.Add(10 * time.Second)
	send("fast", 1, 1, 2, mgrNow.Add(10*time.Minute).Unix(), 99) // duplicate seq -> drop
	send("fast", 1, 1, 1, mgrNow.Add(10*time.Minute).Unix(), 98) // older seq -> drop
	if got := d.metrics.now("fast", mgrNow); got == nil || *got.CPU != 44 {
		t.Fatalf("duplicate/older seq overwrote latest: %+v", got)
	}
	send("fast", 1, 2, 1, mgrNow.Add(10*time.Minute).Unix(), 55) // higher nodeEpoch -> accept
	send("fast", 1, 1, 9, mgrNow.Add(10*time.Minute).Unix(), 97) // older nodeEpoch -> drop
	if got := d.metrics.now("fast", mgrNow); got == nil || *got.CPU != 55 {
		t.Fatalf("older nodeEpoch overwrote latest: %+v", got)
	}

	// Reconnect advances activeEpoch: stale pre-reconnect sample is hidden from now(), older mgrEpoch is dropped,
	// and a restarted node sending (nodeEpoch=1, seq=1) on the new mgrEpoch is accepted.
	d.metrics.onConnect("fast", 2)
	if got := d.metrics.now("fast", mgrNow); got != nil {
		t.Fatalf("pre-reconnect sample still treated as live after onConnect(2): %+v", got)
	}
	send("fast", 1, 2, 10, mgrNow.Add(10*time.Minute).Unix(), 96) // older mgrEpoch -> drop
	if got := d.metrics.now("fast", mgrNow); got != nil {
		t.Fatalf("older mgrEpoch sample accepted after onConnect(2): %+v", got)
	}
	send("fast", 2, 1, 1, mgrNow.Add(10*time.Minute).Unix(), 66) // restarted node on new mgrEpoch -> accept
	if got := d.metrics.now("fast", mgrNow); got == nil || *got.CPU != 66 {
		t.Fatalf("new mgrEpoch sample rejected: %+v", got)
	}

	// 3. N-1 compatibility (seq == 0): monotonic T guard + post-resume 5s stale backlog guard under +/-120s skew.
	for _, tc := range []struct {
		id   string
		skew time.Duration
	}{
		{"n1-fast", 120 * time.Second},
		{"n1-slow", -120 * time.Second},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d.metrics.onConnect(tc.id, 1)
			t0 := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)
			mgrNow = t0
			send(tc.id, 1, 0, 0, t0.Add(tc.skew).Unix(), 10)
			mgrNow = t0.Add(10 * time.Second)
			send(tc.id, 1, 0, 0, mgrNow.Add(tc.skew).Unix(), 20)

			// Decreasing T on same mgrEpoch is dropped.
			send(tc.id, 1, 0, 0, t0.Add(tc.skew).Unix(), 99)
			if got := d.metrics.now(tc.id, mgrNow); got == nil || *got.CPU != 20 {
				t.Fatalf("N-1 decreasing T overwrote latest: %+v", got)
			}

			// Connection drops for 40s and resumes; a buffered sample taken 25s ago arrives BEFORE onResumed (while resuming)
			// and another arrives 1s after onResumed. Both must be dropped without refreshing freshness or corrupting skew.
			d.metrics.onLost(tc.id)
			resumedAt := t0.Add(55 * time.Second)
			mgrNow = resumedAt
			send(tc.id, 1, 0, 0, t0.Add(25*time.Second).Add(tc.skew).Unix(), 87) // pre-onResumed replay
			if got := d.metrics.now(tc.id, mgrNow); got != nil {
				t.Fatalf("stale N-1 replay before onResumed refreshed freshness: %+v", got)
			}
			d.metrics.onResumed(tc.id, resumedAt)
			mgrNow = resumedAt.Add(time.Second) // 56s; buffered sample was taken at t0+30s (>5s old)
			send(tc.id, 1, 0, 0, t0.Add(30*time.Second).Add(tc.skew).Unix(), 88)
			if got := d.metrics.now(tc.id, mgrNow); got != nil {
				t.Fatalf("stale N-1 post-resume backlog sample refreshed freshness: %+v", got)
			}

			// A genuinely fresh sample taken at mgrNow arrives within the resume window and is accepted.
			send(tc.id, 1, 0, 0, mgrNow.Add(tc.skew).Unix(), 77)
			if got := d.metrics.now(tc.id, mgrNow); got == nil || *got.CPU != 77 {
				t.Fatalf("fresh N-1 post-resume sample was wrongly dropped: %+v", got)
			}
		})
	}

	// 4. [P1-1] Modern node (seq > 0): buffered stale frames replayed on resume (before or right after onResumed)
	// with increasing seq > lastSeq must STILL be filtered by medianSkew staleness without refreshing freshness.
	t.Run("modern-node-resume-backlog-filtered", func(t *testing.T) {
		const id = "modern-resume"
		d.metrics.onConnect(id, 1)
		t0 := time.Date(2026, 12, 19, 13, 30, 0, 0, time.UTC)
		const skew = 10 * time.Minute
		mgrNow = t0
		send(id, 1, 1, 1, t0.Add(skew).Unix(), 11)
		mgrNow = t0.Add(10 * time.Second)
		send(id, 1, 1, 2, mgrNow.Add(skew).Unix(), 12)

		// Transport drops; onLost arms resuming=true BEFORE peer.Resume wakes peer.Serve.
		d.metrics.onLost(id)
		resumedAt := t0.Add(55 * time.Second)
		mgrNow = resumedAt
		// Buffered modern frame (seq=3 > lastSeq=2) taken at t0+20s arrives before onResumed -> must be dropped!
		send(id, 1, 1, 3, t0.Add(20*time.Second).Add(skew).Unix(), 88)
		if got := d.metrics.now(id, mgrNow); got != nil {
			t.Fatalf("stale modern frame before onResumed refreshed freshness: %+v", got)
		}
		d.metrics.onResumed(id, resumedAt)
		mgrNow = resumedAt.Add(time.Second)
		// Another buffered modern frame (seq=4) taken at t0+30s arrives 1s after onResumed -> must be dropped!
		send(id, 1, 1, 4, t0.Add(30*time.Second).Add(skew).Unix(), 89)
		if got := d.metrics.now(id, mgrNow); got != nil {
			t.Fatalf("stale modern frame after onResumed refreshed freshness: %+v", got)
		}
		// Fresh live modern frame (seq=5) taken at mgrNow -> accepted!
		send(id, 1, 1, 5, mgrNow.Add(skew).Unix(), 55)
		if got := d.metrics.now(id, mgrNow); got == nil || *got.CPU != 55 {
			t.Fatalf("fresh modern post-resume frame rejected: %+v", got)
		}
	})

	// 5. [P1-2] N-1 (seq == 0) backward NTP clock step must recover after 1 confirmation tick instead of blackholing.
	t.Run("n1-backward-ntp-step-recovers", func(t *testing.T) {
		const id = "n1-ntp-step"
		d.metrics.onConnect(id, 1)
		t0 := time.Date(2026, 12, 19, 13, 45, 0, 0, time.UTC)
		mgrNow = t0
		// Initially +10m fast.
		send(id, 1, 0, 0, t0.Add(10*time.Minute).Unix(), 10)
		mgrNow = t0.Add(10 * time.Second)
		send(id, 1, 0, 0, mgrNow.Add(10*time.Minute).Unix(), 20)

		// Single spoofed/reordered older sample is rejected (recorded as candidate backstep).
		mgrNow = t0.Add(20 * time.Second)
		send(id, 1, 0, 0, mgrNow.Unix(), 31) // NTP stepped back -10m (candidate)
		if got := d.metrics.now(id, mgrNow); got == nil || *got.CPU != 20 {
			t.Fatalf("unconfirmed backstep should wait for 1 confirmation tick: %+v", got)
		}
		// Second sample >= MetricEvery/2 later with increasing T confirms the NTP step and resets skew ring.
		mgrNow = t0.Add(30 * time.Second)
		send(id, 1, 0, 0, mgrNow.Unix(), 32)
		if got := d.metrics.now(id, mgrNow); got == nil || *got.CPU != 32 {
			t.Fatalf("confirmed N-1 NTP backward step was blackholed: %+v", got)
		}
		if sk, cnt, ok := d.metrics.clockSkew(id); !ok || cnt != 1 || math.Abs(sk.Seconds()) > 1.0 {
			t.Fatalf("skew ring did not reset on confirmed NTP backstep: skew=%v cnt=%d ok=%v", sk, cnt, ok)
		}
	})
}

func TestDoctorClockSkewCheckAndMachineMetricsSkewField(t *testing.T) {
	d := newTestDevices(t)
	mgrNow := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	d.metrics.nowFn = func() time.Time { return mgrNow }
	m := newMachine(d, MachineConfig{ID: "box", Name: "Box", Kind: "ssh"})
	d.addEntry(m)
	base := json.RawMessage(`{"ok":true,"dir":"/home/me/.persona","checks":[{"name":"node.sock","status":"ok","state":"","detail":"Answered","hint":"","items":[]}],"fixed":[]}`)

	// Before any metrics sample arrives, clock-skew check is omitted and ClockSkewSeconds is nil.
	out := m.enrichDoctor(context.Background(), "node.doctor", json.RawMessage(`{"locale":"en"}`), base)
	if string(out) != string(base) {
		t.Fatalf("expected no clock-skew check before metrics arrive, got %s", out)
	}
	list, err := d.machineMetrics(context.Background(), []string{"box"}, time.Hour, 60, mgrNow)
	if err != nil || len(list) != 1 || list[0].ClockSkewSeconds != nil {
		t.Fatalf("unexpected initial machineMetrics: %+v err=%v", list, err)
	}

	// Record 5 samples with one outlier; median should be +1.0s (<= 5s -> OK).
	d.metrics.onConnect("box", 1)
	skews := []time.Duration{time.Second, 2 * time.Second, 40 * time.Second, 0, time.Second}
	for i, sk := range skews {
		mgrNow = mgrNow.Add(10 * time.Second)
		raw, _ := json.Marshal(map[string]any{
			"sample":     proto.MetricSample{T: mgrNow.Add(sk).Unix()},
			"seq":        uint64(i + 1),
			"conn_epoch": uint64(1),
		})
		d.onMetricsForEpoch("box", 1, raw)
	}
	list, err = d.machineMetrics(context.Background(), []string{"box"}, time.Hour, 60, mgrNow)
	if err != nil || len(list) != 1 || list[0].ClockSkewSeconds == nil || math.Abs(*list[0].ClockSkewSeconds-1.0) > 0.2 {
		t.Fatalf("median ClockSkewSeconds = %+v, want ~1.0", list)
	}
	out = m.enrichDoctor(context.Background(), "node.doctor", json.RawMessage(`{"locale":"en"}`), base)
	var rep struct {
		OK     bool                     `json:"ok"`
		Checks []devicewire.DoctorCheck `json:"checks"`
	}
	if err := json.Unmarshal(out, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.OK || len(rep.Checks) != 2 || rep.Checks[1].Name != "clock-skew" || rep.Checks[1].Status != devicewire.DoctorStatusOK {
		t.Fatalf("expected OK clock-skew check, got %+v", rep)
	}

	// Push 5 samples with -12s skew (> 5s threshold -> Warn with NTP hint in all 3 locales).
	for i := 0; i < 5; i++ {
		mgrNow = mgrNow.Add(10 * time.Second)
		raw, _ := json.Marshal(map[string]any{
			"sample":     proto.MetricSample{T: mgrNow.Add(-12 * time.Second).Unix()},
			"seq":        uint64(10 + i),
			"conn_epoch": uint64(1),
		})
		d.onMetricsForEpoch("box", 1, raw)
	}
	for locale, wantSub := range map[string]string{
		"en":      "NTP",
		"zh-Hans": "NTP",
		"ja":      "NTP",
	} {
		out = m.enrichDoctor(context.Background(), "node.doctor", json.RawMessage(`{"locale":"`+locale+`"}`), base)
		rep.Checks = nil
		if err := json.Unmarshal(out, &rep); err != nil {
			t.Fatal(err)
		}
		if !rep.OK || len(rep.Checks) != 2 {
			t.Fatalf("locale %s: report = %+v", locale, rep)
		}
		chk := rep.Checks[1]
		if chk.Name != "clock-skew" || chk.Status != devicewire.DoctorStatusWarn || !strings.Contains(chk.Detail, "-12.0s") || !strings.Contains(chk.Hint, wantSub) {
			t.Fatalf("locale %s: unexpected clock-skew warn check: %+v", locale, chk)
		}
	}

	// [P2-1] Stale sample (>30s) or advanced activeEpoch suppresses clockSkew and resets skew ring;
	// doctor requires >= 3 samples before warning, averages even sample counts, and avoids "+5.0s exceeds 5s".
	if _, _, ok := d.metrics.clockSkewAt("box", mgrNow.Add(31*time.Second)); ok {
		t.Fatal("stale metrics sample still reported clockSkew")
	}
	d.metrics.onConnect("box", 2)
	if _, _, ok := d.metrics.clockSkew("box"); ok {
		t.Fatal("clockSkew survived activeEpoch advance before new sample arrived")
	}
	// 2 samples of +12s: still OK because count < 3.
	for i := 1; i <= 2; i++ {
		mgrNow = mgrNow.Add(10 * time.Second)
		raw, _ := json.Marshal(map[string]any{"sample": proto.MetricSample{T: mgrNow.Add(12 * time.Second).Unix()}, "seq": uint64(i), "conn_epoch": uint64(2)})
		d.onMetricsForEpoch("box", 2, raw)
	}
	out = m.enrichDoctor(context.Background(), "node.doctor", json.RawMessage(`{"locale":"en"}`), base)
	rep.Checks = nil
	if err := json.Unmarshal(out, &rep); err != nil || len(rep.Checks) != 2 || rep.Checks[1].Status != devicewire.DoctorStatusOK {
		t.Fatalf("expected OK with < 3 samples, got %+v err=%v", rep, err)
	}
	// Even median check (4 samples: +2s, +4s, +8s, +10s -> median average = +6.0s).
	d.metrics.onConnect("box", 3)
	for i, sk := range []time.Duration{2 * time.Second, 10 * time.Second, 4 * time.Second, 8 * time.Second} {
		mgrNow = mgrNow.Add(10 * time.Second)
		raw, _ := json.Marshal(map[string]any{"sample": proto.MetricSample{T: mgrNow.Add(sk).Unix()}, "seq": uint64(i + 1), "conn_epoch": uint64(3)})
		d.onMetricsForEpoch("box", 3, raw)
	}
	if sk, cnt, ok := d.metrics.clockSkew("box"); !ok || cnt != 4 || math.Abs(sk.Seconds()-6.0) > 0.05 {
		t.Fatalf("even-count median skew = (%v, %d, %v), want ~6.0s", sk, cnt, ok)
	}
	// Rounding boundary: 3 samples at +5.02s round to +5.0s -> must stay OK, never warn "+5.0s (exceeds 5s)".
	d.metrics.onConnect("box", 4)
	for i := 1; i <= 3; i++ {
		mgrNow = time.Date(2026, 12, 19, 15, 0, i*10, 0, time.UTC).Add(-20 * time.Millisecond) // T - receivedAt = +5.02s
		raw, _ := json.Marshal(map[string]any{"sample": proto.MetricSample{T: mgrNow.Add(5*time.Second + 20*time.Millisecond).Unix()}, "seq": uint64(i), "conn_epoch": uint64(4)})
		d.onMetricsForEpoch("box", 4, raw)
	}
	out = m.enrichDoctor(context.Background(), "node.doctor", json.RawMessage(`{"locale":"en"}`), base)
	rep.Checks = nil
	if err := json.Unmarshal(out, &rep); err != nil || len(rep.Checks) != 2 || rep.Checks[1].Status != devicewire.DoctorStatusOK {
		t.Fatalf("rounded +5.0s should be OK (not '+5.0s exceeds 5s'), got %+v err=%v", rep, err)
	}
}
