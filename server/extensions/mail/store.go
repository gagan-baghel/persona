package mail

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/extensions/mail/internal/wire"
)

// Box is the host's existing authenticated encryption boundary. Keys never leave the host.
type Box interface {
	Seal(string) (string, error)
	Open(string) (string, error)
}

// The worker uses the Mail transport key for credentials, Microsoft
// settings and OAuth state. Only the host seals persistent columns.
func seal(box Box, value string) (string, error) { return box.Seal(value) }

type AccountRow = wire.AccountRow

// accountFile is the legacy on-disk JSON shape (mail_accounts.json), imported once into Records.
type accountFile struct {
	Accounts []accountRecord `json:"accounts"`
}

type accountRecord struct {
	ID           MailAccountID     `json:"id"`
	Name         string            `json:"name"`
	Email        string            `json:"email"`
	Provider     string            `json:"provider"`
	Auth         string            `json:"auth"`
	Username     string            `json:"username"`
	IMAPHost     string            `json:"imap_host"`
	IMAPPort     int               `json:"imap_port"`
	IMAPSecurity string            `json:"imap_security,omitempty"`
	SMTPHost     string            `json:"smtp_host"`
	SMTPPort     int               `json:"smtp_port"`
	SMTPSecurity string            `json:"smtp_security"`
	Status       MailAccountStatus `json:"status,omitempty"`

	// PasswordEnc holds the IMAP/SMTP password, encrypted.
	PasswordEnc string `json:"password_enc,omitempty"`
	// OAuthEnc holds the OAuthCreds JSON of a Sign in with Google account, encrypted.
	OAuthEnc string `json:"oauth_enc,omitempty"`
}

// LegacyRows splits the original file without opening or re-sealing any secrets.
func LegacyRows(b []byte) ([]AccountRow, error) {
	var f accountFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("mail: parse legacy accounts: %w", err)
	}
	rows := make([]AccountRow, 0, len(f.Accounts))
	for _, r := range f.Accounts {
		row, err := r.row()
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// row converts a record (secrets already encrypted) to its database shape.
func (r accountRecord) row() (AccountRow, error) {
	pw, oauth := r.PasswordEnc, r.OAuthEnc
	r.PasswordEnc, r.OAuthEnc = "", ""
	data, err := json.Marshal(r)
	if err != nil {
		return AccountRow{}, err
	}
	return AccountRow{ID: r.ID, Email: r.Email, Data: data, PasswordEnc: pw, OAuthEnc: oauth}, nil
}

// DecodeAccount checks duplicated identity fields before opening either secret.
// Only the encrypted columns belong to the row. Embedded secrets are ignored.
func DecodeAccount(box Box, row AccountRow) (*MailAccount, error) {
	var r accountRecord
	if err := json.Unmarshal(row.Data, &r); err != nil {
		return nil, fmt.Errorf("mail: parse account %s: %w", row.ID, err)
	}
	if row.ID == "" || r.ID != "" && r.ID != row.ID || row.Email != "" && !strings.EqualFold(row.Email, r.Email) {
		return nil, errors.New("mail: account metadata does not match its row")
	}
	r.ID = row.ID
	a := r.account()
	if a.Auth == AuthOAuth2 {
		if row.OAuthEnc != "" {
			plain, err := box.Open(row.OAuthEnc)
			if err != nil {
				return nil, fmt.Errorf("mail: decrypt oauth for %s: %w", r.Email, err)
			}
			a.OAuth = &OAuthCreds{}
			if json.Unmarshal([]byte(plain), a.OAuth) != nil {
				return nil, errors.New("mail: invalid oauth credentials")
			}
		}
	} else if row.PasswordEnc != "" {
		password, err := box.Open(row.PasswordEnc)
		if err != nil {
			return nil, fmt.Errorf("mail: decrypt password for %s: %w", r.Email, err)
		}
		a.Password = password
	}
	return a, nil
}

func (r accountRecord) account() *MailAccount {
	a := &MailAccount{
		ID:           r.ID,
		Name:         r.Name,
		Email:        r.Email,
		Provider:     r.Provider,
		Auth:         r.Auth,
		Username:     r.Username,
		IMAPHost:     r.IMAPHost,
		IMAPPort:     r.IMAPPort,
		IMAPSecurity: r.IMAPSecurity,
		SMTPHost:     r.SMTPHost,
		SMTPPort:     r.SMTPPort,
		SMTPSecurity: r.SMTPSecurity,
		Status:       r.Status,
	}
	if a.Status == "" {
		a.Status = MailAccountStatusOK
	}
	return a
}

func EncodeAccount(box Box, a *MailAccount) (AccountRow, error) {
	r := accountRecord{
		ID:           a.ID,
		Name:         a.Name,
		Email:        a.Email,
		Provider:     a.Provider,
		Auth:         a.Auth,
		Username:     a.Username,
		IMAPHost:     a.IMAPHost,
		IMAPPort:     a.IMAPPort,
		IMAPSecurity: a.IMAPSecurity,
		SMTPHost:     a.SMTPHost,
		SMTPPort:     a.SMTPPort,
		SMTPSecurity: a.SMTPSecurity,
		Status:       a.Status,
	}
	if a.Auth != AuthOAuth2 && a.Password != "" {
		enc, err := seal(box, a.Password)
		if err != nil {
			return AccountRow{}, fmt.Errorf("mail: encrypt password: %w", err)
		}
		r.PasswordEnc = enc
	}
	if a.Auth == AuthOAuth2 && a.OAuth != nil {
		plain, err := json.Marshal(a.OAuth)
		if err != nil {
			return AccountRow{}, err
		}
		enc, err := seal(box, string(plain))
		if err != nil {
			return AccountRow{}, fmt.Errorf("mail: encrypt oauth: %w", err)
		}
		r.OAuthEnc = enc
	}

	return r.row()
}
