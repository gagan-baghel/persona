package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestPromiseCheckReminderGolden(t *testing.T) {
	for _, language := range []string{"en", "zh-Hans", "ja"} {
		t.Run(language, func(t *testing.T) {
			got := RenderPromiseCheckReminder(language)
			path := "testdata/promise_check." + language + ".golden"
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got), 0600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("reminder changed: %q", got)
			}
		})
	}
}

func TestFollowUpGoldens(t *testing.T) {
	for lang, alias := range map[string]string{"en": "English", "ja": "日本語"} {
		if RenderCadenceCheck(lang) != RenderCadenceCheck(alias) || RenderWaitCorrection(lang) != RenderWaitCorrection(alias) {
			t.Fatal(lang, alias)
		}
	}
	for _, tc := range []struct{ lang, recovery, cadence, wake string }{
		{"en", "Unresolved follow-ups (estimate 1). Check the original promises and records before acting. No new permission.", "A recurring follow-up lacks a matching schedule. Check the frequency and reconcile it within existing permission.", "The summary mentions waiting for the user, but no pending request was found. Recheck and continue within existing permission."},
		{"ja", "未確認の約束（推定1件）。元の約束と記録を照合してください。新たな許可はありません。", "定期フォローに合う予定がありません。頻度を確認し、許可の範囲で対応してください。", "要約にあるユーザー待ちに対応する依頼が見つかりません。再確認し、許可の範囲で続けてください。"},
		{"zh-Hans", "未核销承诺（估计 1 项）。请核对原承诺及记录，不新增授权。", "周期跟进承诺没有匹配的排期。请核对频率，在已有授权范围内处理。", "摘要声称在等用户，未查到对应请求。请复核，在已有授权范围内继续。"},
	} {
		if got := RenderPromiseRecovery(tc.lang, 1, []string{"abc"}, []string{""}); got != tc.recovery+"\n- abc" {
			t.Error(got)
		}
		if got := RenderCadenceCheck(tc.lang); got != tc.cadence {
			t.Error(got)
		}
		if got := RenderWaitCorrection(tc.lang); got != tc.wake {
			t.Error(got)
		}
	}
}

func TestPromiseRecoveryLabelGoldens(t *testing.T) {
	for _, tc := range []struct{ lang, want string }{
		{"en", "- a daily check\n- b weekly check\n- c recurring check\n- d follow-up\nOnly the first 4 references are shown."},
		{"ja", "- a 毎日確認\n- b 毎週確認\n- c 定期確認\n- d フォロー\n先頭の4件のみ表示。"},
		{"zh-Hans", "- a 每日核查\n- b 每周核查\n- c 定期核查\n- d 跟进\n仅列前 4 条指纹。"},
	} {
		got := RenderPromiseRecovery(tc.lang, 5, []string{"a", "b", "c", "d"}, []string{"daily check", "weekly check", "recurring check", "follow-up"})
		if !strings.HasSuffix(got, tc.want) {
			t.Error(got)
		}
	}
}
