package mail

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

type Verify func(context.Context, *MailAccount) error

// VerifyAccount checks incoming mail first, then the provider's outgoing path.
func VerifyAccount(ctx context.Context, a *MailAccount, timeout time.Duration, imap, smtp, gmail Verify, failure func(string, int, error) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	check := func(protocol, host string, port int, probe Verify) error {
		err := probe(ctx, a)
		if err == nil || IsUserError(err) {
			return err
		}
		if ue := failure(host, port, err); ue != nil {
			return ue
		}
		return fmt.Errorf("%s: %w", protocol, err)
	}
	if err := check("imap", a.IMAPHost, a.IMAPPort, imap); err != nil {
		return err
	}
	if a.Auth == AuthOAuth2 && a.Provider == ProviderGmail {
		return gmail(ctx, a)
	}
	return check("smtp", a.SMTPHost, a.SMTPPort, smtp)
}

// pickFeishuServers tests a Feishu account against every set in feishuServers at
// once and keeps the first that passes, so a hub in mainland China ends up on
// feishu.cn and one overseas on larkoffice.com without asking the user which. The
// slower tests are left to finish on their own; each is bounded by testAccount's
// timeout.
func pickFeishuServers(ctx context.Context, a *MailAccount, verify Verify) error {
	feishuServers := FeishuServers()
	type result struct {
		p   *Preset
		err error
	}
	results := make(chan result, len(feishuServers))
	for _, p := range feishuServers {
		c := *a
		c.IMAPHost, c.IMAPPort, c.SMTPHost, c.SMTPPort, c.SMTPSecurity = p.IMAPHost, p.IMAPPort, p.SMTPHost, p.SMTPPort, p.SMTPSecurity
		go func() { results <- result{p, verify(ctx, &c)} }()
	}
	errs := make([]error, 0, len(feishuServers))
	var answered error
	for range feishuServers {
		r := <-results
		if r.err == nil {
			a.IMAPHost, a.IMAPPort, a.SMTPHost, a.SMTPPort, a.SMTPSecurity = r.p.IMAPHost, r.p.IMAPPort, r.p.SMTPHost, r.p.SMTPPort, r.p.SMTPSecurity
			return nil
		}
		err := fmt.Errorf("%s: %w", r.p.IMAPHost, r.err)
		errs = append(errs, err)
		if answered == nil && !unreachable(r.err) {
			answered = err
		}
	}
	// A wrong password is reported by whichever set was reachable; the other set
	// timing out or refusing the connection must not hide it.
	if answered != nil {
		return answered
	}
	return errors.Join(errs...)
}

// unreachable reports whether err means the server could not be reached at all
// (timeout, refused, DNS), as opposed to an answer such as a rejected login.
func unreachable(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne)
}
