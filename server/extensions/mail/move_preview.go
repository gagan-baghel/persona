package mail

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

// PreparedMove pins the previewed targets. The host owns approval and consumption.
type PreparedMove func(context.Context) (*MoveResult, *BatchMoveResult, error)

const (
	maxPreviewSenderRunes  = 60
	maxPreviewSubjectRunes = 80
)

// PrepareMove describes the exact message(s) and target using read-only IMAP commands. Keep the resolved mailbox in
// the operation so a change to the server's SPECIAL-USE roles while the card is open cannot redirect the move.
func (s *Moves) PrepareMove(ctx context.Context, args json.RawMessage) (string, PreparedMove, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(args, &fields); err != nil {
		return "", nil, InvalidMove
	}
	_, hasUID := fields["uid"]
	_, hasUIDs := fields["uids"]
	if hasUID == hasUIDs {
		return "", nil, InvalidMove
	}
	if hasUID {
		return s.prepareSingleMove(ctx, args)
	}
	return s.prepareBatchMove(ctx, args)
}

func (s *Moves) prepareSingleMove(ctx context.Context, args json.RawMessage) (string, PreparedMove, error) {
	var req struct {
		AccountID MailAccountID `json:"account_id"`
		UID       uint32        `json:"uid"`
		MoveRequest
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return "", nil, InvalidMove
	}
	a, err := s.moveAccount(req.AccountID.String(), req.UID, req.MoveRequest)
	if err != nil {
		return "", nil, err
	}
	var destination, subject string
	err = s.imap.withConn(ctx, a, "preview move", func(c *imapclient.Client) error {
		caps, err := moveCapabilities(c)
		if err != nil {
			return err
		}
		destination, subject, err = checkMove(c, caps, isGmailAccount(a), req.UID, req.MoveRequest, true)
		return err
	})
	if err != nil {
		return "", nil, err
	}

	if subject == "" {
		subject = s.text("mail-errors.move_no_subject", nil)
	}
	summary := s.text("mail-errors.move_summary", map[string]any{
		"account": strconv.QuoteToGraphic(a.Email), "source": strconv.QuoteToGraphic(req.Mailbox),
		"target": strconv.QuoteToGraphic(destination), "subject": strconv.QuoteToGraphic(subject),
	})
	req.To, req.ToMailbox = "", destination
	return summary, func(ctx context.Context) (*MoveResult, *BatchMoveResult, error) {
		result, err := s.MoveMessage(ctx, req.AccountID.String(), req.UID, req.MoveRequest)
		return &result, nil, err
	}, nil
}

func (s *Moves) prepareBatchMove(ctx context.Context, args json.RawMessage) (string, PreparedMove, error) {
	var req struct {
		AccountID MailAccountID `json:"account_id"`
		BatchMoveRequest
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return "", nil, InvalidMove
	}
	a, uids, err := s.batchMoveAccount(req.AccountID.String(), req.BatchMoveRequest)
	if err != nil {
		return "", nil, err
	}
	var preview batchPreviewResult
	err = s.imap.WithConnTimeoutRetry(ctx, a, "preview batch move", batchPreviewTimeout(len(uids)), func(c *imapclient.Client, deadline time.Time) error {
		caps, err := moveCapabilities(c)
		if err != nil {
			return err
		}
		previewCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		preview, err = previewBatchMove(previewCtx, c, caps, isGmailAccount(a), uids, req.MoveRequest)
		return err
	}, nil)
	if err != nil {
		return "", nil, err
	}
	summary := s.formatBatchMoveSummary(a.Email, preview)
	// Pin exact resolved destination, source, deduplicated UIDs, and approved present subset.
	pinnedAccount := req.AccountID.String()
	pinnedReq := BatchMoveRequest{
		MoveRequest: MoveRequest{
			Mailbox:     preview.source,
			UIDValidity: req.UIDValidity,
			ToMailbox:   preview.destination,
		},
		UIDs: slices.Clone(uids),
	}
	approvedUIDs := slices.Clone(preview.presentUIDs)
	return summary, func(ctx context.Context) (*MoveResult, *BatchMoveResult, error) {
		result, err := s.moveMessagesChecked(ctx, pinnedAccount, pinnedReq, approvedUIDs)
		return nil, &result, err
	}, nil
}

func (s *Moves) formatBatchMoveSummary(accountEmail string, preview batchPreviewResult) string {
	present := len(preview.presentUIDs)
	args := map[string]any{
		"count":   present,
		"missing": preview.missingCount,
		"account": strconv.QuoteToGraphic(accountEmail),
		"source":  strconv.QuoteToGraphic(preview.source),
		"target":  strconv.QuoteToGraphic(preview.destination),
	}
	var headerKey string
	switch {
	case present == 1 && preview.missingCount > 0:
		headerKey = "mail-errors.move_batch_summary_one_skipped"
	case present == 1:
		headerKey = "mail-errors.move_batch_summary_one"
	case preview.missingCount > 0:
		headerKey = "mail-errors.move_batch_summary_skipped"
	default:
		headerKey = "mail-errors.move_batch_summary"
	}
	var b strings.Builder
	b.WriteString(s.text(headerKey, args))
	for _, item := range preview.items {
		sender := formatPreviewSender(item.from, s.text)
		subject := strings.TrimSpace(item.subject)
		if subject == "" {
			subject = s.text("mail-errors.move_no_subject", nil)
		}
		b.WriteString("\n- ")
		b.WriteString(quotePreviewField(sender, maxPreviewSenderRunes))
		b.WriteString(" — ")
		b.WriteString(quotePreviewField(subject, maxPreviewSubjectRunes))
	}
	if more := present - len(preview.items); more > 0 {
		b.WriteString("\n")
		b.WriteString(s.text("mail-errors.move_batch_more", map[string]any{"count": more}))
	}
	return b.String()
}

func formatPreviewSender(addr Address, text MoveText) string {
	name := strings.TrimSpace(addr.Name)
	email := strings.TrimSpace(addr.Email)
	switch {
	case name != "" && email != "":
		return name + " <" + email + ">"
	case email != "":
		return email
	case name != "":
		return name
	default:
		return text("mail-errors.move_unknown_sender", nil)
	}
}

func quotePreviewField(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes > 0 {
		runes := []rune(s)
		if len(runes) > maxRunes {
			s = string(runes[:maxRunes]) + "…"
		}
	}
	return strconv.QuoteToGraphic(s)
}
