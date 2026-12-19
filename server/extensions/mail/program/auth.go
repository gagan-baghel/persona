package program

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-smtp"

	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

// loginRejected is a failed IMAP LOGIN of a password account. A NO about the credentials (no code,
// AUTHENTICATIONFAILED, AUTHORIZATIONFAILED) says what to fix; another NO (blocked, contact the admin) quotes the
// server; UNAVAILABLE and anything that is not a NO stay server errors. The server's answer stays wrapped, so
// isConnError still sees a protocol reply and does not log in again. A provider with known authorization code
// steps (PasswordGuide) gets them first: an account's stored reason is cut at maxLoginErrLen, and a long server
// answer (QQ's is) must not push the steps out.
func loginRejected(a *MailAccount, err error) error {
	if portable.IsUserError(err) {
		return err
	}
	var ie *imap.Error
	if errors.As(err, &ie) && ie.Type == imap.StatusResponseTypeNo {
		switch ie.Code {
		case "", imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed:
			return portable.NewUserError(guideFor(a)+"邮箱服务器拒绝了登录：用户名或密码不对。QQ、163、126、飞书等邮箱要填网页版邮箱设置里生成的授权码，"+
				"不是登录密码（服务器原话："+serverText(ie.Text, a.Password)+"）", err)
		case imap.ResponseCodeUnavailable: // the server is busy: not the user's to fix
		default:
			return portable.NewUserError("邮箱服务器拒绝了登录（服务器原话："+serverText(ie.Text, a.Password)+"）", err)
		}
	}
	return fmt.Errorf("imap: login: %w", err)
}

// smtpLoginErr is the connection test's rejected SMTP login of a password account (535, or 534 "use an app
// password") told in words for people (IMAP has passed by then); any other error is wrapped as before.
func smtpLoginErr(a *MailAccount, err error) error {
	var se *smtp.SMTPError
	if (a.Auth == "" || a.Auth == AuthPassword) && errors.As(err, &se) && (se.Code == 535 || se.Code == 534) {
		return portable.NewUserError(guideFor(a)+"收信登录通过了，发信（SMTP）登录被拒：多半是邮箱设置里没打开 SMTP 服务，或授权码不对"+
			"（服务器原话："+serverText(se.Message, a.Password)+"）", err)
	}
	return fmt.Errorf("auth: %w", err)
}

// guideFor is the account's provider's authorization code steps leading a rejected login, in the language the
// rejection is written in (the default; the rest of the message is not localized yet); "" for a provider without
// them.
func guideFor(a *MailAccount) string {
	if a.Provider == ProviderGmail && presetFor(a.Email) == nil { // a Google Workspace address has its own domain
		return i18n.T(i18n.Default, "mail-preset.guide_gmail", i18n.Args{"site": gmailAppPasswordSite}) + "\n"
	}
	if g := PasswordGuide(i18n.Default, a.Email); g != "" {
		return g + "\n"
	}
	return ""
}

// serverText is a server's reason as shown to the user, "" said as such.
func serverText(s, secret string) string {
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	if s == "" {
		return "没有说明"
	}
	return s
}

func xoauth2Payload(user, token string) []byte { return portable.XOAUTH2Payload(user, token) }

func (s *Service) smtpAuth(ctx context.Context, a *MailAccount) (*portable.SMTPClient, error) {
	token, err := s.oauthToken(ctx, a)
	if err != nil {
		return nil, err
	}
	if _, ok := portable.VerificationToken(ctx, a); ok || ctx.Value(candidateKey{}) == a {
		return portable.SMTPAuth(a, token, ctx.Err)
	}
	g, err := s.grant(a)
	if err != nil {
		return nil, err
	}
	return portable.SMTPAuth(a, token, g.Check)
}
