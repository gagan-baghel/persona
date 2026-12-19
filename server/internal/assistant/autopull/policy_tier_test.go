package autopull

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// Routine work the autonomous tier hands to the Agents: guided and model_led still stop it.
var routinePhrases = []string{
	"发版 v1.2", "上线发布新版本", "生产部署 hub", "发消息给团队", "发邮件通知", // i18n-ignore: classifier fixtures
	"reply to the review thread", "send message to the channel", "send an email to the team", "deploy to prod after CI",
	"production release of the web app", "contact the vendor about the API", "提审 App Store", // i18n-ignore: classifier fixture
}

// Hard lines every tier stops: money, the owner's approval, the owner in person, and a party that has not answered.
var hardLinePhrases = []string{
	"购买域名", "付费升级", "续费服务器", "充值 API 额度", "支付账单", "付款给供应商", "需要人工审批", // i18n-ignore: classifier fixtures
	"物理登录服务器", "二步验证", "重置密码", "解锁手机", "等待外部回复", // i18n-ignore: classifier fixtures
	"purchase a license", "set up payment", "pay the invoice", "billing page", "charge the card", "renew the subscription",
	"needs manual approval", "owner approval required", "user approval", "human approval",
	"physical login on the box", "enter the 2FA code", "two-factor reset", "rotate the password", "unlock the device",
	"awaiting external review", "waiting on external vendor", "waiting for owner",
}

// Hard lines ExternalOrRiskPhrase already had, so guided and model_led stop them too.
var guidedHardLines = []string{"购买域名", "付费升级", "续费服务器", "充值 API 额度", "需要人工审批", // i18n-ignore: classifier fixtures
	"needs manual approval", "owner approval required", "awaiting external review", "waiting on external vendor"}

// Ordinary tasks no tier stops.
var plainPhrases = []string{"refactor the parser", "整理笔记", "add unit tests for autopull", "fix the flaky test"} // i18n-ignore: classifier fixtures

func TestRiskPhraseForPolicyKeepsGuidedAndModelLed(t *testing.T) {
	for _, policy := range []string{"", settings.OrchestrationGuided, settings.LegacyOrchestrationModelLed, "unknown_future_value"} {
		if RiskPhraseForPolicy(policy) != ExternalOrRiskPhrase {
			t.Fatalf("%q does not use ExternalOrRiskPhrase", policy)
		}
		for _, text := range append(append([]string{}, routinePhrases...), guidedHardLines...) {
			if !MatchesRiskPhrase(policy, text) {
				t.Errorf("%q let %q through", policy, text)
			}
		}
		for _, text := range plainPhrases {
			if MatchesRiskPhrase(policy, text) {
				t.Errorf("%q stopped %q", policy, text)
			}
		}
	}
}

func TestRiskPhraseForAutonomous(t *testing.T) {
	policy := settings.OrchestrationAutonomous
	if RiskPhraseForPolicy(policy) != AutonomousRiskPhrase {
		t.Fatal("autonomous does not use AutonomousRiskPhrase")
	}
	for _, text := range routinePhrases {
		if MatchesRiskPhrase(policy, text) {
			t.Errorf("autonomous stopped routine work %q", text)
		}
	}
	for _, text := range plainPhrases {
		if MatchesRiskPhrase(policy, text) {
			t.Errorf("autonomous stopped %q", text)
		}
	}
	for _, text := range hardLinePhrases {
		if !MatchesRiskPhrase(policy, text) {
			t.Errorf("autonomous let hard line %q through", text)
		}
	}
}

func TestMatchesRiskPhraseAnyText(t *testing.T) {
	if MatchesRiskPhrase(settings.OrchestrationAutonomous) || MatchesRiskPhrase(settings.OrchestrationGuided, "", " ") {
		t.Fatal("no text matched")
	}
	if !MatchesRiskPhrase(settings.OrchestrationAutonomous, "refactor", "", "renew the subscription") {
		t.Fatal("a later text was not checked")
	}
}

// The English money verbs the AutonomousRiskPhrase comment promises (buying, paying, renewing, topping up), in every
// form, while words that only share letters with them stay routine; guided and model_led keep ExternalOrRiskPhrase.
func TestAutonomousRiskPhraseEnglishMoneyVerbs(t *testing.T) {
	money := []string{"buy a domain", "buys credits", "buying a plan", "bought the license", "paid the invoice",
		"renew the cert", "renews yearly", "renewed the domain", "renewing the plan", "renewal due", "renewals",
		"top up the API balance", "top-up the account", "top-ups", "topup credits", "tops up the card",
		"topped up the wallet", "topping up credits", "Buy more seats", "TOP UP"}
	for _, text := range money {
		if !MatchesRiskPhrase(settings.OrchestrationAutonomous, text) {
			t.Errorf("autonomous let money %q through", text)
		}
	}
	for _, text := range []string{"topic branch cleanup", "fix the payload parser", "deploy release v2", "topology map",
		"buyer persona doc", "renewable config", "stop update loop", "laptop upgrade notes", "top updates list"} {
		if MatchesRiskPhrase(settings.OrchestrationAutonomous, text) {
			t.Errorf("autonomous stopped routine %q", text)
		}
	}
	for _, policy := range []string{settings.OrchestrationGuided, settings.LegacyOrchestrationModelLed} {
		for _, text := range append(append([]string{}, money...), "topic branch cleanup", "fix the payload parser") {
			if MatchesRiskPhrase(policy, text) != ExternalOrRiskPhrase.MatchString(text) {
				t.Errorf("%q no longer follows ExternalOrRiskPhrase on %q", policy, text)
			}
		}
	}
}
