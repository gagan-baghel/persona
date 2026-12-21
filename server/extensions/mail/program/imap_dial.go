package program

import (
	"context"
	"net"
	"net/url"

	"github.com/emersion/go-imap/v2/imapclient"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

// dialIMAP opens and authenticates a fresh IMAP connection.
func (s *Service) dialIMAP(ctx context.Context, a *MailAccount) (*imapclient.Client, error) {
	if s.imapDial != nil {
		return s.imapDial(a)
	}
	return dialAndLoginContext(ctx, a, func() (string, error) { return s.oauthToken(ctx, a) }, s.proxyFor(a))
}

func dialAndLogin(a *MailAccount, token string, proxy *url.URL) (*imapclient.Client, error) {
	return dialAndLoginContext(context.Background(), a, func() (string, error) { return token, nil }, proxy)
}

func dialAndLoginContext(ctx context.Context, a *MailAccount, authorize func() (string, error), proxy *url.URL) (*imapclient.Client, error) {
	return portable.DialIMAP(ctx, a, func(ctx context.Context, addr string) (net.Conn, error) { return dialTCP(ctx, proxy, addr) }, authorize, loginRejected)
}

var netDialer = net.Dialer{Timeout: networkTimeout}
