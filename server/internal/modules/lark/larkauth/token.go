package larkauth

import (
	"context"
	"errors"

	auth "github.com/nwverse/persona/server/extensions/lark/larkauth"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

func (u *UserAuth) client(app larksyncwire.App) *auth.Client {
	a := auth.App{AppID: auth.AppID(app.AppID), Open: u.openBase(app), Accounts: u.accountsBase(app)}
	if app.Tokens == nil {
		a.AppSecret = app.AppSecret
		return auth.NewClient(u.http, u.now, a, nil)
	}
	return auth.NewClient(u.http, u.now, a, func(ctx context.Context, grant auth.Grant) (auth.Credentials, error) {
		ans, err := app.Tokens.UserToken(ctx, larksyncwire.UserTokenGrant{
			GrantType: larksyncwire.UserGrant(grant.GrantType), Code: grant.Code,
			RedirectURI: grant.RedirectURI, CodeVerifier: grant.CodeVerifier, RefreshToken: grant.RefreshToken,
		})
		if err != nil {
			var e *larksyncwire.Error
			if errors.As(err, &e) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return auth.Credentials{}, err
			}
			return auth.Credentials{}, &larksyncwire.Error{Kind: larksyncwire.ErrKindOther, Op: "token", Msg: "token provider failed"}
		}
		return auth.Credentials{AccessToken: ans.AccessToken, ExpiresIn: ans.ExpiresIn, RefreshToken: ans.RefreshToken,
			RefreshExpiresIn: ans.RefreshExpiresIn, Scope: ans.Scope}, nil
	})
}

func wireToken(tok auth.Token) larksyncwire.Token {
	return larksyncwire.Token{
		AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken,
		ExpiresAt: tok.ExpiresAt, RefreshExpiresAt: tok.RefreshExpiresAt, Scopes: tok.Scopes,
		OpenID: string(tok.OpenID), UnionID: string(tok.UnionID), TenantKey: tok.TenantKey, Name: tok.Name,
	}
}

func wireError(err error) error {
	var e *auth.Error
	if errors.As(err, &e) {
		return &larksyncwire.Error{Kind: string(e.Kind), Op: e.Op, Code: e.Code, Msg: e.Msg, RetryAfter: e.RetryAfter}
	}
	return err
}

func (u *UserAuth) Exchange(ctx context.Context, app larksyncwire.App, code, redirectURI, verifier string) (larksyncwire.Token, error) {
	tok, err := u.client(app).Exchange(ctx, code, redirectURI, verifier)
	return wireToken(tok), wireError(err)
}

func (u *UserAuth) Refresh(ctx context.Context, app larksyncwire.App, refreshToken string) (larksyncwire.Token, error) {
	tok, err := u.client(app).Refresh(ctx, refreshToken)
	return wireToken(tok), wireError(err)
}
