package program

import (
	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

type preset = portable.Preset

const gmailAppPasswordSite = portable.GmailAppPasswordSite

func presetFor(email string) *preset { return portable.PresetFor(email) }

// PasswordGuide is, in l, where the provider of email makes the authorization code its mail clients sign in with;
// "" when the domain has no such steps.
func PasswordGuide(l i18n.Lang, email string) string {
	p := presetFor(email)
	if p == nil {
		return ""
	}
	switch p.Guide {
	case portable.GuideQQ:
		return i18n.T(l, "mail-preset.guide_qq", i18n.Args{"site": p.Site})
	case portable.GuideNetEase:
		return i18n.T(l, "mail-preset.guide_netease", i18n.Args{"site": p.Site})
	case portable.GuideGmail:
		return i18n.T(l, "mail-preset.guide_gmail", i18n.Args{"site": p.Site})
	case portable.GuideICloud:
		return i18n.T(l, "mail-preset.guide_icloud", i18n.Args{"site": p.Site})
	}
	return ""
}
