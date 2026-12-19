package nodeclient

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// Permanent worker reports are moved to the local dead-letter directory by
// report_queue.go. Until this file existed that move was only a log line: the
// worker kept reading the bare hub rejection as its tool result and the hub and
// the owner had no signal that a report never reached its supervisor.
//
// The handling here stays in nodeclient on purpose: it needs only the local
// outbox and the node's existing notify path, so the assistant root package
// stays at zero net growth.

// deadLetterEvent is the privacy-minimal diagnostic record appended for every
// report moved to dead-letter. It never stores the report text, evidence or
// arguments: the dead-letter JSON file already holds the full record for the
// machine owner. The reason is the hub's own rejection text, clipped.
type deadLetterEvent struct {
	At         time.Time `json:"at"`
	ReportID   string    `json:"report_id,omitempty"`
	TodoID     string    `json:"todo_id,omitempty"`
	ReportKind string    `json:"report_kind,omitempty"`
	Class      string    `json:"rejection_class"`
	Reason     string    `json:"reason,omitempty"`
	Notify     string    `json:"notify"`
}

// deadLetterAlert is the owner-visible signal for one new dead-letter move.
// Title/Body are rendered in the owner's terminal language by buildDeadLetterAlert.
type deadLetterAlert struct {
	Title    string
	Body     string
	Pane     string
	ReportID string
	Class    string
}

// buildDeadLetterAlert renders the owner-facing notification through the hub
// i18n catalog (en / zh-Hans / ja). The short-lived CLI/MCP process has no hub
// setting in context, so it uses the terminal language, the same source
// `personad` commands use for their own output. Placeholders are IDs only;
// report text and rejection reasons never enter the notification.
func buildDeadLetterAlert(r Request, m deadLetterReportMeta, class, reportID string) deadLetterAlert {
	lang := i18n.Terminal()
	causeKey := map[string]string{
		deadLetterClassDeliveryPR:  "node-report-deadletter.cause_delivery_pr",
		deadLetterClassCriterionPR: "node-report-deadletter.cause_pr_artifact",
		deadLetterClassOther:       "node-report-deadletter.cause_arguments",
	}[class]
	body := i18n.T(lang, "node-report-deadletter.body", i18n.Args{"cause": i18n.T(lang, causeKey)})
	if m.TodoID != "" {
		body += i18n.T(lang, "node-report-deadletter.task_suffix", i18n.Args{"todo": m.TodoID})
	}
	if reportID != "" {
		body += i18n.T(lang, "node-report-deadletter.report_suffix", i18n.Args{"report": reportID})
	}
	return deadLetterAlert{
		Title:    i18n.T(lang, "node-report-deadletter.title"),
		Body:     body,
		Pane:     r.Pane,
		ReportID: reportID,
		Class:    class,
	}
}

// Ledger notify outcomes. "sent" means the hub accepted and delivered to at
// least one live target; "skipped" means the hub took the request but did not
// deliver (muted, held, no reachable device); "queued" means the node spooled
// it for a later reconnect; "failed" is a transport/node/hub error.
const (
	deadLetterNotifySent    = "sent"
	deadLetterNotifySkipped = "skipped"
	deadLetterNotifyQueued  = "queued"
	deadLetterNotifyFailed  = "failed"
)

// deadLetterAlertFunc delivers one alert and reports the honest outcome for the
// ledger. Tests replace it; production dials the local node's notify endpoint
// through the same transport as `personad notify`. Best effort: an undelivered
// alert is recorded in the diagnostic ledger but never changes the report result.
var deadLetterAlertFunc = defaultDeadLetterAlert

func defaultDeadLetterAlert(a deadLetterAlert) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rep, err := NotifyNode(ctx, DialInterruptible, NotifyRequest{
		Title:     a.Title,
		Body:      a.Body,
		Error:     true,
		PushLevel: "P1",
	}, a.Pane)
	return deadLetterNotifyStatus(rep, err)
}

// deadLetterNotifyStatus maps the node/hub reply to the ledger outcome. A reply
// with Sent=false is not a sent notification even when no transport error
// occurred (muted sessions, held pushes, no device), so the ledger must not
// claim delivery.
func deadLetterNotifyStatus(rep NotifyReply, err error) (string, error) {
	if err != nil {
		return deadLetterNotifyFailed, err
	}
	if rep.Error != "" {
		return deadLetterNotifyFailed, errors.New(rep.Error)
	}
	switch {
	case rep.Sent:
		return deadLetterNotifySent, nil
	case rep.Queued:
		return deadLetterNotifyQueued, nil
	default:
		return deadLetterNotifySkipped, nil
	}
}

// deadLetterClass values name the actionable rejection family.
const (
	deadLetterClassDeliveryPR  = "delivery_pr"
	deadLetterClassCriterionPR = "criterion_pr_artifact"
	deadLetterClassOther       = "other"
)

// deadLetterPRArtifactRe matches the stable artifact-kind marker the hub wraps
// every criterion artifact validation error with:
// "criteria[1].artifacts[0] (pr): ...". The kind in parentheses is authoritative;
// matching every "artifacts[" would misdirect file/image/url/deploy failures.
var deadLetterPRArtifactRe = lazyre.New(`artifacts\[\d+\]\s*\(pr\)`)

// classifyDeadLetterRefusal maps the hub's rejection text to the correction the
// worker should make. The strings match the stable validation messages raised
// by the task runtime and criterion artifact checks. The hub remains the
// authoritative validator; this class only selects which correction hint to
// show, so it matches the stable "(pr)" kind marker and PR-only messages.
func classifyDeadLetterRefusal(reason string) string {
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "delivery_pr") || strings.Contains(lower, "delivery pr"):
		return deadLetterClassDeliveryPR
	case deadLetterPRArtifactRe.MatchString(reason) ||
		strings.Contains(lower, "pull-request url required") ||
		strings.Contains(lower, "head_oid required"):
		return deadLetterClassCriterionPR
	default:
		return deadLetterClassOther
	}
}

// deadLetterGuidance returns the concrete correction path for a rejection class.
func deadLetterGuidance(class string) string {
	switch class {
	case deadLetterClassDeliveryPR:
		return "delivery_pr accepts only the full URL of this task's own bound delivery pull request, " +
			"which the hub can verify. A merge request on another code host, an unbound link, or a link " +
			"without an observed head commit is rejected. If this link is evidence rather than the task's " +
			"delivery PR, omit delivery_pr and put the link in evidence instead."
	case deadLetterClassCriterionPR:
		return "A criteria artifact of kind \"pr\" must be a full GitHub pull-request URL with a resolvable " +
			"head_oid. A merge request on another code host is not accepted as a pr artifact. Put that link " +
			"in the report evidence or as a kind \"url\" artifact, and resubmit the report."
	default:
		return "Read the original rejection below, correct the report arguments, and call " +
			"report_to_supervisor again. The rejected report is not retried automatically."
	}
}

// deadLetterRefusalText turns the hub's permanent rejection into an explicit
// "not delivered" result with the correction path. It is prepended to the
// original text so repair commands emitted by the hub stay available.
func deadLetterRefusalText(original string, r Request) string {
	class := classifyDeadLetterRefusal(original)
	var b strings.Builder
	b.WriteString("Your report_to_supervisor call was permanently rejected by the hub and was NOT received " +
		"by your supervisor. The report has been moved to the local dead-letter queue and will not be " +
		"retried automatically; do not treat it as delivered or wait for an answer from this report.\n")
	b.WriteString(deadLetterGuidance(class))
	b.WriteString("\nCorrect the report and call report_to_supervisor again, or tell your supervisor through " +
		"your normal conversation if you cannot resubmit it.")
	if trimmed := strings.TrimSpace(original); trimmed != "" {
		b.WriteString("\n\nOriginal hub rejection:\n")
		b.WriteString(trimmed)
	}
	return b.String()
}

// permanentRefusalResult rebuilds the tool result with the actionable text while
// preserving the error flag and error kind used by CLI exit codes.
func permanentRefusalResult(line []byte, r Request) []byte {
	var res proto.ToolResult
	if err := json.Unmarshal(line, &res); err != nil || len(res.Content) == 0 {
		res = proto.TextResult(string(line), true)
	}
	res.IsError = true
	res.Content[0].Text = deadLetterRefusalText(res.Content[0].Text, r)
	raw, err := json.Marshal(res)
	if err != nil {
		fallback, _ := json.Marshal(proto.TextResult(deadLetterRefusalText(string(line), r), true))
		return fallback
	}
	return raw
}

// deadLetterReportMeta is the minimal identity extracted from a spooled report.
type deadLetterReportMeta struct {
	ReportID string `json:"report_id"`
	TodoID   string `json:"report_todo_id"`
	Kind     string `json:"kind"`
}

func deadLetterReportMetaOf(r Request) deadLetterReportMeta {
	var m deadLetterReportMeta
	_ = json.Unmarshal(r.Args, &m)
	return m
}

// deadLetterLedgerPath is the append-only diagnostic ledger inside the outbox.
// It is owned by the machine user like the spool itself; its .jsonl suffix is
// ignored by the .json-only replay scan.
func deadLetterLedgerPath() string {
	return filepath.Join(ReportQueuePath(), "dead-letter-events.jsonl")
}

// appendDeadLetterLedger records one privacy-minimal event. Ledger failure must
// not roll back the dead-letter move: the report is already safely retained.
func appendDeadLetterLedger(ev deadLetterEvent) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	path := deadLetterLedgerPath()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		log.Printf("worker report dead-letter ledger: %v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		log.Printf("worker report dead-letter ledger write: %v", err)
	}
}

// notifyDeadLetter sends the owner-visible alert. It never includes the
// rejection reason or report content, which may carry private host names or
// local paths; the dead-letter file and ledger hold the machine-local detail.
// It returns the ledger outcome (sent/queued/skipped/failed).
func notifyDeadLetter(r Request, m deadLetterReportMeta, class, reportID string) string {
	id := reportID
	if id == "" {
		id = m.ReportID
	}
	alert := buildDeadLetterAlert(r, m, class, id)
	status, err := deadLetterAlertFunc(alert)
	if err != nil {
		// The ledger still records the move; a disconnected node is retried by the
		// operator/inspection path rather than by spamming pushes.
		log.Printf("worker report %s: dead-letter alert could not be delivered: %v", id, err)
		if status == "" {
			return deadLetterNotifyFailed
		}
	}
	return status
}

// recordDeadLetter handles observability for one report that was just moved.
// moved is true only when this call performed the rename; a concurrent winner
// already moved the file, so this call must not alert or ledger a second event.
func recordDeadLetter(r Request, path string, refusal []byte, moved bool) {
	if !moved {
		return
	}
	var res proto.ToolResult
	reason := ""
	if json.Unmarshal(refusal, &res) == nil && len(res.Content) > 0 {
		reason = res.Content[0].Text
	}
	class := classifyDeadLetterRefusal(reason)
	m := deadLetterReportMetaOf(r)
	reportID := m.ReportID
	if reportID == "" {
		reportID = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	ev := deadLetterEvent{
		At:         time.Now().UTC(),
		ReportID:   reportID,
		TodoID:     m.TodoID,
		ReportKind: m.Kind,
		Class:      class,
		Reason:     clipDeadLetterReason(reason),
	}
	ev.Notify = notifyDeadLetter(r, m, class, reportID)
	appendDeadLetterLedger(ev)
}

// deadLetterURLRe matches http(s) URLs so the ledger index never persists a
// host name (which may be a private code host) or path that the dead-letter
// record itself holds for the machine owner.
var deadLetterURLRe = lazyre.New(`https?://[^\s"'<>]+`)

// clipDeadLetterReason bounds the local ledger entry and redacts URLs. The full
// rejection stays in the tool result and the dead-letter record; the ledger is
// an index only.
func clipDeadLetterReason(reason string) string {
	reason = strings.TrimSpace(reason)
	reason = deadLetterURLRe.ReplaceAllString(reason, "<url>")
	const max = 500
	if len(reason) > max {
		return reason[:max]
	}
	return reason
}
