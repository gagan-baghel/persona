package settings_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/briefingadapt"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	_ "github.com/nwverse/persona/server/internal/modules/all"
)

// catalogPrompts is the modules' PromptPort as the assistant gives it (modules_ports.go): Translate is the core catalog.
type catalogPrompts struct{ modapi.PromptPort }

func (catalogPrompts) Translate(lang, key string, args map[string]any) string {
	return i18n.T(i18n.Lang(lang), key, i18n.Args(args))
}

// A module setting's line on the approval card is in the owner's language (#23714): the built-in modules' settings,
// loaded as the assistant loads them, word the before and the after of a change in Chinese for an owner in zh-Hans,
// and in English as they always did.
func TestModuleSettingCardLinesInTheOwnersLanguage(t *testing.T) {
	k := kernel.NewWithPorts(kernel.Builtin(), nil, modapi.Ports{Prompts: catalogPrompts{}}, t.Logf)
	checked := 0
	for _, c := range []struct {
		key, card     string
		before, after string // stored values, before Value
		en, zh        string
	}{
		{key: modapi.OwnerWordsTriageEnabledKey, card: "change_owner_words_triage", before: "false", after: "true",
			en: "Automatic tasks from my messages (off (default, skip automatic task creation) → on (create tasks from recent messages))",
			zh: "从我的消息自动创建任务（已关闭（默认，不会自动创建任务） → 已开启（根据最近的消息创建任务））"},
		{key: modapi.OwnerWordsTriageEveryKey, card: "change_owner_words_triage_every", after: "30",
			en: "How long my messages wait to be sorted: at most 15 minutes → at most 30 minutes",
			zh: "消息最多等多久再归到任务：最多等 15 分钟 → 最多等 30 分钟"},
		{key: modapi.OwnerWordsProgressAwayKey, card: "change_progress_away", before: "0", after: "1.5",
			en: "Summary when I come back: off: no summary when you come back → a summary when you come back after 1.5 hours away",
			zh: "回来时的进展汇总：关闭：回来时不做汇总 → 离开 1.5 小时后回来时做一次汇总"},
		{key: "assistant.briefing_waits", card: "change_briefing_waits",
			after: `{"stalled_minutes":25,"silent_minutes":150,"orphan_minutes":12,"card_minutes":4,"max_rows":7}`,
			en:    "Briefing wait rows: stalled=20m, silent=120m, orphan=10m, cards=3m, max_rows=15 → stalled=25m, silent=150m, orphan=12m, cards=4m, max_rows=7",
			zh:    "早晚报停滞清单：停滞 20 分钟，无动静 120 分钟，离线 10 分钟，卡片未答 3 分钟，每类最多 15 行 → 停滞 25 分钟，无动静 150 分钟，离线 12 分钟，卡片未答 4 分钟，每类最多 7 行"},
	} {
		m, ok := k.Setting(c.key)
		if c.key == briefingadapt.SettingKey {
			m, ok = briefingadapt.Setting(catalogPrompts{}), true
		}
		if !ok {
			t.Logf("%s: no module in this build has it (%s)", c.key, k.Skipped(c.key))
			continue
		}
		var before json.RawMessage
		if c.before != "" {
			before = json.RawMessage(c.before)
		}
		b, a := m.Value(before), m.Value(json.RawMessage(c.after))
		checked++
		if got := settings.ModuleChangeText(i18n.ZhHans, c.card, m, b, a); got != c.zh {
			t.Errorf("%s for an owner in zh-Hans:\n got %s\nwant %s", c.key, got, c.zh)
		}
		if got := settings.ModuleChangeText(i18n.En, c.card, m, b, a); got != c.en {
			t.Errorf("%s in English (as before #23714):\n got %s\nwant %s", c.key, got, c.en)
		}
		if got := settings.ModuleChangeText(i18n.Ja, c.card, m, b, a); got == c.en || got == c.zh {
			t.Errorf("%s in Japanese is not Japanese: %s", c.key, got)
		}
	}
	if checked == 0 {
		t.Skip("no module with these settings is in this build")
	}
}
