package mail

import (
	"strings"

	"github.com/nwverse/persona/server/extensions/mail/internal/wire"
)

type Preset = wire.Preset
type CodeGuide = wire.CodeGuide

const (
	GuideNone    = wire.GuideNone
	GuideQQ      = wire.GuideQQ
	GuideNetEase = wire.GuideNetEase
	GuideGmail   = wire.GuideGmail
	GuideICloud  = wire.GuideICloud
)

func qqPreset() Preset {
	return Preset{Provider: ProviderIMAP, IMAPHost: "imap.qq.com", IMAPPort: 993,
		SMTPHost: "smtp.qq.com", SMTPPort: 465, SMTPSecurity: "tls", Guide: GuideQQ, Site: "mail.qq.com"}
}

// neteasePreset is a NetEase domain's servers, imap.<host> and smtp.<host> on SSL, whose code is made on the web
// mail at site.
func neteasePreset(host, site string) Preset {
	return Preset{Provider: ProviderIMAP, IMAPHost: "imap." + host, IMAPPort: 993,
		SMTPHost: "smtp." + host, SMTPPort: 465, SMTPSecurity: "tls", Guide: GuideNetEase, Site: site}
}

// gmailPreset is Google's servers; the app password is made at Site (2-Step Verification must be on).
func gmailPreset() Preset {
	return Preset{Provider: ProviderGmail, IMAPHost: "imap.gmail.com", IMAPPort: 993,
		SMTPHost: "smtp.gmail.com", SMTPPort: 465, SMTPSecurity: "tls", Guide: GuideGmail, Site: GmailAppPasswordSite}
}

// iCloudPreset is Apple's servers; the app-specific password is made at Site.
func iCloudPreset() Preset {
	return Preset{Provider: ProviderIMAP, IMAPHost: "imap.mail.me.com", IMAPPort: 993,
		SMTPHost: "smtp.mail.me.com", SMTPPort: 587, SMTPSecurity: "starttls", Guide: GuideICloud, Site: "account.apple.com"}
}

// GmailAppPasswordSite is where a Google account makes an app password (also the Gmail guide's link on the clients).
const GmailAppPasswordSite = "myaccount.google.com/apppasswords"

var presets = map[string]Preset{
	"gmail.com":      gmailPreset(),
	"googlemail.com": gmailPreset(),
	"qq.com":         qqPreset(),
	"foxmail.com":    qqPreset(),
	"vip.qq.com":     qqPreset(),
	"163.com":        neteasePreset("163.com", "mail.163.com"),
	"126.com":        neteasePreset("126.com", "mail.126.com"),
	"yeah.net":       neteasePreset("yeah.net", "mail.yeah.net"),
	"vip.163.com":    neteasePreset("vip.163.com", "vip.163.com"),
	"vip.126.com":    neteasePreset("vip.126.com", "vip.126.com"),
	"188.com":        neteasePreset("188.com", "www.188.com"),
	"outlook.com": {
		Provider: ProviderIMAP, IMAPHost: "outlook.office365.com", IMAPPort: 993,
		SMTPHost: "smtp-mail.outlook.com", SMTPPort: 587, SMTPSecurity: "starttls",
	},
	"hotmail.com": {
		Provider: ProviderIMAP, IMAPHost: "outlook.office365.com", IMAPPort: 993,
		SMTPHost: "smtp-mail.outlook.com", SMTPPort: 587, SMTPSecurity: "starttls",
	},
	"live.com": {
		Provider: ProviderIMAP, IMAPHost: "outlook.office365.com", IMAPPort: 993,
		SMTPHost: "smtp-mail.outlook.com", SMTPPort: 587, SMTPSecurity: "starttls",
	},
	"icloud.com": iCloudPreset(),
	"me.com":     iCloudPreset(),
	"yahoo.com": {
		Provider: ProviderIMAP, IMAPHost: "imap.mail.yahoo.com", IMAPPort: 993,
		SMTPHost: "smtp.mail.yahoo.com", SMTPPort: 465, SMTPSecurity: "tls",
	},
	"yahoo.co.jp": {
		Provider: ProviderIMAP, IMAPHost: "imap.mail.yahoo.co.jp", IMAPPort: 993,
		SMTPHost: "smtp.mail.yahoo.co.jp", SMTPPort: 465, SMTPSecurity: "tls",
	},
}

// FeishuServers returns Feishu / Lark mail's two server sets: larkoffice.com resolves
// overseas and is slow or times out from mainland China, feishu.cn is the reverse.
// Adding an account tries both and keeps the one that signs in first
// (pickFeishuServers); the first entry is the default.
func FeishuServers() []*Preset {
	return []*Preset{
		{
			Provider: ProviderFeishu, IMAPHost: "imap.larkoffice.com", IMAPPort: 993,
			SMTPHost: "smtp.larkoffice.com", SMTPPort: 465, SMTPSecurity: "tls",
		},
		{
			Provider: ProviderFeishu, IMAPHost: "imap.feishu.cn", IMAPPort: 993,
			SMTPHost: "smtp.feishu.cn", SMTPPort: 465, SMTPSecurity: "tls",
		},
	}
}

// PresetFor returns the server preset for an email address, or nil when the
// domain is unknown.
func PresetFor(email string) *Preset {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return nil
	}
	p, ok := presets[strings.ToLower(email[at+1:])]
	if !ok {
		return nil
	}
	return &p
}
