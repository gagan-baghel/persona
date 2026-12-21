package checkup

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

var checks = [...]struct {
	category assistantwire.SetupCheckupCategory
	action   assistantwire.SetupCheckupAction
}{
	{assistantwire.SetupCheckupHub, assistantwire.SetupCheckupOpenConnection},
	{assistantwire.SetupCheckupModel, assistantwire.SetupCheckupOpenModels},
	{assistantwire.SetupCheckupChannel, assistantwire.SetupCheckupOpenChannels},
	{assistantwire.SetupCheckupConnector, assistantwire.SetupCheckupOpenConnectors},
	{assistantwire.SetupCheckupPermission, assistantwire.SetupCheckupOpenNotifications},
	{assistantwire.SetupCheckupPush, assistantwire.SetupCheckupOpenNotifications},
	{assistantwire.SetupCheckupPairing, assistantwire.SetupCheckupOpenDevices},
}

func report(lang i18n.Lang, findings [len(checks)]finding) assistantwire.SetupCheckup {
	out := assistantwire.SetupCheckup{Status: assistantwire.SetupCheckupOK, Items: make([]assistantwire.SetupCheckupItem, 0, len(checks))}
	for idx, check := range checks {
		suffix, status, action := "unverified", assistantwire.SetupCheckupDegraded, check.action
		switch findings[idx] {
		case ready:
			suffix, status, action = "ok", assistantwire.SetupCheckupOK, assistantwire.SetupCheckupNoAction
		case needsAttention:
			suffix = "needs_attention"
		case failed:
			suffix, status = "broken", assistantwire.SetupCheckupBroken
		}
		key := "setup-checkup." + string(check.category)
		item := assistantwire.SetupCheckupItem{
			Code: assistantwire.SetupCheckupCode(string(check.category) + "_" + suffix), Category: check.category,
			Status: status, Title: i18n.T(lang, key+"_title"), Detail: i18n.T(lang, "setup-checkup."+suffix), Action: action,
		}
		if action != assistantwire.SetupCheckupNoAction {
			item.Hint = i18n.T(lang, key+"_hint")
		}
		out.Items = append(out.Items, item)
		if status == assistantwire.SetupCheckupBroken || status == assistantwire.SetupCheckupDegraded && out.Status == assistantwire.SetupCheckupOK {
			out.Status = status
		}
	}
	return out
}
