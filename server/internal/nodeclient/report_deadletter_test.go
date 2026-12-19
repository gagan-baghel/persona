package nodeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestDeadLetterRefusalTextIsActionable(t *testing.T) {
	original := "criteria[2].artifacts[0] (pr): artifacts: pull-request URL required"
	got := deadLetterRefusalText(original, Request{})
	for _, want := range []string{
		"NOT received",
		"dead-letter",
		"report_to_supervisor",
		"resubmit",
		original,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("guidance missing %q:\n%s", want, got)
		}
	}
}

func TestClassifyDeadLetterRefusal(t *testing.T) {
	cases := map[string]string{
		"delivery_pr needs a bound delivery link":                              deadLetterClassDeliveryPR,
		"runtime delivery association: delivery_pr is recorded as a reference": deadLetterClassDeliveryPR,
		"criteria[1].artifacts[0] (pr): artifacts: pull-request URL required":  deadLetterClassCriterionPR,
		"artifacts: head_oid required when no PR head has been observed":       deadLetterClassCriterionPR,
		"kind must be progress, question, blocked or done":                     deadLetterClassOther,
		// Non-PR artifact kinds must not receive PR-specific guidance (review P2).
		"criteria[1].artifacts[0] (file): absolute file path required":         deadLetterClassOther,
		"criteria[2].artifacts[1] (image): absolute file path required":        deadLetterClassOther,
		"criteria[0].artifacts[0] (url): URL required":                         deadLetterClassOther,
		"criteria[3].artifacts[0] (deploy): checked deployment build required": deadLetterClassOther,
	}
	for reason, want := range cases {
		if got := classifyDeadLetterRefusal(reason); got != want {
			t.Fatalf("classify(%q) = %q, want %q", reason, got, want)
		}
	}
}

func TestDeadLetterNotifyStatus(t *testing.T) {
	cases := []struct {
		rep  NotifyReply
		err  error
		want string
	}{
		{NotifyReply{Sent: true}, nil, deadLetterNotifySent},
		{NotifyReply{Sent: false, Reason: "muted"}, nil, deadLetterNotifySkipped},
		{NotifyReply{Queued: true}, nil, deadLetterNotifyQueued},
		{NotifyReply{Error: "hub down"}, errors.New("hub down"), deadLetterNotifyFailed},
		{NotifyReply{}, errors.New("no node"), deadLetterNotifyFailed},
	}
	for _, c := range cases {
		got, _ := deadLetterNotifyStatus(c.rep, c.err)
		if got != c.want {
			t.Fatalf("status(%+v,%v) = %q, want %q", c.rep, c.err, got, c.want)
		}
	}
}

// TestDeadLetterPermanentRefusalIsVisible is the F3 regression: a permanently
// refused worker report must (1) tell the worker plainly it never reached the
// supervisor with a correction path, (2) raise exactly one hub notification,
// and (3) leave a privacy-minimal ledger entry. Replay must not alert again.
func TestDeadLetterPermanentRefusalIsVisible(t *testing.T) {
	t.Setenv("PERSONA_HOME", t.TempDir())

	var alerts []deadLetterAlert
	oldAlert := deadLetterAlertFunc
	deadLetterAlertFunc = func(a deadLetterAlert) (string, error) {
		alerts = append(alerts, a)
		return deadLetterNotifySent, nil
	}
	t.Cleanup(func() { deadLetterAlertFunc = oldAlert })

	reason := "criteria[2].artifacts[0] (pr): artifacts: pull-request URL required"
	refusal, _ := json.Marshal(proto.TextResult(reason, true))
	req := Request{
		Name:          "report_to_supervisor",
		CodexThreadID: "thread",
		Pane:          "pane-1",
		Args:          json.RawMessage(`{"kind":"done","text":"SECRET-REPORT-BODY-XYZ","report_todo_id":"todo_123"}`),
	}
	line, err := DurableReportCall(t.Context(), req, func(context.Context, any) ([]byte, error) {
		return refusal, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var res proto.ToolResult
	if json.Unmarshal(line, &res) != nil || !res.IsError || len(res.Content) == 0 {
		t.Fatalf("expected permanent error result, got %s", line)
	}
	text := res.Content[0].Text
	for _, want := range []string{"NOT received by your supervisor", "dead-letter queue", "report_to_supervisor", reason} {
		if !strings.Contains(text, want) {
			t.Fatalf("worker result missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "SECRET-REPORT-BODY-XYZ") {
		t.Fatal("worker result must not fabricate the report body")
	}

	entries, err := os.ReadDir(filepath.Join(ReportQueuePath(), "dead-letter"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("dead-letter entries = %v, err = %v", entries, err)
	}
	if len(alerts) != 1 {
		t.Fatalf("alerts = %d, want 1", len(alerts))
	}
	alert := alerts[0]
	if alert.Class != deadLetterClassCriterionPR || alert.Pane != "pane-1" {
		t.Fatalf("unexpected alert: %+v", alert)
	}
	for _, leak := range []string{"SECRET-REPORT-BODY-XYZ", reason} {
		if strings.Contains(alert.Body, leak) || strings.Contains(alert.Title, leak) {
			t.Fatalf("alert leaks detail %q: %+v", leak, alert)
		}
	}

	ledgerRaw, err := os.ReadFile(deadLetterLedgerPath())
	if err != nil {
		t.Fatalf("ledger missing: %v", err)
	}
	var ev deadLetterEvent
	if err := json.Unmarshal(bytes.TrimSpace(ledgerRaw), &ev); err != nil {
		t.Fatalf("ledger entry not JSON: %v", err)
	}
	if ev.Class != deadLetterClassCriterionPR || ev.TodoID != "todo_123" || ev.Notify != "sent" {
		t.Fatalf("unexpected ledger event: %+v", ev)
	}

	// The ledger is an index: a URL inside the rejection must be redacted so a
	// private code host never lands in the diagnostic log.
	redacted := clipDeadLetterReason("rejected https://code.example.test/team/repo/mr/9 and more")
	if strings.Contains(redacted, "code.example.test") || !strings.Contains(redacted, "<url>") {
		t.Fatalf("ledger reason not URL-redacted: %q", redacted)
	}

	// The record is already out of the pending directory: replay must not move
	// or alert it a second time.
	if err := ReplayReports(t.Context(), func(context.Context, any) ([]byte, error) {
		t.Fatal("replay must not deliver a dead-lettered report")
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 {
		t.Fatalf("replay raised %d alerts, want exactly 1", len(alerts))
	}
}

// TestDeadLetterAlertFailureDoesNotChangeResult keeps the worker result intact
// when the hub notification cannot be sent.
func TestDeadLetterAlertLocalizedByTerminalLanguage(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Setenv("PERSONA_LANG", lang)
			m := deadLetterReportMeta{ReportID: "r1", TodoID: "todo_1", Kind: "done"}
			a := buildDeadLetterAlert(Request{Pane: "p"}, m, deadLetterClassDeliveryPR, "r1")
			if a.Title == "" || strings.Contains(a.Title, "node-report-deadletter") {
				t.Fatalf("title not localized (%s): %q", lang, a.Title)
			}
			if !strings.Contains(a.Body, "todo_1") || !strings.Contains(a.Body, "r1") {
				t.Fatalf("body missing IDs: %q", a.Body)
			}
			switch lang {
			case "zh-Hans":
				if !strings.Contains(a.Title, "主管") {
					t.Fatalf("zh title not translated: %q", a.Title)
				}
			case "ja":
				if !strings.Contains(a.Title, "監督者") {
					t.Fatalf("ja title not translated: %q", a.Title)
				}
			}
		})
	}
}

// TestDeadLetterSkippedAlertIsLedgeredNotSent covers review P2: a hub reply
// with Sent=false (muted/held/no device) must be recorded as skipped.
func TestDeadLetterSkippedAlertIsLedgeredNotSent(t *testing.T) {
	t.Setenv("PERSONA_HOME", t.TempDir())
	oldAlert := deadLetterAlertFunc
	deadLetterAlertFunc = func(deadLetterAlert) (string, error) { return deadLetterNotifySkipped, nil }
	t.Cleanup(func() { deadLetterAlertFunc = oldAlert })

	refusal, _ := json.Marshal(proto.TextResult("kind must be progress", true))
	req := Request{Name: "report_to_supervisor", CodexThreadID: "thread",
		Args: json.RawMessage(`{"kind":"progress","text":"x"}`)}
	if _, err := DurableReportCall(t.Context(), req, func(context.Context, any) ([]byte, error) { return refusal, nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(deadLetterLedgerPath())
	if err != nil {
		t.Fatal(err)
	}
	var ev deadLetterEvent
	if err := json.Unmarshal(bytes.TrimSpace(raw), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Notify != deadLetterNotifySkipped {
		t.Fatalf("Notify = %q, want %q", ev.Notify, deadLetterNotifySkipped)
	}
}

func TestDeadLetterAlertFailureDoesNotChangeResult(t *testing.T) {
	t.Setenv("PERSONA_HOME", t.TempDir())
	oldAlert := deadLetterAlertFunc
	deadLetterAlertFunc = func(deadLetterAlert) (string, error) {
		return deadLetterNotifyFailed, errors.New("node gone")
	}
	t.Cleanup(func() { deadLetterAlertFunc = oldAlert })

	refusal, _ := json.Marshal(proto.TextResult("delivery_pr needs a bound delivery link", true))
	req := Request{Name: "report_to_supervisor", CodexThreadID: "thread",
		Args: json.RawMessage(`{"kind":"progress","text":"x","delivery_pr":"https://example.invalid/mr/1"}`)}
	line, err := DurableReportCall(t.Context(), req, func(context.Context, any) ([]byte, error) { return refusal, nil })
	if err != nil {
		t.Fatal(err)
	}
	var res proto.ToolResult
	if json.Unmarshal(line, &res) != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "NOT received") {
		t.Fatalf("result lost actionable refusal after alert failure: %s", line)
	}
	if _, err := os.Stat(filepath.Join(ReportQueuePath(), "dead-letter")); err != nil {
		t.Fatalf("dead-letter move must still happen: %v", err)
	}
}
