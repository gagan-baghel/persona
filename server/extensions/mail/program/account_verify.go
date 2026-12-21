package program

import (
	"context"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

func (s *Service) TestAccount(id string) error {
	a, err := s.account(id)
	if err != nil {
		return err
	}
	err = s.testAccount(context.Background(), a)
	s.recordLogin(a, err)
	return err
}

// Only the exact account being verified can authenticate before publication.
type candidateKey struct{}

func (s *Service) verifyCandidate(ctx context.Context, a *MailAccount) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return s.testAccount(context.WithValue(ctx, candidateKey{}, a), a)
}

func (s *Service) testAccount(ctx context.Context, a *MailAccount) error {
	if s.verify != nil {
		return s.verify(ctx, a)
	}
	return portable.VerifyAccount(ctx, a, 2*networkTimeout, func(ctx context.Context, a *MailAccount) error {
		c, err := s.dialIMAP(ctx, a)
		if err == nil {
			c.Close()
		}
		return err
	}, s.checkSMTP, s.gmailAPICheck, func(host string, port int, err error) error {
		return connectFailure(host, port, s.proxyFor(a) != nil, err)
	})
}
