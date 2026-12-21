package agy_test

// Property tests for the W9-A3 state-machine cores moved into agentexec/agy:
// idle retry backoff and unreadable-session classification, background
// reconciliation invariants over generated transcript steps, and model/effort
// switch confirmation. They use no time.Sleep and run with a small check
// budget so -race stays fast.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	agytranscript "github.com/nwverse/persona/server/internal/agentexec/agy/transcript"
	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

func TestRapidIdleRetryDelayMonotonicAndCapped(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		failures := rapid.IntRange(0, 20).Draw(t, "failures")
		d := agy.RetryDelay(failures)
		if d < agy.RetryCooldown {
			t.Fatalf("delay %s below base %s for %d failures", d, agy.RetryCooldown, failures)
		}
		if d > agy.RetryCooldownMax {
			t.Fatalf("delay %s above cap %s for %d failures", d, agy.RetryCooldownMax, failures)
		}
		if failures > 1 && d < agy.RetryDelay(failures-1) {
			t.Fatalf("backoff decreased: %d failures=%s vs %d=%s", failures, d, failures-1, agy.RetryDelay(failures-1))
		}
	})
}

func TestRapidUnreadableClassification(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		phrase := rapid.SampledFrom([]string{
			"Failed to read session abc",
			"session_unreadable",
			"InvalidSession",
			"invalid session state",
			"Antigravity conversation not found",
			"Antigravity session is closed",
			"conversation not found",
			"session not found",
			"",
			"all good",
			"rate limited",
		}).Draw(t, "msg")
		got := agy.UnreadableMessage(phrase)
		want := strings.Contains(strings.ToLower(phrase), "failed to read session") ||
			strings.Contains(strings.ToLower(phrase), "session_unreadable") ||
			strings.Contains(strings.ToLower(phrase), "invalidsession") ||
			strings.Contains(strings.ToLower(phrase), "invalid session") ||
			strings.Contains(strings.ToLower(phrase), "antigravity conversation not found") ||
			strings.Contains(strings.ToLower(phrase), "antigravity session is closed") ||
			strings.Contains(strings.ToLower(phrase), "conversation not found") ||
			strings.Contains(strings.ToLower(phrase), "session not found")
		if got != want {
			t.Fatalf("UnreadableMessage(%q)=%v want %v", phrase, got, want)
		}
		if agy.UnreadableError(nil) {
			t.Fatal("nil error must not be unreadable")
		}
	})
}

func TestRapidRowSafeIdleInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		row := proto.Session{
			SessionID:           rapid.StringMatching(`[a-z0-9-]{1,12}`).Draw(t, "id"),
			Archived:            rapid.Bool().Draw(t, "archived"),
			IsSubagent:          rapid.Bool().Draw(t, "sub"),
			Starting:            rapid.Bool().Draw(t, "starting"),
			Status:              rapid.SampledFrom([]string{proto.StatusIdle, proto.StatusDone, proto.StatusWorking, proto.StatusOffline}).Draw(t, "status"),
			State:               rapid.SampledFrom([]string{"", proto.StateWorking, proto.StateNeedsYou}).Draw(t, "state"),
			PendingInteractions: rapid.IntRange(0, 3).Draw(t, "pending"),
			BackgroundWorking:   rapid.Bool().Draw(t, "bgworking"),
		}
		safe := agy.RowSafeIdle(row)
		// A safe row must be an idle/done, non-archived, non-subagent session with
		// no pending/background/working state.
		if safe {
			if row.Archived || row.IsSubagent || row.Starting || row.StartError != "" ||
				(row.Status != proto.StatusIdle && row.Status != proto.StatusDone) ||
				(row.State == proto.StateWorking || row.State == proto.StateNeedsYou) ||
				row.PendingInteractions > 0 || row.BackgroundWorking {
				t.Fatalf("RowSafeIdle accepted an unsafe row: %+v", row)
			}
		}
		// Empty id is never safe.
		if agy.RowSafeIdle(proto.Session{}) {
			t.Fatal("empty session is not safe-idle")
		}
	})
}

// genTaskStep builds a GENERIC start step for task n with the given status.
func genTaskStep(index int, status, started, description string) string {
	content := "Created At: " + started + "\n" +
		"Tool is running as a background task with task id: conv/task-" + itoa(index) + "\n" +
		"Task Description: " + description
	b, _ := json.Marshal(map[string]any{
		"step_index": index, "type": "GENERIC", "status": status,
		"created_at": started, "content": content,
	})
	return string(b) + "\n"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestRapidBackgroundReconcileInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		const conv = "conv"
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		nTasks := rapid.IntRange(1, 5).Draw(t, "ntasks")
		var transcript strings.Builder
		started := now.Add(-time.Hour).Format(time.RFC3339Nano)
		for i := 1; i <= nTasks; i++ {
			status := rapid.SampledFrom([]string{"RUNNING", "DONE", "ERROR"}).Draw(t, "status"+itoa(i))
			desc := rapid.SampledFrom([]string{"run_command echo hi", "Cron: */5 * * * * poll", "Timer: 60s"}).Draw(t, "desc"+itoa(i))
			transcript.WriteString(genTaskStep(i, status, started, desc))
		}
		steps, _ := agytranscript.ParseSteps([]byte(transcript.String()), conv)
		tasks := agy.BackgroundAt(steps, conv, "", nil, now)

		running, ended := tasks.Running(), tasks.Ended()
		// No task appears in both buckets.
		seen := map[proto.BackgroundTaskID]bool{}
		for _, task := range running {
			if seen[task.ID] {
				t.Fatalf("duplicate running task %s", task.ID)
			}
			seen[task.ID] = true
			if task.Status != "" {
				t.Fatalf("running task %s carries terminal status %q", task.ID, task.Status)
			}
		}
		for _, task := range ended {
			if seen[task.ID] {
				t.Fatalf("task %s both running and ended", task.ID)
			}
			seen[task.ID] = true
			if task.EndedAt == nil {
				t.Fatalf("ended task %s has no EndedAt", task.ID)
			}
		}
		// Total retained never exceeds the running cap plus the ended limit.
		if len(running) > agy.BackgroundMaxRunning {
			t.Fatalf("running %d > cap %d", len(running), agy.BackgroundMaxRunning)
		}
		if len(ended) > 20 {
			t.Fatalf("ended %d > limit 20", len(ended))
		}
		// Every retained id is own-conversation qualified.
		for id := range seen {
			if !strings.HasPrefix(string(id), conv+"/task-") {
				t.Fatalf("foreign task id retained: %s", id)
			}
		}
	})
}

func TestRapidModelSwitchOutcome(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		model := rapid.StringMatching(`[a-z0-9-]{1,10}`).Draw(t, "model")
		delta := rapid.SampledFrom([]string{
			"Model set to " + model,
			"Model already set to " + model,
			"invalid model " + model,
			"",
			"some unrelated output",
		}).Draw(t, "delta")
		err := agy.ModelOutcome(delta, model)
		switch {
		case strings.Contains(delta, "Model set to") || strings.Contains(delta, "Model already set to"):
			if err != nil {
				t.Fatalf("confirmation delta %q produced %v", delta, err)
			}
		case strings.Contains(strings.ToLower(delta), "invalid model"):
			if err == nil || agy.IsSwitchUnconfirmed(err) {
				t.Fatalf("rejection delta %q must be a hard error, got %v", delta, err)
			}
		default:
			if !agy.IsSwitchUnconfirmed(err) {
				t.Fatalf("ambiguous delta %q must be unconfirmed, got %v", delta, err)
			}
		}
	})
}

func TestRapidQueuePreviewMatching(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		full := rapid.StringMatching(`[a-z ]{3,30}`).Draw(t, "full")
		if strings.TrimSpace(full) == "" {
			return
		}
		// A prefix (possibly truncated) of the normalized full text must match.
		fields := strings.Fields(full)
		if len(fields) == 0 {
			return
		}
		prefix := fields[0]
		if !agy.PreviewMatchesText(prefix, full) {
			t.Fatalf("prefix %q did not match full %q", prefix, full)
		}
		// Empty preview never matches.
		if agy.PreviewMatchesText("...", full) {
			t.Fatal("truncation-only preview must not match")
		}
	})
}
