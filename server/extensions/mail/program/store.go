package program

import (
	"context"
	"fmt"
	"sync"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

type store struct {
	recs Records
	box  portable.Box
	mu   sync.Mutex
}

func hostRow(r portable.AccountRow) AccountRow {
	return AccountRow{ID: r.ID.String(), Email: r.Email, Data: r.Data, PasswordEnc: r.PasswordEnc, OAuthEnc: r.OAuthEnc}
}

func (s *store) load() ([]*MailAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.recs.MailAccounts(context.Background())
	if err != nil {
		return nil, fmt.Errorf("mail: load accounts: %w", err)
	}
	accounts := make([]*MailAccount, 0, len(rows))
	for _, r := range rows {
		a, err := portable.DecodeAccount(s.box, portable.AccountRow{ID: MailAccountID(r.ID), Email: r.Email, Data: r.Data, PasswordEnc: r.PasswordEnc, OAuthEnc: r.OAuthEnc})
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	return accounts, nil
}

// save replaces every account atomically in Records, encrypting the stored
// secrets again with a fresh nonce. The caller owns the detached snapshot.
func (s *store) save(accounts []*MailAccount) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows := make([]AccountRow, len(accounts))
	for i, a := range accounts {
		r, err := portable.EncodeAccount(s.box, a)
		if err != nil {
			return err
		}
		rows[i] = hostRow(r)
	}
	if err := s.recs.ReplaceMailAccounts(context.Background(), rows); err != nil {
		return fmt.Errorf("mail: save accounts: %w", err)
	}
	return nil
}
