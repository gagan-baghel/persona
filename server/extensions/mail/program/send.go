package program

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/emersion/go-smtp"

	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

func RenderMessage(req SendRequest, from Address) ([]byte, error) {
	return portable.RenderMessage(req, from)
}

func (s *Service) smtp(a *MailAccount) *portable.SMTP {
	dial := func(ctx context.Context, addr, security string, cfg *tls.Config) (*smtp.Client, error) {
		return dialSMTP(ctx, s.proxyFor(a), addr, security, cfg)
	}
	return portable.NewSMTP(dial, s.smtpAuth, smtpLoginErr, logf)
}

func (s *Service) checkSMTP(ctx context.Context, a *MailAccount) error {
	return s.smtp(a).Check(ctx, a)
}

func (s *Service) smtpSend(ctx context.Context, a *MailAccount, from string, to []string, raw []byte) error {
	return s.smtp(a).Send(ctx, a, from, to, raw)
}

func (s *Service) Send(ctx context.Context, req SendRequest) error {
	_, err := s.SendMessage(ctx, req)
	return err
}

func (s *Service) SendMessage(ctx context.Context, req SendRequest) (string, error) {
	return s.deliver(ctx, portable.Draft{SendRequest: req})
}

func (s *Service) deliver(ctx context.Context, d portable.Draft) (string, error) {
	return s.imap().Deliver(ctx, d, func(ctx context.Context, a *MailAccount, to []string, raw []byte) error {
		if s.sendMail != nil {
			return s.sendMail(ctx, a, a.Email, to, raw)
		}
		if a.Auth == AuthOAuth2 && a.Provider == ProviderGmail {
			return s.gmailAPISend(ctx, a, d.Bcc, raw)
		}
		err := s.smtpSend(ctx, a, a.Email, to, raw)
		if err != nil && a.Provider == ProviderOutlook {
			return outlookHint(fmt.Errorf("smtp: %w", err))
		}
		return err
	})
}

func SendSummary(args json.RawMessage) (string, error) {
	d, err := portable.ParseSend(args)
	if err != nil {
		return "", err
	}
	return portable.SendSummary(d), nil
}

// CallApprovedSend runs after the connector gate has approved sending the
// message. Releasing attachment bytes still needs its own owner decision.
func (s *Service) CallApprovedSend(ctx context.Context, args json.RawMessage, approveFiles func(context.Context, string, json.RawMessage) bool) (toolResult, string) {
	return s.sendTool(ctx, args, nil, approveFiles)
}

type approvalFunc = func(context.Context, string, json.RawMessage) bool

func (s *Service) sendTool(ctx context.Context, args json.RawMessage, approve, approveFiles approvalFunc) (toolResult, string) {
	d, err := portable.ParseSend(args)
	if err != nil {
		return textResult(err.Error(), true), ""
	}
	if approve != nil && !approve(ctx, portable.SendSummary(d), args) {
		return textResult("The user declined to send this email.", true), ""
	}
	if len(d.Attachments) > 0 {
		summary := attachmentSummary(ctx, d)
		if approveFiles == nil || ctx.Err() != nil || !approveFiles(ctx, summary, args) {
			return textResult(i18n.T(i18n.From(ctx), "mail-errors.attachments_declined"), true), ""
		}
	}
	id, err := s.deliver(ctx, d)
	if errors.Is(err, ErrMaybeSent) {
		return textResult("maybe_sent: "+i18n.T(i18n.From(ctx), "mail-errors.send_unknown", i18n.Args{"id": id}), true), id
	}
	if err != nil {
		return textResult(err.Error(), true), ""
	}
	return textResult("Mail sent to "+portable.SendRecipients(d.SendRequest)+".", false), id
}

func attachmentSummary(ctx context.Context, d portable.Draft) string {
	return i18n.T(i18n.From(ctx), "mail-errors.send_attachments", i18n.Args{"files": portable.AttachmentTargets(d), "recipients": portable.SendRecipients(d.SendRequest)})
}
