package larkauth

import (
	"context"

	auth "github.com/nwverse/persona/server/extensions/lark/larkauth"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/larksyncwire"
	"github.com/nwverse/persona/server/internal/modules/lark/feishubot"
)

// ConfigureRedirect adds redirectURI and scopes (as user scopes) to app and publishes a version, through the app's
// own config API (feishubot.Client.ConfigureUserAccess).
//
// MissingPatch is set when nothing could be changed and the owner's help is the way on: the app lacks
// application:application:patch, or it is on a private deployment whose console is not ours to configure. Either way
// the caller tries the device flow, then shows ConsoleURL (the two clouds only) for the owner to add the redirect URL.
// Other failures are in Detail with nothing set.
func (u *UserAuth) ConfigureRedirect(ctx context.Context, app larksyncwire.App, redirectURI string, scopes []string) larksyncwire.RedirectReport {
	// The console follows the app's cloud even when the calls go elsewhere (u.open, tests).
	c := feishubot.New(app.AppID, app.AppSecret, u.openBase(app))
	if app.Tokens != nil {
		c = feishubot.NewWithTokens(app.AppID, app.Tokens, u.openBase(app))
	}
	c = c.WithHTTP(u.http).WithConsole(botcard.ConsoleURL(app.Domain))
	rep := c.ConfigureUserAccess(ctx, redirectURI, scopes)

	return larksyncwire.RedirectReport(auth.RedirectResult(botcard.AppConsoleURL(app.Domain, app.AppID), auth.Configuration{
		Configured: rep.Configured, Published: rep.Published, Skipped: rep.Skipped, Issue: auth.ConfigureIssue(rep.Issue),
	}))
}
