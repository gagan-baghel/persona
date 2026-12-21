package mail

import (
	"slices"
	"testing"

	gomail "github.com/emersion/go-message/mail"
)

func TestLegacyPresetSelection(t *testing.T) {
	for _, tc := range []struct {
		domain, provider, imap, smtp, security, site string
		port                                         int
		guide                                        CodeGuide
	}{
		{"GoogleMail.COM", ProviderGmail, "imap.gmail.com", "smtp.gmail.com", "tls", "myaccount.google.com/apppasswords", 465, GuideGmail},
		{"foxmail.com", ProviderIMAP, "imap.qq.com", "smtp.qq.com", "tls", "mail.qq.com", 465, GuideQQ},
		{"vip.126.com", ProviderIMAP, "imap.vip.126.com", "smtp.vip.126.com", "tls", "vip.126.com", 465, GuideNetEase},
		{"me.com", ProviderIMAP, "imap.mail.me.com", "smtp.mail.me.com", "starttls", "account.apple.com", 587, GuideICloud},
		{"live.com", ProviderIMAP, "outlook.office365.com", "smtp-mail.outlook.com", "starttls", "", 587, GuideNone},
		{"yahoo.co.jp", ProviderIMAP, "imap.mail.yahoo.co.jp", "smtp.mail.yahoo.co.jp", "tls", "", 465, GuideNone},
	} {
		want := Preset{Provider: tc.provider, IMAPHost: tc.imap, IMAPPort: 993, SMTPHost: tc.smtp, SMTPPort: tc.port, SMTPSecurity: tc.security, Site: tc.site, Guide: tc.guide}
		if p := PresetFor("me@" + tc.domain); p == nil || *p != want {
			t.Errorf("%s got %+v, want %+v", tc.domain, p, want)
		}
	}
	for _, email := range []string{"gmail.com", "me@sub.gmail.com", "me@example.com"} {
		if p := PresetFor(email); p != nil {
			t.Errorf("unexpected preset for %q: %+v", email, p)
		}
	}
	if servers := FeishuServers(); len(servers) != 2 || servers[0].IMAPHost != "imap.larkoffice.com" || servers[1].IMAPHost != "imap.feishu.cn" {
		t.Errorf("explicit servers = %v", servers)
	}
}

func TestHistoricalFilenames(t *testing.T) {
	const report = "报告.pdf" // i18n-ignore
	for _, tc := range []struct{ params, want string }{
		{"filename==?GBK?Q?=B1=A8=B8=E6.pdf?=", report},
		{"filename*=UTF-8''%E6%8A%A5%E5%91%8A.pdf", report},
		{"filename=plain.pdf; filename*0*=GBK'zh'%B1; filename*1*=%A8%B8%E6; filename*2=.pdf", report},
		{"filename*=iso-8859-1''caf%E9.pdf", "café.pdf"},
		{"filename=plain.pdf; filename*=unknown''%FF.pdf", "plain.pdf"},
		{"filename*=unknown''%FF.pdf", "%FF.pdf"},
		{`filename="one; two.pdf"`, "one; two.pdf"},
	} {
		var h gomail.AttachmentHeader
		h.Set("Content-Disposition", "attachment; "+tc.params)
		h.Set("Content-Type", "Application/PDF")
		if got := PartName(&h); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.params, got, tc.want)
		}
	}
	params, foreign := MapParams(map[string]string{"NAME*1*": "%A8%B8%E6.pdf", "name*0*": "GBK''%B1"})
	if !foreign || params["name"] != report {
		t.Errorf("split name %v, foreign %v", params, foreign)
	}
	var h gomail.AttachmentHeader
	// If go-message accepts the fallback name, keep its precedence over
	// an extended parameter whose charset cannot be decoded.
	h.Set("Content-Disposition", "attachment; filename*=unknown''%FF.pdf")
	h.Set("Content-Type", "Application/PDF; name=other.pdf")
	if got := PartName(&h); got != "other.pdf" {
		t.Errorf("fallback name = %q", got)
	}
	h.Set("Content-Type", "Application/PDF; name=bad name")
	if got := PartType(&h); got != "application/pdf" {
		t.Errorf("media type = %q", got)
	}
}

func TestHistoricalBody(t *testing.T) {
	const report = "报告" // i18n-ignore
	for _, tc := range []struct{ charset, body, want string }{
		{"utf-8", report, report},
		{"GBK", "\xb1\xa8\xb8\xe6", report},
		{"unknown-8bit", "raw\xff", "raw\xff"},
	} {
		if got := TextFromRaw([]byte("Content-Type: text/plain; charset=" + tc.charset + "\r\n\r\n" + tc.body)); got != tc.want {
			t.Errorf("%s decoded %q, want %q", tc.charset, got, tc.want)
		}
	}
	header := []byte("Content-Type: TEXT/HTML; name=bad parameter\r\n\r\n")
	if got := Snippet(header, []byte("<style>x</style>Hi&nbsp;there&#82"), true, 160); got != "Hi there" {
		t.Errorf("cut preview = %q", got)
	}
	if got := Snippet([]byte("Content-Type: text/plain; charset=GBK\r\n\r\n"), []byte("ok\xb1"), true, 160); got != "ok" {
		t.Errorf("split GBK preview = %q", got)
	}
}

func TestLegacyThreadHeaders(t *testing.T) {
	var h gomail.Header
	h.Set("References", `<root>, old phrase <"p 1"@example.com> <broken<last>`)
	want := []string{"root", `"p 1"@example.com`, "last"}
	if ids := MsgIDs(h, "References"); !slices.Equal(ids, want) {
		t.Errorf("References = %q", ids)
	}
	raw := "root,\r\n\t<\"p 1\"@example.com> <last>\r\nBcc: hidden@example.com"
	if ids := ParseMsgIDTokens(raw); !slices.Equal(ids, want) {
		t.Errorf("outgoing references = %q", ids)
	}
}
