package assistant

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
)

func (s *Service) budgetRelayEvent(ctx context.Context, machine, to, onceID string, msg relayMsg) (text string, spilled bool, err error) {
	words := s.quoteWords(ctx, msg.Quote)
	text = relayDeliveryText(msg, words)
	if msg.Owner || msg.ApprovalResultMarker != "" || msg.Card != "" || msg.Interject {
		return text, false, nil
	}
	switch msg.Tool {
	case "conversation_send", "conversation_new":
		body, err := s.budgetSystemEvent(ctx, machine, to, s.relaySystemEvent(ctx, onceID, msg))
		if err != nil || body == msg.Text {
			return text, false, err
		}
		msg.Text = body
		return relayDeliveryText(msg, words), true, nil
	case superviseTool, noticeTool:
		if len(text) <= eventFYIBytes {
			return text, false, nil
		}
		return s.budgetSupervisionEvent(ctx, machine, to, onceID, msg, text, prompts.SupervisionEventHeader(text))
	default:
		return text, false, nil
	}
}

func (s *Service) relaySystemEvent(ctx context.Context, key string, msg relayMsg) systemEvent {
	budget := eventRelayBytes
	if msg.Quote != nil {
		budget = eventActionBytes // The separately verified quote is rendered in full.
	}
	event := systemEvent{budget: budget, key: key, title: msg.FromTitle, source: msg.From, status: "relayed", payload: msg.Text}
	if len(msg.Text) > budget {
		event.link = sessionLink(s.webBase(ctx), "", msg.From, true)
	}
	return event
}

func (s *Service) budgetSupervisionEvent(ctx context.Context, machine, to, onceID string, msg relayMsg, text, header string) (string, bool, error) {
	if header == "" {
		return text, false, nil
	}
	budget := eventSupervisionBytes
	if in := prompts.ParseInjected(header); in != nil && in.Level == supervisionInfo {
		budget = eventFYIBytes
	}
	if len(text) <= budget {
		return text, false, nil
	}
	signals, known := decodeDigestSignals(msg.Signals)
	// A question, choice or owner answer can occur anywhere in the digest.
	// Keep the entire actionable digest inline, including older queued text
	// whose signals do not identify which parts are required.
	if msg.ReportKind == upReportQuestion || msg.ReportKind == upReportBlocked || slices.ContainsFunc(signals, supervisionEventActionable) ||
		!known && msg.ReportKind == "" {
		return text, false, nil
	}
	title, link, status := msg.Title, "", msg.ReportKind
	if len(signals) == 1 {
		g := signals[0]
		if t, ok := s.todoNow(g.Todo); ok {
			title, link = t.Title, todoLink(s.webBase(ctx), t.ID)
		}
		status = firstNonEmpty(g.Report, g.Kind)
	}
	if title == "" {
		title, _, _ = strings.Cut(header, "\n")
	}
	body, err := s.budgetSystemEvent(ctx, machine, to, systemEvent{
		budget: budget, key: onceID, title: title, source: "supervision", status: firstNonEmpty(status, "update"),
		link: link, payload: text, excerpt: strings.TrimSpace(strings.TrimPrefix(text, header)),
	})
	if err != nil || body == text {
		return text, false, err
	}
	return header + "\n\n" + body, true, nil
}

func supervisionEventActionable(g superviseSignal) bool {
	switch g.Kind {
	case sigNeedsYou, sigAsk, sigEscalated, sigDecide, sigRecheck, sigUndecidable, sigOwnerCannot, sigCardlessWait,
		sigDecisionReply, sigOwnerPresent, sigDeliveryHold, sigParkDecided, sigOwnerWords:
		return true
	case sigCheck:
		return g.Report == checkDecidedReport
	case sigReport:
		return g.Report == upReportQuestion || g.Report == upReportBlocked
	}
	return false
}
