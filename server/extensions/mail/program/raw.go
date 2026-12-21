package program

import (
	"context"
	"net"
)

func (h imapHost) DialTCP(ctx context.Context, a *MailAccount, addr string) (net.Conn, error) {
	return dialTCP(ctx, h.proxyFor(a), addr)
}

func (h imapHost) Authorize(ctx context.Context, a *MailAccount) (string, error) {
	return h.oauthToken(ctx, a)
}
