package outboundvoice

import (
	"strings"
	"testing"
)

func TestTryShortCleanNoOp(t *testing.T) {
	t.Run("triggers on clean short bot_to_user drafts", func(t *testing.T) {
		cases := []struct {
			name      string
			text      string
			ownerName string
			want      string
		}{
			{"zh_short_clean", "收到，下午我看下", "Alex", "收到，下午我看下"},                                    // i18n-ignore: test fixture
			{"zh_self_zhebian", "我这边下午看下", "Alex", "我这边下午看下"},                                     // i18n-ignore: test fixture
			{"zh_exact_24_runes", "收到下午我看下这个问题的具体原因再同步你进展哈啊", "Alex", "收到下午我看下这个问题的具体原因再同步你进展哈啊"}, // i18n-ignore: 24-rune boundary fixture
			{"en_short_clean", "Got it, checking now", "Alex", "Got it, checking now"},
			{"en_first_person_contraction", "Got it, I'll check now", "Alex Chen", "Got it, I'll check now"},
			{"en_exact_12_words", "Got it, I will check the rollout metrics and follow up soon", "Alex", "Got it, I will check the rollout metrics and follow up soon"},
			{"strips_ansi_and_crlf", "\x1b[32m收到，下午我看下\x1b[0m\r\n", "Alex", "收到，下午我看下"}, // i18n-ignore: test fixture
			{"empty_owner_name_ok", "Sounds good, thanks", "", "Sounds good, thanks"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := TryShortCleanNoOp(tc.text, "bot_to_user", tc.ownerName)
				if !ok || got != tc.want {
					t.Fatalf("TryShortCleanNoOp(%q) = (%q, %v), want (%q, true)", tc.text, got, ok, tc.want)
				}
			})
		}
	})

	t.Run("never skips user_to_bot or unsafe/long/proxy/lint-dirty drafts", func(t *testing.T) {
		cases := []struct {
			name      string
			text      string
			direction string
			ownerName string
		}{
			{"user_to_bot_direction", "收到，下午我看下", "user_to_bot", "Alex"}, // i18n-ignore: test fixture
			{"empty_after_trim", "   \n\t ", "bot_to_user", "Alex"},
			{"multi_paragraph", "收到\n\n下午我看下", "bot_to_user", "Alex"}, // i18n-ignore: test fixture
			{"fenced_code_block", "```go\nfmt.Println(1)\n```", "bot_to_user", "Alex"},
			{"zh_over_24_runes", strings.Repeat("中", 25), "bot_to_user", "Alex"}, // i18n-ignore: 25-rune boundary fixture
			{"en_over_12_words", "one two three four five six seven eight nine ten eleven twelve thirteen", "bot_to_user", "Alex"},
			{"en_single_token_over_160_runes", strings.Repeat("a", ShortCleanNoOpMaxENRunes+1), "bot_to_user", "Alex"},
			{"contains_owner_name_ci", "alex will check this shortly", "bot_to_user", "Alex"},
			{"multiword_owner_first_token", "Alex will check this afternoon", "bot_to_user", "Alex Chen"},
			{"multiword_owner_last_token", "Chen will follow up soon", "bot_to_user", "Alex Chen"},
			{"multiword_owner_cjk_token", "张伟下午看下", "bot_to_user", "张伟 (Alex)"}, // i18n-ignore: test fixture
			{"zh_proxy_daiwei", "代为同步一下进展", "bot_to_user", "Alex"},              // i18n-ignore: test fixture
			{"zh_proxy_zhuanda", "请转达一下结果", "bot_to_user", "Alex"},              // i18n-ignore: test fixture
			{"zh_proxy_daizhuan", "代转一下最新消息", "bot_to_user", "Alex"},            // i18n-ignore: test fixture
			{"zh_proxy_daifa", "代发一下进度", "bot_to_user", "Alex"},                 // i18n-ignore: test fixture
			{"zh_proxy_dai_tongbu", "代老板同步下进展", "bot_to_user", "Alex"},          // i18n-ignore: test fixture
			{"zh_proxy_ti_zhuanda", "替他转达一下", "bot_to_user", "Alex"},            // i18n-ignore: test fixture
			{"zh_proxy_robot", "机器人收到", "bot_to_user", "Alex"},                  // i18n-ignore: test fixture
			{"zh_proxy_assistant", "助手已记录", "bot_to_user", "Alex"},              // i18n-ignore: test fixture
			{"zh_proxy_agent", "智能体已处理", "bot_to_user", "Alex"},                 // i18n-ignore: test fixture
			{"zh_proxy_autoreply", "自动回复稍后联系", "bot_to_user", "Alex"},           // i18n-ignore: test fixture
			{"zh_proxy_autosend", "自动发送通知", "bot_to_user", "Alex"},              // i18n-ignore: test fixture
			{"zh_proxy_weinin", "已为您处理", "bot_to_user", "Alex"},                 // i18n-ignore: test fixture
			{"zh_proxy_qingnin", "请您确认下", "bot_to_user", "Alex"},                // i18n-ignore: test fixture
			{"zh_proxy_bangnin", "帮您确认好了", "bot_to_user", "Alex"},               // i18n-ignore: test fixture
			{"zh_proxy_geinin", "下午给您同步", "bot_to_user", "Alex"},                // i18n-ignore: test fixture
			{"zh_proxy_xiangnin", "向您汇报进展", "bot_to_user", "Alex"},              // i18n-ignore: test fixture
			{"zh_proxy_ninhao", "您好，下午看下", "bot_to_user", "Alex"},               // i18n-ignore: test fixture
			{"zh_proxy_laoban", "老板下午看下", "bot_to_user", "Alex"},                // i18n-ignore: test fixture
			{"zh_proxy_tashuo", "他说下午看下", "bot_to_user", "Alex"},                // i18n-ignore: test fixture
			{"zh_proxy_sheshuo", "她说没问题", "bot_to_user", "Alex"},                // i18n-ignore: test fixture
			{"zh_proxy_bare_zhebian", "这边下午看下", "bot_to_user", "Alex"},          // i18n-ignore: test fixture
			{"zh_proxy_other_zhebian", "老板这边下午看下", "bot_to_user", "Alex"},       // i18n-ignore: test fixture
			{"en_proxy_on_behalf", "On behalf of Alex, checking", "bot_to_user", ""},
			{"en_proxy_on_his_behalf", "Replying on his behalf now", "bot_to_user", ""},
			{"en_proxy_on_possessive_behalf", "Sending on John's behalf", "bot_to_user", ""},
			{"en_proxy_sent_by", "Sent by automated relay", "bot_to_user", "Alex"},
			{"en_proxy_assistant", "Assistant noted this", "bot_to_user", "Alex"},
			{"en_proxy_bot", "Bot forwarding update", "bot_to_user", "Alex"},
			{"en_proxy_my_owner", "My owner will follow up", "bot_to_user", ""},
			{"en_proxy_asked_me_to", "Asked me to share this", "bot_to_user", "Alex"},
			{"en_proxy_forwarding_bare", "Forwarding this update now", "bot_to_user", "Alex"},
			{"en_proxy_auto_reply", "Auto-reply: will check later", "bot_to_user", "Alex"},
			{"en_proxy_says", "He says it is done", "bot_to_user", "Alex"},
			{"en_proxy_he_will", "He will check this afternoon", "bot_to_user", ""},
			{"en_proxy_she_confirmed", "She confirmed the rollout", "bot_to_user", ""},
			{"en_proxy_he_ll", "He'll follow up shortly", "bot_to_user", ""},
			{"en_proxy_she_s_curly", "She’s checking the logs now", "bot_to_user", ""},
			{"zh_trailing_period_soft_hint", "收到，下午我看下。", "bot_to_user", "Alex"}, // i18n-ignore: test fixture
			{"zh_cliche_soft_hint", "非常感谢", "bot_to_user", "Alex"},               // i18n-ignore: test fixture
			{"zh_exclaim_soft_hint", "收到！", "bot_to_user", "Alex"},               // i18n-ignore: test fixture
			{"en_em_dash_soft_hint", "Got it — checking now", "bot_to_user", "Alex"},
			{"en_filler_soft_hint", "Just wanted to check in", "bot_to_user", "Alex"},
			{"emoji_soft_hint", "Got it 👍", "bot_to_user", "Alex"},
			{"unprompted_commitment_hard_block", "要不我先帮你改一下", "bot_to_user", "Alex"}, // i18n-ignore: test fixture
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got, ok := TryShortCleanNoOp(tc.text, tc.direction, tc.ownerName); ok {
					t.Fatalf("TryShortCleanNoOp(%q, %q) unexpectedly matched: %q", tc.text, tc.direction, got)
				}
			})
		}
	})
}
