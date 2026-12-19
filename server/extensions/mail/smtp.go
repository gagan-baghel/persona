package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/emersion/go-smtp"

	"github.com/nwverse/persona/sdk/go/mailwire"
)

// SMTP uses the host's proxy, credential grant and diagnostic sinks.
type SMTP struct {
	dial       func(context.Context, string, string, *tls.Config) (*smtp.Client, error)
	auth       func(context.Context, *MailAccount) (*SMTPClient, error)
	loginError func(*MailAccount, error) error
	logf       func(string, ...any)
}

func NewSMTP(dial func(context.Context, string, string, *tls.Config) (*smtp.Client, error),
	auth func(context.Context, *MailAccount) (*SMTPClient, error), loginError func(*MailAccount, error) error, logf func(string, ...any)) *SMTP {
	return &SMTP{dial: dial, auth: auth, loginError: loginError, logf: logf}
}

var ErrMaybeSent = mailwire.ErrMaybeSent

func smtpEndpoint(a *MailAccount) (string, string) {
	security := a.SMTPSecurity
	if security == "" {
		if a.SMTPPort == 465 {
			security = "tls"
		} else {
			security = "starttls"
		}
	}

	host := strings.TrimSuffix(strings.TrimPrefix(a.SMTPHost, "["), "]")
	return net.JoinHostPort(host, strconv.Itoa(a.SMTPPort)), security
}

// Send delivers raw over SMTP with the account's security settings.
func (s *SMTP) Send(ctx context.Context, a *MailAccount, from string, rcpts []string, raw []byte) error {
	addr, security := smtpEndpoint(a)
	tlsConfig := &tls.Config{ServerName: a.SMTPHost}

	type dialResult struct {
		c   *smtp.Client
		err error
	}
	ch := make(chan dialResult, 1)
	go func() {
		c, err := s.dial(ctx, addr, security, tlsConfig)
		ch <- dialResult{c, err}
	}()
	var client *smtp.Client
	select {
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.c != nil {
				r.c.Close()
			}
		}()
		return ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return fmt.Errorf("smtp: dial %s: %w", addr, r.err)
		}
		client = r.c
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	client.CommandTimeout = NetworkTimeout
	client.SubmissionTimeout = NetworkTimeout

	_ = client.Hello(ehloName)
	if err := ctx.Err(); err != nil {
		return err
	}

	if auth, err := s.auth(ctx, a); err != nil {
		return err
	} else if auth != nil {
		if err := client.Auth(auth); err != nil {
			if !stop() {
				return ctx.Err()
			}
			return fmt.Errorf("smtp: auth: %w", auth.LoginError(err))
		}
	}

	// MAIL FROM with UTF-8 support when the server offers SMTPUTF8 and an address needs it: a server refuses a non-ASCII
	// recipient in RCPT TO unless MAIL FROM declared SMTPUTF8 (RFC 6531).
	var mailOpts *smtp.MailOptions
	needUTF8 := !IsASCII(from) || !IsASCII(a.Username) ||
		slices.ContainsFunc(rcpts, func(r string) bool { return !IsASCII(r) })
	if ok, _ := client.Extension("SMTPUTF8"); ok && needUTF8 {
		mailOpts = &smtp.MailOptions{UTF8: true}
	}
	if err := client.Mail(from, mailOpts); err != nil {
		if !stop() {
			return ctx.Err()
		}
		return fmt.Errorf("smtp: mail from: %w", err)
	}
	for _, rcpt := range rcpts {
		if err := client.Rcpt(rcpt, nil); err != nil {
			if !stop() {
				return ctx.Err()
			}
			return fmt.Errorf("smtp: rcpt %s: %w", rcpt, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		if !stop() {
			return ctx.Err()
		}
		return fmt.Errorf("smtp: data: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		if !stop() {
			err = ctx.Err()
		}
		return fmt.Errorf("smtp: write body: %w: %w", ErrMaybeSent, err)
	}
	if err := w.Close(); err != nil {
		// A server that answers the end of the body with an error (an *smtp.SMTPError: 554 and the like) did not take
		// the message. With no answer (the connection dropped, the wait for it ran out) the server has the whole body and
		// may have taken it: sent again, it would go twice (#9166).
		var refused *smtp.SMTPError
		if !errors.As(err, &refused) {
			if !stop() {
				return fmt.Errorf("smtp: finish body: %w: %w", ErrMaybeSent, ctx.Err())
			}
			return fmt.Errorf("smtp: finish body: %w: %w", ErrMaybeSent, err)
		}
		return fmt.Errorf("smtp: finish body: %w", err)
	}
	// The server took the message with its reply to the end of DATA, so it is delivered. QUIT is only a goodbye:
	// some servers hang up or time out instead of answering it, and reporting that as a failed send gets the
	// message sent twice (#4560). The deferred Close drops the connection either way.
	if err := client.Quit(); err != nil {
		s.logf("mail: smtp quit after delivery to %s: %v", addr, err)
	}
	return nil
}

func IsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ehloName is the name the SMTP client greets the server with: an address literal, which RFC 5321 (section 4.1.4) asks
// of a client whose host name does not resolve. The machine's own name is also private, and servers record the EHLO
// name in the Received header of every message they accept (section 4.4).
const ehloName = "[127.0.0.1]"

// Check verifies the SMTP server is reachable and the credentials are
// accepted, without sending any mail.
func (s *SMTP) Check(ctx context.Context, a *MailAccount) error {
	addr, security := smtpEndpoint(a)
	tlsConfig := &tls.Config{ServerName: a.SMTPHost}
	client, err := s.dial(ctx, addr, security, tlsConfig)
	if err != nil {
		return fmt.Errorf("dial %s: %w", addr, err)
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	client.CommandTimeout = NetworkTimeout

	_ = client.Hello(ehloName)
	if err := ctx.Err(); err != nil {
		return err
	}
	auth, err := s.auth(ctx, a)
	if err != nil {
		return err
	}
	if err := client.Auth(auth); err != nil {
		if !stop() {
			return ctx.Err()
		}
		return s.loginError(a, auth.LoginError(err))
	}
	// The login was accepted, which is what the check is for. QUIT is only a goodbye: a server that hangs up
	// or times out on it still has a working account (#4616, as for sending in #4560).
	if err := client.Quit(); err != nil {
		s.logf("mail: smtp quit after check of %s: %v", addr, err)
	}
	return nil
}
