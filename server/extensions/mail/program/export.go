package program

import (
	"fmt"

	portable "github.com/nwverse/persona/server/extensions/mail"
)

// ExportAccount gives the whole account (ID, name, servers, credentials) as JSON for ImportAccount on another
// manager. The result holds the secrets in plaintext: never log or store it.
func (s *Service) ExportAccount(id string) ([]byte, error) {
	a, err := s.account(id)
	if err != nil {
		return nil, ErrNoAccount
	}
	return portable.EncodeTransfer(*a)
}

// ImportAccount takes an account ExportAccount gave, keeping its ID, and saves it with its secrets sealed by this
// Service's key. It does not test the connections (the account was working where it came from); an address or an ID
// that is here already is refused with ErrAccountExists. The result has no secrets.
func (s *Service) ImportAccount(data []byte) (*MailAccount, error) {
	a, err := portable.DecodeTransfer(data)
	if err != nil {
		return nil, err
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	s.mu.Lock()
	if _, ok := s.accts[a.ID.String()]; ok {
		s.mu.Unlock()
		return nil, fmt.Errorf("account %s %w", a.ID, ErrAccountExists)
	}
	if s.accts.ByEmail(a.Email) != nil {
		s.mu.Unlock()
		return nil, accountExists(a.Email)
	}
	s.mu.Unlock()

	if err := s.commitAccount(a.ID.String(), a, false, nil); err != nil {
		return nil, err
	}
	return publicAccount(a), nil
}
