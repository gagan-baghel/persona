package wire

import "github.com/nwverse/persona/sdk/go/mailwire"

// AccountRow separates metadata from the two existing sealed columns.
type AccountRow struct {
	ID                    mailwire.MailAccountID
	Email                 string
	Data                  []byte
	PasswordEnc, OAuthEnc string
}

// OAuthNonce is a sealed PKCE challenge, carried verbatim in the state parameter.
type OAuthNonce string

type OAuthStart struct {
	AuthURL        string     `json:"auth_url"`
	CallbackScheme string     `json:"callback_scheme"`
	Nonce          OAuthNonce `json:"state"`
}

type OAuthFinishRequest struct {
	Nonce            OAuthNonce `json:"state"`
	Code             string     `json:"code"`
	Failure          string     `json:"error,omitempty"`
	ErrorDescription string     `json:"error_description,omitempty"`
}

type GoogleConfig struct {
	Configured bool `json:"configured"`
}

type MicrosoftConfig struct {
	Configured  bool                   `json:"configured"`
	ClientID    mailwire.OAuthClientID `json:"client_id,omitempty"`
	Source      string                 `json:"source,omitempty"`
	RedirectURI string                 `json:"redirect_uri"`
}

type SealedSetting struct {
	Enc string `json:"enc"`
}
