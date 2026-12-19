package program

import (
	"context"

	"github.com/nwverse/persona/sdk/go/mailwire"
	portable "github.com/nwverse/persona/server/extensions/mail"
)

const (
	ProviderOutlook          = portable.ProviderOutlook
	DefaultMicrosoftRedirect = portable.DefaultMicrosoftRedirect
	microsoftClientSetting   = mailwire.MicrosoftClientSetting
)

var microsoftTokenURL = portable.MicrosoftTokenURL

type MicrosoftConfig = portable.MicrosoftConfig
type userError = portable.UserError

func (s *Service) settings() portable.Settings {
	recs, _ := s.store.recs.(portable.Settings)
	return recs
}

func (s *Service) SetMicrosoft(id, redirect string) { s.oauth.SetMicrosoft(id, redirect) }

func (s *Service) MicrosoftConfig(ctx context.Context) MicrosoftConfig {
	return s.oauth.MicrosoftConfig(ctx, s.settings(), microsoftClientSetting)
}

func (s *Service) SetMicrosoftClientID(ctx context.Context, id string) error {
	return s.oauth.SetMicrosoftClientID(ctx, s.settings(), microsoftClientSetting, id)
}

func (s *Service) StartMicrosoftOAuth(ctx context.Context, hint string) (*OAuthStart, error) {
	return s.oauth.StartMicrosoftOAuth(ctx, s.settings(), microsoftClientSetting, hint)
}

func (s *Service) FinishMicrosoftOAuth(ctx context.Context, req OAuthFinishRequest) (*MailAccount, error) {
	return s.oauth.FinishMicrosoftOAuth(ctx, req, s.testAccount, s.signInCommit())
}

func outlookHint(err error) error { return portable.OutlookHint(err) }
