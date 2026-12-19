package larkcli

import (
	"errors"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/larkauth"
)

func decodeAuth(data []byte, now time.Time) (AuthStatus, error) {
	a, err := larkauth.DecodeCLI(data, now)
	if err != nil {
		return AuthStatus{}, cliError(KindOther, errors.New("invalid auth status JSON"))
	}
	return AuthStatus{
		AppID: string(a.AppID), Brand: a.Brand, UserName: a.UserName, OpenID: string(a.OpenID),
		LoggedIn: a.LoggedIn, Expired: a.Expired, TokenStatus: string(a.TokenStatus),
		ExpiresAt: a.ExpiresAt, RefreshExpiresAt: a.RefreshExpiresAt,
		GrantedScopes: a.GrantedScopes, MissingScopes: a.MissingScopes,
	}, nil
}
