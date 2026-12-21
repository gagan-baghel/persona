package inboxrun

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Regression tests for the four findings in the ARK review of fe725584945a
// (the review that preceded the squash merge of #32859 into c1a6254442d0).

// TestRunExecutableHardTimeoutSurvivesHeldPipe locks the promise that a hard
// timeout returns even when the direct command exits and a background helper
// keeps inheriting the stdout pipe open. cmd.Cancel must kill the whole group
// and WaitDelay must bound pipe draining.
func TestRunExecutableHardTimeoutSurvivesHeldPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell holder script is unix-only; the Windows path is covered by cross-build")
	}
	// The shell exits immediately; the background sleeper keeps stdout's write
	// end open for much longer than the timeout. The call must return within
	// the timeout plus a small WaitDelay, never wait for the holder to exit.
	path := writeExec(t, "holder.sh", "sleep 8 &\nexit 0\n")
	done := make(chan Result, 1)
	start := time.Now()
	go func() {
		done <- RunExecutable(context.Background(), path, nil, nil, 200*time.Millisecond)
	}()
	select {
	case res := <-done:
		if !res.TimedOut {
			t.Fatalf("expected TimedOut when a helper holds the pipe, got exit=%d err=%q", res.ExitCode, res.Stderr)
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Fatalf("timeout path took %s, want bounded by timeout + WaitDelay", d)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("RunExecutable outlasted the hard timeout: Wait blocked on an inherited open pipe")
	}
}

// TestRunExecutableHelperHoldingPipeAfterCleanExitIsNotAFailure: the direct
// command can exit 0 within its deadline while a detached helper keeps the
// pipes open past WaitDelay. Wait must not turn that into exit -1; the leader's
// exit status is the result (mirrors extension.endGroup's ErrWaitDelay rule).
func TestRunExecutableHelperHoldingPipeAfterCleanExitIsNotAFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell holder script is unix-only; Windows covered by cross-build")
	}
	// Helper lives 3 s; WaitDelay is 1 s, so Wait returns ErrWaitDelay while the
	// leader already exited 0 and the capture is complete.
	path := writeExec(t, "holder-clean.sh", "sleep 3 &\nexit 0\n")
	res := RunExecutable(context.Background(), path, nil, nil, 5*time.Second)
	if res.TimedOut {
		t.Fatalf("leader exited cleanly within deadline; got TimedOut")
	}
	if res.ExitCode != 0 {
		t.Fatalf("helper-held pipe must not become a failure, got exit=%d stderr=%q", res.ExitCode, res.Stderr)
	}
}

// TestParseVerdictSkipsJsonLogObjectsWithoutAction: a JSON log line before the
// real verdict must not terminate the scan and discard the verdict.
func TestParseVerdictSkipsJsonLogObjectsWithoutAction(t *testing.T) {
	out := "{\"level\":\"info\",\"msg\":\"starting\"}\n{\"action\":\"done\",\"note\":\"merged\"}\n"
	v, err := ParseVerdict(out)
	if err != nil {
		t.Fatalf("verdict after a JSON log object: %v", err)
	}
	if v.Action != VerdictDone || v.Note != "merged" {
		t.Fatalf("wrong verdict: %+v", v)
	}
}

// TestParseLinesKeepsRecordsAfterLongLine: an over-long free-text line is
// clipped to the record limit, not allowed to end the scanner and drop every
// record that follows it.
func TestParseLinesKeepsRecordsAfterLongLine(t *testing.T) {
	long := strings.Repeat("x", MaxRecordBytes*2+100)
	out := "first\n" + long + "\nsecond-after\n"
	recs, err := ParseOutput(FormatLines, out)
	if err != nil {
		t.Fatalf("long line must not fail the whole lines parse: %v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("expected 3 records (long line retained/clipped), got %d: %+v", len(recs), recs)
	}
	if recs[0].Title != "first" || recs[2].Title != "second-after" {
		t.Fatalf("records around the long line lost: %+v", recs)
	}
	if len(recs[1].Body) != MaxRecordBytes {
		t.Fatalf("long line should be clipped to %d bytes, got %d", MaxRecordBytes, len(recs[1].Body))
	}
}

// TestParseLinesReportsUnboundedScannerError: a line beyond the scanner's hard
// ceiling is an error, never a silently truncated success. Real command output
// cannot reach this because RunExecutable caps capture at MaxOutputBytes.
func TestParseLinesReportsUnboundedScannerError(t *testing.T) {
	huge := strings.Repeat("y", lineScanMax+1)
	if _, err := ParseOutput(FormatLines, "before\n"+huge+"\nafter\n"); err == nil {
		t.Fatal("line beyond the scanner ceiling must return an error")
	}
}

// TestRunSourceClipsSuccessfulLargeStderrAuditDetail: exit 0 with a large
// stderr blob must still be clipped to the 512-byte audit detail bound.
func TestRunSourceClipsSuccessfulLargeStderrAuditDetail(t *testing.T) {
	host := &fakeRunHost{kv: &memKV{m: map[string]any{}}, exists: map[string]bool{}}
	r := NewRunner(host)
	bigErr := writeExec(t, "bigerr.sh", "head -c 10000 /dev/zero | tr '\\0' 'x' >&2\n")
	cfg := Config{Enabled: true, Sources: []CommandSource{{
		ID: "s-bigerr", Name: "n", Enabled: true, Command: bigErr,
		IntervalSeconds: 60, TimeoutSeconds: 10, Format: FormatLines, Tier: TierAction,
	}}}
	r.RunSource(context.Background(), cfg, cfg.Sources[0])
	audit, err := LoadAudit(context.Background(), host.kv)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit.Entries) == 0 {
		t.Fatal("expected a source_run audit entry")
	}
	detail := audit.Entries[0].Detail
	if len(detail) > 512 {
		t.Fatalf("successful-run audit detail not clipped: %d bytes", len(detail))
	}
}
