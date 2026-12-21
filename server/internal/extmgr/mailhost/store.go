package mailhost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	sdk "github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// StoreCall exposes only the existing Mail rows and one Microsoft setting.
// The worker can never ask the host to decrypt an arbitrary ciphertext.
// Rewrapping is in memory. Only the legacy import and explicit edits write Postgres.
func StoreCall(ctx context.Context, dir string, db mailwire.Store, box *secretkey.Box, cfg sdk.RuntimeConfig, method string, raw json.RawMessage) (any, error) {
	key, err := box.Derive("persona mail connector v1", 32)
	if err != nil {
		return nil, err
	}
	wrap := func(s string) (string, error) {
		plain, err := box.Open(s)
		if err != nil {
			return "", err
		}
		return secretkey.SealWith(key, plain)
	}
	unwrap := func(s string) (string, error) {
		plain, err := secretkey.OpenWith(key, s)
		if err != nil {
			return "", err
		}
		return box.Seal(plain)
	}
	switch method {
	case "mailstore.load":
		rows, err := loadAccounts(ctx, dir, db)
		if err != nil {
			return nil, err
		}
		if err := rewrap(rows, wrap); err != nil {
			return nil, err
		}
		cfg.Key = key
		return sdk.AccountSnapshot{Config: cfg, Rows: rows}, nil
	case "mailstore.replace":
		var rows []sdk.AccountRow
		if json.Unmarshal(raw, &rows) != nil {
			return nil, errors.New("invalid account rows")
		}
		for i, r := range rows {
			var a sdk.MailAccount
			if json.Unmarshal(r.Data, &a) != nil || a.ID == "" || a.ID.String() != r.ID || a.Email != r.Email {
				return nil, errors.New("invalid account identity")
			}
			// Only public account fields are allowed in the metadata column.
			rows[i].Data, _ = json.Marshal(a)
		}
		if err := rewrap(rows, unwrap); err != nil {
			return nil, err
		}
		return struct{}{}, db.ReplaceMailAccounts(ctx, rows)
	case "mailstore.microsoft":
		var setting sdk.ClientSetting
		found, err := db.Setting(ctx, mailwire.MicrosoftClientSetting, &setting)
		if err != nil {
			return nil, err
		}
		setting.Found = found
		if setting.Enc != "" {
			setting.Enc, err = wrap(setting.Enc)
		}
		return setting, err
	case "mailstore.microsoft.set":
		var setting sdk.ClientSetting
		if json.Unmarshal(raw, &setting) != nil {
			return nil, errors.New("invalid client setting")
		}
		setting.Found = false
		if setting.Enc != "" {
			setting.Enc, err = unwrap(setting.Enc)
			if err != nil {
				return nil, err
			}
		}
		return struct{}{}, db.PutSetting(ctx, mailwire.MicrosoftClientSetting, setting)
	}
	return nil, ErrUnavailable
}

func rewrap(rows []sdk.AccountRow, convert func(string) (string, error)) error {
	for i := range rows {
		r := &rows[i]
		for _, field := range []*string{&r.PasswordEnc, &r.OAuthEnc} {
			if *field == "" {
				continue
			}
			next, err := convert(*field)
			if err != nil {
				return err
			}
			*field = next
		}
	}
	return nil
}

// Import the sealed file exactly once, on the first verified load. An existing
// database wins even after an interrupted rename. Never persist the pipe key.
func loadAccounts(ctx context.Context, dir string, db mailwire.Store) ([]sdk.AccountRow, error) {
	rows, err := db.MailAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, errors.New("mail: data dir is empty")
	}
	path := filepath.Join(dir, "mail_accounts.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return rows, nil
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		var f struct {
			Accounts []struct {
				sdk.MailAccount
				PasswordEnc string `json:"password_enc"`
				OAuthEnc    string `json:"oauth_enc"`
			} `json:"accounts"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, err
		}
		for _, a := range f.Accounts {
			a.Error = "" // Diagnostics were never part of the legacy account record.
			public, err := json.Marshal(a.MailAccount)
			if err != nil {
				return nil, err
			}
			rows = append(rows, sdk.AccountRow{ID: a.ID.String(), Email: a.Email, Data: public, PasswordEnc: a.PasswordEnc, OAuthEnc: a.OAuthEnc})
		}
		if err := db.ReplaceMailAccounts(ctx, rows); err != nil {
			return nil, err
		}
	}
	return rows, os.Rename(path, path+".migrated")
}
