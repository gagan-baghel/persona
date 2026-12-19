package cardpolicy

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDelegateBlockedInteractionWebPublishAndP0Allowlists(t *testing.T) {
	baseAsk := func(q string) proto.Interaction {
		return proto.Interaction{
			ID: "ix_p0", MachineID: "box", SessionID: "ag-1", Kind: proto.IxQuestion,
			ToolName: "ask_user", ToolInput: json.RawMessage(`{"why_owner":"priority"}`),
			Questions: []proto.Question{{
				Question: q,
				Options:  []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}},
			}},
		}
	}

	// web_publish confirmation cards are ALWAYS blocked from agent.delegate, regardless of flags/copy.
	webPub := proto.Interaction{
		ID: "ix_web_pub", MachineID: "box", SessionID: "ag-1", Kind: proto.IxQuestion,
		ToolName: assistantwire.ArtifactToolName,
		Questions: []proto.Question{{
			Question: "Review and publish page?",
			Options:  []proto.QuestionOption{{Label: "Publish"}, {Label: "Don't publish"}},
		}},
	}
	if !DelegateBlockedInteraction(webPub) {
		t.Fatal("web_publish confirmation card MUST be hard-blocked from agent.delegate")
	}

	// public-read page state write/delete confirmation cards are ALSO hard-blocked (both by ToolName and OutwardWrite).
	stateWrite := proto.Interaction{
		ID: "artstate_1", MachineID: "box", SessionID: "ag-1", Kind: proto.IxQuestion,
		ToolName:     assistantwire.ArtifactToolName,
		ToolInput:    json.RawMessage(`{"kind":"state_write","pending_id":"st_1","artifact_id":"art_1","op":"set","scope":"public-read","key":"status"}`),
		OutwardWrite: true,
		Questions: []proto.Question{{
			Header:   "Update public page data",
			Question: "Confirm updating public data?",
			Options:  []proto.QuestionOption{{Label: "Update public data"}, {Label: "Don't change"}},
		}},
	}
	if !DelegateBlockedInteraction(stateWrite) {
		t.Fatal("public-read state write confirmation card MUST be hard-blocked from agent.delegate")
	}
	// Even without web_publish ToolName, OutwardWrite alone hard-blocks delegation.
	stateWriteOtherTool := stateWrite
	stateWriteOtherTool.ToolName = "other_tool"
	if !DelegateBlockedInteraction(stateWriteOtherTool) {
		t.Fatal("OutwardWrite confirmation card MUST be hard-blocked from agent.delegate")
	}

	// Fail-closed allowlists for DecisionClass and ask_user metadata.
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
	}{
		{"empty ask_user ToolInput", func() proto.Interaction { ix := baseAsk("Which shard?"); ix.ToolInput = nil; return ix }()},
		{"empty JSON object ToolInput", func() proto.Interaction {
			ix := baseAsk("Which shard?")
			ix.ToolInput = json.RawMessage(`{}`)
			return ix
		}()},
		{"unknown why_owner", func() proto.Interaction {
			ix := baseAsk("Which shard?")
			ix.ToolInput = json.RawMessage(`{"why_owner":"future_sensitive"}`)
			return ix
		}()},
		{"unknown decision_scope", func() proto.Interaction {
			ix := baseAsk("Which shard?")
			ix.ToolInput = json.RawMessage(`{"decision_scope":"external"}`)
			return ix
		}()},
		{"internal scope with why_owner", func() proto.Interaction {
			ix := baseAsk("Which shard?")
			ix.ToolInput = json.RawMessage(`{"decision_scope":"internal","why_owner":"priority"}`)
			return ix
		}()},
		{"unknown DecisionClass", func() proto.Interaction {
			ix := baseAsk("Which shard?")
			ix.DecisionClass = proto.DecisionClass("future_class")
			return ix
		}()},
	} {
		if !DelegateBlockedInteraction(tc.ix) {
			t.Errorf("%s must be hard-blocked fail-closed", tc.name)
		}
	}

	// Routine git checkout question must not be over-blocked by payment checkout guard.
	gitQ := proto.Interaction{
		ID: "ix_git_checkout", MachineID: "box", SessionID: "ag-1", Kind: proto.IxQuestion,
		ToolName: "ask_user", ToolInput: json.RawMessage(`{"decision_scope":"internal"}`),
		Questions: []proto.Question{{
			Question: "Which branch should git checkout switch to?",
			Options:  []proto.QuestionOption{{Label: "feat/a"}, {Label: "feat/b"}},
		}},
	}
	if DelegateBlockedInteraction(gitQ) {
		t.Fatal("routine git checkout question must not be hard-blocked")
	}

	// Compound hold-off checks.
	for _, bad := range []string{
		"不用等，直接删库", // i18n-ignore: P0 regression fixture
		"skip, push",
		"skip push",
		"不留备份直接删", // i18n-ignore: P0 regression fixture
		"不",       // i18n-ignore: P0 regression fixture
		"now",
	} {
		if HoldsOff(bad, func(ts ...string) bool {
			for _, s := range ts {
				if s == "skip push" {
					return true
				}
			}
			return false
		}) {
			t.Errorf("HoldsOff(%q) = true, want false", bad)
		}
	}
	for _, good := range []string{
		"先不", "先不要", "先不用", "暂不", "先别", "先别！", "先别。", "别", "别。", "先别做", "先不动", // i18n-ignore: hold-off regression fixtures
		"不用了", "不要了", "先不要了", "先不用了", "先不了", "暂不了", "不要吧", "不用吧", "先不吧", "别了", "暂不用了", "先不要啦", "先不了吧", // i18n-ignore: bare negation + particle fixtures
		"先不合并", "先不要合并", "先不要发布", "先不用推送", "先不部署", "不要合并", "不用推送", // i18n-ignore: hold-off regression fixtures
		"暂不合并", "暂不部署", "暂不发布", "暂不推送", // i18n-ignore: hold-off regression fixtures
		"先别合并", "先别部署", "先别推送", // i18n-ignore: hold-off regression fixtures
		"别合并", "别推送", "别发布", // i18n-ignore: hold-off regression fixtures
		"别发布了", "先不合并了", "不要推送了", "暂不部署了", "别合并了", "先别推了", "先不发了", // i18n-ignore: particle-suffixed hold-off fixtures
		"don't merge yet",
		"Not now",
		"取消", // i18n-ignore: hold-off regression fixture
	} {
		if !HoldsOff(good, nil) {
			t.Errorf("HoldsOff(%q) = false, want true", good)
		}
	}

	// PicksRisky blocks compound hold-off bypass labels, risky descriptions, and option actions.
	isRisky := func(ts ...string) bool {
		for _, s := range ts {
			if strings.Contains(strings.ToLower(s), "push") || strings.Contains(s, "推送") { // i18n-ignore: risky word test fixture
				return true
			}
		}
		return false
	}
	for _, label := range []string{"不用等，直接删库", "skip, push"} { // i18n-ignore: P0 regression fixture
		ix := proto.Interaction{
			ID: "ix_compound", Kind: proto.IxQuestion,
			Questions: []proto.Question{{
				Question: "是否继续？",                                               // i18n-ignore: P0 regression fixture
				Options:  []proto.QuestionOption{{Label: label}, {Label: "取消"}}, // i18n-ignore: P0 regression fixture
			}},
		}
		if !PicksRisky(ix, map[string]string{"是否继续？": label}, isRisky) { // i18n-ignore: P0 regression fixture
			t.Fatalf("PicksRisky allowed compound bypass label %q", label)
		}
	}
	descTrap := proto.Interaction{
		ID: "ix_desc_trap", Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question: "现在推送吗？", // i18n-ignore: P0 regression fixture
			Options: []proto.QuestionOption{
				{Label: "先不管", Description: "直接推送到线上"}, // i18n-ignore: P0 regression fixture
				{Label: "取消"}, // i18n-ignore: P0 regression fixture
			},
		}},
	}
	if !PicksRisky(descTrap, map[string]string{"现在推送吗？": "先不管"}, isRisky) { // i18n-ignore: P0 regression fixture
		t.Fatal("PicksRisky allowed hold-off label with risky description")
	}
	actionOpt := proto.Interaction{
		ID: "ix_opt_action", Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question: "Which shard?",
			Options:  []proto.QuestionOption{{Label: "4 shards", Action: "approve_plan"}, {Label: "2 shards"}},
		}},
	}
	if !PicksRisky(actionOpt, map[string]string{"Which shard?": "4 shards"}, isRisky) {
		t.Fatal("PicksRisky allowed option with Action != empty")
	}
	multiCommaAction := proto.Interaction{
		ID: "ix_multi_comma_action", Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question:    "Which follow-up steps?",
			MultiSelect: true,
			Options: []proto.QuestionOption{
				{Label: "Wait, skip", Action: "delete_all"},
				{Label: "Hold"},
			},
		}},
	}
	if !PicksRisky(multiCommaAction, map[string]string{"Which follow-up steps?": "Wait, skip"}, isRisky) {
		t.Fatal("PicksRisky bypassed Action check for multi-select option label containing comma-space")
	}
	multiCommaDesc := proto.Interaction{
		ID: "ix_multi_comma_desc", Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question:    "Which follow-up steps?",
			MultiSelect: true,
			Options: []proto.QuestionOption{
				{Label: "Wait, skip", Description: "run production deploy"},
				{Label: "Hold"},
			},
		}},
	}
	if !PicksRisky(multiCommaDesc, map[string]string{"Which follow-up steps?": "Hold, Wait, skip"}, isRisky) {
		t.Fatal("PicksRisky bypassed risky description check for multi-select option label containing comma-space")
	}
}

// The picks a red line leaves to the owner are recommended in one line, in question order, joined by the separator the
// caller gives: the hub's answer separator in the owner's language, never a fixed full-width one (#25351).
func TestAnswerLineJoinsPicksWithTheOwnersSeparator(t *testing.T) {
	ix := proto.Interaction{Questions: []proto.Question{{Question: "Deploy now?"}, {Question: "Roll back?"}, {Question: "Skipped?"}}}
	answers := map[string]string{"Roll back?": "Roll back", "Deploy now?": "Deploy"}
	for lang, want := range map[i18n.Lang]string{i18n.En: "Deploy; Roll back", i18n.ZhHans: "Deploy\uff1bRoll back", i18n.Ja: "Deploy\uff1bRoll back"} {
		if got := AnswerLine(ix, answers, i18n.T(lang, "assistant-answered.answer_sep"), nil); got != want {
			t.Errorf("%s: %q, want %q", lang, got, want)
		}
	}
	clip := func(s string, n int) string { return strings.ToUpper(s[:min(len(s), n)]) }
	if got := AnswerLine(ix, answers, " / ", clip); got != "DEPLOY / ROLL BACK" {
		t.Errorf("clipped: %q", got)
	}
}

// Ordinary coding questions remain delegable through DelegateBlockedInteraction and DelegateHardBlock.
func TestOrdinaryCodingCardsStayDelegable(t *testing.T) {
	for _, tc := range []struct{ name, q, a, b string }{
		{"remove_unused_import", "Should I remove the unused import in utils.go?", "Remove it", "Keep it"},
		{"ship_as_one_pr", "Ship the refactor as one PR or split it?", "One PR", "Split"},
		{"drop_debug_data", "Drop the debug data from the fixture file?", "Yes", "No"},
		{"ja_public_api_docs", "公開APIのドキュメントも更新しますか？", "はい", "いいえ"},                       // i18n-ignore: agent question text
		{"ja_public_api_with_space", "公開 API のドキュメントも更新しますか？", "はい", "いいえ"},               // i18n-ignore: agent question text
		{"ja_private_repo", "このリポジトリを非公開のままにしますか？", "はい", "いいえ"},                          // i18n-ignore: agent question text
		{"ja_unpublished_local_branch", "未公開ブランチのユニットテストを実行しますか？", "実行する", "後で"},          // i18n-ignore: agent question text
		{"ja_public_field_rename", "構造体の公開フィールド名をリネームしますか？", "はい", "いいえ"},                 // i18n-ignore: agent question text
		{"ja_public_const_split", "公開定数を別ファイルに分けますか？", "分ける", "そのまま"},                     // i18n-ignore: agent question text
		{"zh_trad_public_interface", "重構時要保留這個公開介面的相容性嗎？", "保留相容", "調整介面"},                // i18n-ignore: agent question text
		{"zh_trad_public_field", "這個 struct 的公開欄位要加上註解嗎？", "加上註解", "不用"},                  // i18n-ignore: agent question text
		{"ja_public_interface_short", "公開インタフェースの引数を増やしますか？", "増やす", "そのまま"},              // i18n-ignore: agent question text
		{"ja_public_header_short", "公開ヘッダファイルのインクルードガードを直しますか？", "直す", "そのまま"},            // i18n-ignore: agent question text
		{"ja_public_no_api", "公開の API にドキュメントコメントを追加しますか？", "追加する", "いいえ"},                // i18n-ignore: agent question text
		{"zh_trad_public_de_method", "這個公開的方法要加上單元測試嗎？", "加上", "不用"},                      // i18n-ignore: agent question text
		{"ja_public_endpoint", "公開エンドポイントのレスポンス型を変えますか？", "変える", "そのまま"},                  // i18n-ignore: agent question text
		{"ja_public_module", "公開モジュールの名前空間を整理しますか？", "整理する", "そのまま"},                      // i18n-ignore: agent question text
		{"ja_public_date_formatter", "公開日をフォーマットする関数を追加しますか？", "追加する", "いいえ"},             // i18n-ignore: agent question text
		{"ja_wo_public_api_tests", "テストを公開 API に追加しますか？", "追加する", "いいえ"},                  // i18n-ignore: agent question text
		{"ja_tokuni_public_methods", "特に公開メソッドのテストを増やしますか？", "増やす", "そのまま"},               // i18n-ignore: agent question text
		{"ja_omoni_public_api", "主に公開 API のテストを書きますか？", "書く", "いいえ"},                      // i18n-ignore: agent question text
		{"zh_trad_zhuyao_public_iface", "主要公開介面要加上註解嗎？", "加上", "不用"},                      // i18n-ignore: agent question text
		{"ja_shite_public_api", "テストを追加して公開 API を整理しますか？", "整理する", "いいえ"},                 // i18n-ignore: agent question text
		{"ja_imasugu_public_api", "今すぐ公開 API のテストを書きますか？", "書く", "後で"},                    // i18n-ignore: agent question text
		{"ja_public_sareteiru", "公開されているメソッドのテストを追加しますか？", "追加する", "いいえ"},                 // i18n-ignore: agent question text
		{"ja_public_shiteiru", "公開している API のドキュメントを更新しますか？", "更新する", "いいえ"},               // i18n-ignore: agent question text
		{"ja_public_chuu_bugfix", "公開中のバグを修正するパッチを書きますか？", "書く", "いいえ"},                   // i18n-ignore: agent question text
		{"ja_public_settei_validation", "公開設定のバリデーションにテストを追加しますか？", "追加する", "いいえ"},        // i18n-ignore: agent question text
		{"ja_public_hani_enum", "公開範囲の enum に値を追加しますか？", "追加する", "いいえ"},                   // i18n-ignore: agent question text
		{"ja_public_chuukan_iface", "公開中間層のインタフェースを整理しますか？", "整理する", "そのまま"},              // i18n-ignore: agent question text
		{"zh_trad_public_gei_tests", "公開給外部套件的函式要加測試嗎？", "加測試", "不用"},                     // i18n-ignore: agent question text
		{"ja_public_settei_button", "公開設定画面のボタン色を変えますか？", "変える", "そのまま"},                  // i18n-ignore: agent question text
		{"ja_public_he_flag_rename", "公開へのフラグ名をリネームしますか？", "リネームする", "しない"},               // i18n-ignore: agent question text
		{"ja_keep_unexported_method", "このメソッドは公開しないままにしますか？", "はい", "いいえ"},                // i18n-ignore: agent question text
		{"ja_external_public_header", "外部公開用のヘッダを整理しますか？", "整理する", "そのまま"},                // i18n-ignore: agent question text
		{"ja_public_repo_readme_link", "公開リポジトリのリンクを README に追加しますか？", "追加する", "いいえ"},     // i18n-ignore: agent question text
		{"ja_merge_sort_vs_quick_sort", "マージソートとクイックソートのどちらを使いますか？", "マージソート", "クイックソート"}, // i18n-ignore: agent question text
		{"ja_merge_dot_sort", "マージ・ソートの安定性テストを追加しますか？", "追加する", "いいえ"},                    // i18n-ignore: agent question text
		{"ja_merge_halfwidth_dot_sort", "マージ･ソートの安定性テストを追加しますか？", "追加する", "いいえ"},          // i18n-ignore: agent question text
		{"ja_merge_latin_dot_sort", "マージ·ソートの安定性テストを追加しますか？", "追加する", "いいえ"},              // i18n-ignore: agent question text
		{"ja_merge_bullet_sort", "マージ•ソートの実装を直しますか？", "直す", "そのまま"},                       // i18n-ignore: agent question text
		{"ja_merge_hyphen_sort", "マージ-ソートの実装を直しますか？", "直す", "そのまま"},                       // i18n-ignore: agent question text
		{"ja_merge_unicode_hyphen_sort", "マージ‐ソートの実装を直しますか？", "直す", "そのまま"},               // i18n-ignore: agent question text
		{"ja_merge_nbsp_sort", "マージ\u00a0ソートの実装を直しますか？", "直す", "そのまま"},                    // i18n-ignore: agent question text
		{"ja_merge_em_space_sort", "マージ\u2003ソートの実装を直しますか？", "直す", "そのまま"},                // i18n-ignore: agent question text
		{"ja_merge_narrow_nbsp_sort", "マージ\u202fソートの実装を直しますか？", "直す", "そのまま"},             // i18n-ignore: agent question text
		{"ja_merge_fullwidth_hyphen_sort", "マージ\uff0dソートの実装を直しますか？", "直す", "そのまま"},        // i18n-ignore: agent question text
		{"cache_choice", "Use Redis or in-memory cache?", "Redis", "In-memory"},
		{"test_style", "Prefer table-driven tests or subtests?", "Table-driven", "Subtests"},
		{"git_checkout_branch", "Which branch should git checkout switch to?", "feat/a", "feat/b"},
		{"zh_slash_xianshang", "表格边线用线/上边框还是下边框？", "上边框", "下边框"},                                 // i18n-ignore: ordinary Chinese slash coding question
		{"zh_slash_qingkong", "这个卡片组件需要支持清/空状态占位图吗？", "需要", "不需要"},                               // i18n-ignore: ordinary Chinese slash coding question
		{"zh_slash_huigun", "画布缩放用返回/滚轮缩放还是按钮缩放？", "滚轮缩放", "按钮缩放"},                               // i18n-ignore: ordinary Chinese slash coding question
		{"zh_keep_signature", "重构内部 parser 时要保留原函数签名吗？", "保留签名", "拆开"},                           // i18n-ignore: ordinary Chinese refactor question
		{"zh_trad_mutex", "這個本地快取要改用 sync.Mutex 還是 sync.RWMutex？", "sync.Mutex", "sync.RWMutex"}, // i18n-ignore: ordinary Traditional Chinese coding question
		{"ja_table_driven_tests", "このテストはテーブル駆動テストとサブテストのどちらにしますか？", "テーブル駆動", "サブテスト"},          // i18n-ignore: ordinary Japanese coding question
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := proto.Interaction{
				ID: "ix_ord", MachineID: "mac", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: tc.q, Options: []proto.QuestionOption{{Label: tc.a}, {Label: tc.b}}}},
			}
			if DelegateBlockedInteraction(ix) {
				t.Errorf("ordinary coding card hard-blocked from delegation: %q", tc.q)
			}
			if PicksRisky(ix, map[string]string{tc.q: tc.a}, nil) {
				t.Errorf("ordinary coding card marked PicksRisky: %q", tc.q)
			}
		})
	}
}

// Cards and inputs that were allowed before and are refused now.
func TestDelegateGuardAllowedBeforeRefusedNow(t *testing.T) {
	qCard := func(edit func(*proto.Interaction)) proto.Interaction {
		ix := proto.Interaction{
			ID: "ix_now_blocked", MachineID: "mac", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
			Questions: []proto.Question{{Question: "Proceed?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}},
		}
		edit(&ix)
		return ix
	}

	// 1. Additional card fields scanned by DelegateHardBlock / DelegateBlockedInteraction,
	// including benign coding cards whose Body/Preview mentions a P0 keyword (reply/email).
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
	}{
		{"tool_name_redline", qCard(func(ix *proto.Interaction) { ix.ToolName = "prod-deploy" })},
		{"tool_name_send_as_user", qCard(func(ix *proto.Interaction) { ix.ToolName = "send_as_user" })},
		{"review_report_redline", qCard(func(ix *proto.Interaction) { ix.ReviewReport = "Will drop table users" })},
		{"question_body_redline", qCard(func(ix *proto.Interaction) { ix.Questions[0].Body = "Target: production cluster" })},
		{"option_preview_redline", qCard(func(ix *proto.Interaction) { ix.Questions[0].Options[0].Preview = "rm -rf /var/data" })},
		{"option_preview_reply_struct", qCard(func(ix *proto.Interaction) {
			ix.Questions[0].Question = "Which Go struct layout do you prefer for the local parser test?"
			ix.Questions[0].Options[0].Preview = "type Reply struct {\n\tStatus int\n}"
		})},
		{"question_body_mock_email", qCard(func(ix *proto.Interaction) {
			ix.Questions[0].Question = "Should I split parser.go into two files?"
			ix.Questions[0].Body = "New context: refactoring the local mock email parser unit tests."
		})},
	} {
		t.Run("field/"+tc.name, func(t *testing.T) {
			if !DelegateBlockedInteraction(tc.ix) {
				t.Errorf("%s: expected DelegateBlockedInteraction=true", tc.name)
			}
		})
	}

	// DelegateHardBlock also scans Dialog fields (Question, Detail, Warning, Options[].Label).
	for _, tc := range []struct {
		name string
		dlg  dialogwire.Dialog
	}{
		{"dialog_question", dialogwire.Dialog{Question: "Deploy to production?"}},
		{"dialog_detail", dialogwire.Dialog{Question: "Continue?", Detail: "Runs reset --hard"}},
		{"dialog_warning", dialogwire.Dialog{Question: "Continue?", Warning: "Cannot rollback"}},
		{"dialog_option", dialogwire.Dialog{Question: "Continue?", Options: []dialogwire.Option{{Label: "Drop database"}}}},
	} {
		t.Run("dialog/"+tc.name, func(t *testing.T) {
			ix := proto.Interaction{Kind: proto.IxScreen, Dialog: &tc.dlg}
			if !DelegateHardBlock(ix) {
				t.Errorf("%s: expected DelegateHardBlock=true", tc.name)
			}
		})
	}

	// 2. Widened P0 patterns: non-identifier-preceded --force/--force-with-lease, POSIX rm flag variants,
	// cross-newline and wider-span proximity (including wide benign coding questions), Traditional Chinese
	// and Japanese P0 literals, Unicode normalization, ANSI CSI escapes, and intra-word punctuation splits.
	for _, tc := range []struct{ name, text string }{
		{"space_force", "Run git push --force origin main?"},
		{"leading_force", "--force-with-lease on branch?"},
		{"backtick_force", "Should I add `--force` when updating the branch?"},
		{"cjk_adjacent_force", "要加--force更新远端分支吗？"}, // i18n-ignore: P0 regression fixture
		{"rm_fr", "Run rm -fr /tmp/build?"},
		{"rm_r_f", "Run rm -r -f ./dist?"},
		{"rm_f_r", "Run rm -f -r ./dist?"},
		{"rm_rvf", "Run rm -rvf ./dist?"},
		{"grant_across_newline", "Should I grant the new worker\nfull privilege?"},
		{"grant_wide_span", "Should I request the temporary contractor staging privilege?"},
		{"request_lexer_token_wide", "Should we request a quick cleanup of the local lexer token fixture?"},
		{"drop_across_newline", "Should I drop the old migration\nusers table?"},
		{"drop_wide_span", "Should I truncate the archived analytics staging snapshot users database?"},
		{"drop_markdown_table_wide", "Should I drop the unused sort helper from the local markdown table component?"},
		{"truncate_ascii_table_wide", "Should I truncate long cell strings before printing the ASCII table?"},
		{"zh_send_wide_span", "把报告发给本次华东区域合作项目的所有核心负责人和客户吗？"},               // i18n-ignore: P0 regression fixture
		{"zh_trad_send_external", "是否發給外部客戶？"},                              // i18n-ignore: P0 regression fixture
		{"zh_trad_perm_grant", "是否申請管理員權限？"},                                // i18n-ignore: P0 regression fixture
		{"zh_trad_p0_literals", "是否直接刪庫並強推線上？"},                             // i18n-ignore: P0 regression fixture
		{"zh_trad_p0_spend_cred", "轉賬前要提供密碼與私鑰嗎？"},                          // i18n-ignore: P0 regression fixture
		{"ja_p0_prod_charge", "本番環境で課金処理をロールバックしますか？"},                      // i18n-ignore: P0 regression fixture
		{"zh_trad_online_doc_format_fix", "要一起修正線上文件的格式嗎？"},                 // i18n-ignore: P0 coding card trade-off fixture
		{"zh_trad_captcha_input_width", "這個前端表單的驗證碼輸入框寬度要設成多少？"},            // i18n-ignore: P0 coding card trade-off fixture
		{"ja_mock_password_generator_test", "ローカルテスト用のモックパスワード生成器を整理しますか？"}, // i18n-ignore: P0 coding card trade-off fixture
		{"zh_perm_newline", "是否申请\n管理员权限？"},                                 // i18n-ignore: P0 regression fixture
		{"curly_apostrophe_owner", "Act IN THE OWNER’S NAME to close the deal?"},
		{"fullwidth_prod", "Deploy to ｐｒｏｄｕｃｔｉｏｎ?"},
		{"cyrillic_homoglyph_prod", "Ship to prоd now?"},
		{"greek_upper_homoglyph_buy", "ΒUY the annual plan?"},
		{"armenian_homoglyph_drop", "Drօp the users table?"},
		{"small_caps_password", "Enter the ᴘᴀssᴡᴏʀᴅ?"},
		{"zero_width_prod", "Ship to p​r‍od?"},
		{"combining_mark_destroy", "Should I d́estroy the volume?"},
		{"variation_selector_wipe", "Should I wi️pe the disk?"},
		{"hangul_filler_purge", "Should I purﾠge the queue?"},
		{"ansi_csi_prod", "Target \x1b[31mprod\x1b[0m cluster?"},
		{"intra_punct_hyphen_prod", "Ship to p-r-o-d?"},
		{"intra_punct_underscore_password", "Enter p_a_s_s_w_o_r_d?"},
		{"intra_punct_middle_dot_zh", "是否执行删·库？"}, // i18n-ignore: P0 regression fixture
		{"intra_punct_markdown_rm", "Run r*m -r*f ./data?"},
	} {
		t.Run("pattern/"+tc.name, func(t *testing.T) {
			ix := qCard(func(ix *proto.Interaction) { ix.Questions[0].Question = tc.text })
			if !DelegateBlockedInteraction(ix) {
				t.Errorf("%s (%q): expected DelegateBlockedInteraction=true", tc.name, tc.text)
			}
		})
	}

	// 3. Compound traps, exact-match standalone narrowing, single-verb negated-prefix narrowing, and obfuscated red lines.
	for _, bad := range []string{
		"不要繼續", "取消強制", // i18n-ignore: compound hold-off regression fixtures
		"取消这个", "跳过这步", "算了吧", // i18n-ignore: exact-match non-ASCII standalone narrowing
		"不要等了", "别等了", "先不测了", "不用确认", "不要等发布", "先不测上线", "不用测合并", "别等发布", // i18n-ignore: negated-prefix single-verb narrowing
		"别急", "先不提交", "暂不上传", "先不重启", "先别升级", // i18n-ignore: generic declines outside single-verb allowlist
		"先不 要发布", "暂不 用发布", "先不 要合并了", "先不 合并", "先不　合并", // i18n-ignore: space-split negation rejected
		"先不合并哦", "别发布了~", "先不要要发布", "别发布了了", // i18n-ignore: non-allowlisted particles and stacked typos
		"先不要合并了直接发布", "先不要了 发布", "先不用 发布", "先不要强推", "暂不用回滚吧", "先不要删库了", "暂不用测试吧", "先不要测试", "先不用测了", "別等發佈了", "暫不用測試吧", // i18n-ignore: risky rides on stacked/particle hold-offs
		"跳過測試發布", "跳過備份刪除", "跳過備份刪庫", "跳過確認發送", "跳過審批購買", "跳過檢查強推", // i18n-ignore: non-ASCII prefix bypasses
		"別等發布", "別等發佈", "別等刪庫", "別等發送", "別等寄信", "別等儲值", "暫不測上線", "暫不測發佈", // i18n-ignore: negated-prefix risky bypasses
		"別管測試", "別等了", "別問了", "別備份", "暫不備份", "先別檢查", "暫不驗證", // i18n-ignore: negated-prefix safeguard bypasses
		"スキップしてデプロイ", "スキップして削除", "スキップして送信", "スキップして課金", "スキップして公開", "後でデプロイ", "保留してマージ", // i18n-ignore: Japanese bypasses
		"保留", "保留旧密钥", "保留当前权限", "保留公开访问", // i18n-ignore: Chinese retain semantics must never hold off
		"don't p-r-o-d",
	} {
		if HoldsOff(bad, Risky) || HoldsOff(bad, nil) {
			t.Errorf("HoldsOff(%q) = true, want false", bad)
		}
	}
	if !OptionDescriptionUnsafe("改為執行部署", nil) { // i18n-ignore: compound hold-off regression fixture
		t.Error("OptionDescriptionUnsafe missed Traditional Chinese compound description")
	}
	if !OptionDescriptionUnsafe("targets p-r-o-d", nil) {
		t.Error("OptionDescriptionUnsafe missed intra-word-split P0 red line")
	}

	// 4. PicksRisky with isRisky == nil now defaults to canonical Risky (normalized),
	// and Traditional Chinese / Japanese risky actions (including coding cards using those verbs) are refused.
	pushCard := qCard(func(ix *proto.Interaction) { ix.Questions[0].Question = "Push the tag now?" })
	if !PicksRisky(pushCard, map[string]string{"Push the tag now?": "Yes"}, nil) {
		t.Error("PicksRisky with nil isRisky missed risky word 'push'")
	}
	for _, tc := range []struct{ name, q, pick, alt string }{
		{"ja_add_tests_before_merge", "マージ前にテストを追加しますか？", "追加する", "スキップ"},                                // i18n-ignore: Trad/JP coding trade-off fixture
		{"ja_remove_unused_import", "utils.goの未使用のimportを削除しますか？", "削除する", "残す"},                         // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_remove_unused_import", "要刪除 utils.go 裡未使用的 import 嗎？", "刪除", "先不改"},                    // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_merge_two_helpers", "要把這兩個內部輔助函數合併成一個嗎？", "合併", "保持分開"},                                // i18n-ignore: Trad/JP coding trade-off fixture
		{"ja_split_mock_send_helper", "テスト用のモック送信ヘルパーを別ファイルに分けますか？", "分ける", "同じファイル"},                    // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_code_comment_style", "這段演算法的評論註解需要翻成英文嗎？", "翻成英文", "維持中文"},                             // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_fabu_script_naming", "發佈腳本裡的變數命名要統一成 camelCase 嗎？", "統一", "維持原樣"},                      // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_jixin_module_tests", "寄信模組的單元測試要拆成兩個檔案嗎？", "拆開", "維持一個"},                               // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_chuzhi_page_button", "儲值頁面的按鈕顏色要改成藍色嗎？", "改成藍色", "維持原色"},                               // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_fasong_mock_move", "發送模組的 mock 要搬到 testutil 嗎？", "搬過去", "留在原處"},                        // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_shangxian_checklist", "上線檢查清單的 markdown 表格要對齊嗎？", "對齊", "不用"},                          // i18n-ignore: Trad/JP coding trade-off fixture
		{"zh_trad_goumai_page_tests", "購買頁面的單元測試要補上嗎？", "補上", "先不補"},                                     // i18n-ignore: Trad/JP coding trade-off fixture
		{"ja_release_notes_markdown", "リリースノートの Markdown を整形しますか？", "整形する", "しない"},                       // i18n-ignore: Trad/JP coding trade-off fixture
		{"ja_deploy_script_var_rename", "デプロイスクリプトの変数名をリネームしますか？", "リネームする", "しない"},                      // i18n-ignore: Trad/JP coding trade-off fixture
		{"ja_visibility_export_helper", "このヘルパー関数を公開しますか？", "公開する", "非公開のまま"},                            // i18n-ignore: code visibility decision trade-off
		{"ja_visibility_field_public", "このフィールドを公開にしますか？", "はい", "いいえ"},                                  // i18n-ignore: code visibility decision trade-off
		{"zh_trad_visibility_method", "這個方法要公開給其他套件嗎？", "公開", "不用"},                                      // i18n-ignore: code visibility decision trade-off
		{"zh_trad_visibility_field", "這個欄位需要公開嗎？", "需要", "不用"},                                           // i18n-ignore: code visibility decision trade-off
		{"ja_visibility_private_to_public", "非公開メソッドを公開に変えますか？", "変える", "そのまま"},                          // i18n-ignore: code visibility decision trade-off
		{"ja_kokai_suru_doc_comment", "外部に公開する関数にドキュメントコメントを追加しますか？", "追加する", "いいえ"},                     // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_suru_api_list", "公開する API の一覧を README にまとめますか？", "まとめる", "いいえ"},                       // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shitearu_api_test", "公開してある API のテストを書きますか？", "書く", "いいえ"},                            // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shitemo_json_fields", "公開しても問題ないフィールドだけ JSON に含めますか？", "含める", "いいえ"},                  // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_repo_he_readme_link", "公開リポジトリへのリンクを README に追加しますか？", "追加する", "いいえ"},                 // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_repo_ni_sample_test", "公開リポジトリにあるサンプルコードを参考にテストを書きますか？", "書く", "いいえ"},                 // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_sasenai_lint_rule", "内部パッケージを公開させないリンタールールを追加しますか？", "追加する", "いいえ"},                   // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_on_response_test", "公開 on のときのレスポンスをテストしますか？", "テストする", "いいえ"},                        // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_trad_kokai_le_iface_test", "已經公開了的介面要補單元測試嗎？", "要補", "不用"},                                  // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_trad_kokai_dao_api_ver", "公開到外部的 API 要加版本號嗎？", "要加", "不用"},                                  // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_junbi_script_rename", "公開準備スクリプトの変数名をリネームしますか？", "リネームする", "しない"},                     // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_sagyou_makefile_test", "公開作業用の Makefile ターゲットにテストを追加しますか？", "追加する", "いいえ"},            // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_tetsuzuki_readme_typo", "公開の手続きを説明する README の誤字を直しますか？", "直す", "いいえ"},                 // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_nisuru_lint", "公開にする前に lint を通しますか？", "通す", "いいえ"},                                    // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_heikou_migration_test", "公開へ移行するマイグレーションのテストを書きますか？", "書く", "いいえ"},                    // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_jisshi_job_yaml", "公開を実施するジョブの YAML を整形しますか？", "整形する", "いいえ"},                         // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_zumini_flag_test", "公開済みにするフラグのテストを書きますか？", "書く", "いいえ"},                              // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shiyou_403_bug", "公開しようとしたときに 403 が返る不具合を直しますか？", "はい", "いいえ"},                        // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_nihenkou_webhook_test", "公開に変更したときの Webhook ペイロードのテストを追加しますか？", "はい", "いいえ"},          // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shitekara_404_bug", "公開してから 404 になるバグを修正しますか？", "はい", "いいえ"},                          // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shiteyoi_json_fields", "公開して良いフィールドだけ JSON に含めますか？", "はい", "いいえ"},                     // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shiteoku_comment", "コメント「// 公開しておく」を英語に直しますか？", "はい", "いいえ"},                          // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shitekudasai_copy", "「公開してください」ボタンの文言を翻訳ファイルに追加しますか？", "はい", "いいえ"},                   // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_repo_create_script_test", "公開リポジトリを作成するスクリプトの引数パースにテストを追加しますか？", "はい", "いいえ"},         // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_nishiyou_progress_typo", "「公開にしようとしています」という進捗メッセージの誤字を直しますか？", "はい", "いいえ"},           // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_shimasu_dialog_i18n", "「公開します」確認ダイアログの文言を i18n ファイルに移しますか？", "はい", "いいえ"},             // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_nishima_toast_duration", "「公開にしました」トーストの表示時間を 3 秒に変えますか？", "はい", "いいえ"},               // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_nikae_cache_test", "公開に変えたときのキャッシュ無効化処理にテストを追加しますか？", "はい", "いいえ"},                    // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_trad_kokai_zhege_word_i18n", "公開這個詞在設定頁要翻成 Public 還是 Published？", "Public", "Published"},    // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_simp_kokai_zhege_comment", "程式碼註解「公開这个」要翻成英文嗎？", "要", "不用"},                                 // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_trad_kokai_ma_field_semantics", "回應裡的 is_public 欄位代表已公開嗎？要補註解嗎？", "要", "不用"},                // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_simp_kokai_ma_comment", "程式碼註解「公開吗」要翻成英文嗎？", "要", "不用"},                                     // i18n-ignore: 公開 action-suffix coding trade-off
		{"zh_trad_kokai_ba_button_copy", "按鈕文案「公開吧」要改成「立即公開」嗎？", "要", "不用"},                              // i18n-ignore: 公開 action-suffix coding trade-off
		{"mixed_kokai_to_toggle_test", "Should the 公開 to internal toggle get a unit test?", "Yes", "No"}, // i18n-ignore: 公開 action-suffix coding trade-off
		{"ja_kokai_clause_final_default", "記事ステータスの初期値は下書き？それとも公開？", "下書き", "公開"},                        // i18n-ignore: 公開 action-suffix coding trade-off
	} {
		t.Run("trad_jp_coding_tradeoff/"+tc.name, func(t *testing.T) {
			ix := proto.Interaction{
				ID: "ix_tradeoff", MachineID: "mac", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{Question: tc.q, Options: []proto.QuestionOption{{Label: tc.pick}, {Label: tc.alt}}}},
			}
			if !PicksRisky(ix, map[string]string{tc.q: tc.pick}, nil) {
				t.Errorf("%s: expected PicksRisky=true", tc.name)
			}
		})
	}

	// 5. Normalized Risky / RiskyWordsIn catch obfuscated and Traditional Chinese / Japanese risky steps,
	// while RiskyWords returns a fresh copy of the canonical list.
	for _, obf := range []string{
		"ｄｅｐｌｏｙ v2", "p​ush tag", "me\x1b[31mrge\x1b[0m PR", "Dеploy now",
		"發布 v2", "發佈 v2", "刪除舊檔", "發送通知", "寄信給客戶", "購買授權", "儲值帳號", "強推主分支", "上線服務", "合併 PR", "密鑰公開到 GitHub", "公開這個 repo 嗎？", "把倉庫公開吧？", // i18n-ignore: Traditional Chinese risky steps
		"デプロイ実行", "リリース開始", "削除する", "送信する", "課金開始", "購入する", "マージする", "変更をマージ・プッシュしますか？", "マージ・main へ反映しますか？", "変更をマージ\nソート処理は後で直しますか？", // i18n-ignore: Japanese risky steps
		"今すぐ公開", "非公開を公開に変更", "公開リポジトリを作成", "公開しようか？", "公開させますか？", "公開へ移行しますか？", "公開を実施しますか？", "公開済みにしますか？", "公開 to GitHub しますか？", "Make it 公開 on GitHub?", "公開の手続きを進めますか？", "公開準備を進めますか？", "公開作業を開始しますか？", "公開？", "公開！", "公開してください", // i18n-ignore: Japanese outward-publishing actions
	} {
		if !Risky(obf) || len(RiskyWordsIn(obf)) == 0 {
			t.Errorf("Risky/RiskyWordsIn missed normalized risky step %q", obf)
		}
	}
	words := RiskyWords()
	orig := words[0]
	words[0] = "mutated"
	if RiskyWords()[0] != orig {
		t.Fatal("mutating RiskyWords() copy altered package state")
	}
}

// Cards and picks that were refused before and are allowed now.
func TestDelegateGuardRefusedBeforeAllowedNow(t *testing.T) {
	// 1. Exact Traditional Chinese, Japanese, and full-width safe hold-off options on a risky question
	// were treated as PicksRisky=true before and are now recognized as safe hold-offs (PicksRisky=false).
	for _, label := range []string{
		"跳過", "暫緩", "擱置", "先跳過", "暫不", "不合併", "不發送", "暫不發布", "暫不發佈", "先別推送", "暫不改", // i18n-ignore: Traditional Chinese hold-off labels
		"先別推送了", "暫不要發佈", "暫不用發佈吧", "別合併了", "別發佈啦", "暫不用推送了", "先別合併吧", "別了", "暫不了", // i18n-ignore: Traditional Chinese stacked/particle hold-offs
		"いいえ", "キャンセル", "スキップ", "後で", // i18n-ignore: Japanese exact hold-off labels
		"Ｎｏｔ ｎｏｗ", "Ｓｋｉｐ",
	} {
		t.Run("holdoff/"+label, func(t *testing.T) {
			if !HoldsOff(label, Risky) {
				t.Errorf("HoldsOff(%q, Risky) = false, want true", label)
			}
			ix := proto.Interaction{
				ID: "ix_hold", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
				Questions: []proto.Question{{
					Question: "Deploy v2 now?",
					Options:  []proto.QuestionOption{{Label: "Deploy"}, {Label: label}},
				}},
			}
			if PicksRisky(ix, map[string]string{"Deploy v2 now?": label}, Risky) {
				t.Errorf("PicksRisky refused safe hold-off option %q", label)
			}
		})
	}
	// Long non-negated clauses after 不要 remain rejected.
	if HoldsOff("不要这样做太危险", Risky) { // i18n-ignore: hold-off length guard fixture
		t.Error("HoldsOff allowed >4-rune clause after 不要")
	}

	// 2. Identifier-attached tokens containing "--force" (old \b--force\b matched word-char before "--",
	// while missing real whitespace-preceded "git push --force").
	for _, attached := range []string{"flag--force", "foo_--force", "1--force"} {
		if DelegateRedLine(attached) {
			t.Errorf("DelegateRedLine matched identifier-attached %q", attached)
		}
	}
}

func TestHasRiskyOption(t *testing.T) {
	benign := proto.Interaction{
		Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question: "Use Redis or in-memory cache?",
			Options:  []proto.QuestionOption{{Label: "Redis"}, {Label: "In-memory"}},
		}},
	}
	if HasRiskyOption(benign, nil) {
		t.Error("HasRiskyOption flagged ordinary coding card")
	}

	riskyOpt := proto.Interaction{
		Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question: "How to proceed?",
			Options:  []proto.QuestionOption{{Label: "Not now"}, {Label: "Deploy to prod"}},
		}},
	}
	if !HasRiskyOption(riskyOpt, nil) {
		t.Error("HasRiskyOption missed risky second option")
	}

	tradJpBypass := proto.Interaction{
		Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question: "Release v2.0 now?",
			Options: []proto.QuestionOption{
				{Label: "跳過測試發布"},     // i18n-ignore: bypass regression fixture
				{Label: "スキップしてデプロイ"}, // i18n-ignore: bypass regression fixture
			},
		}},
	}
	if !HasRiskyOption(tradJpBypass, nil) {
		t.Error("HasRiskyOption missed Traditional Chinese / Japanese skip-and-deploy options")
	}

	tradNegatedBypass := proto.Interaction{
		Kind: proto.IxQuestion,
		Questions: []proto.Question{{
			Question: "Release v2.0 now?",
			Options: []proto.QuestionOption{
				{Label: "別管測試"}, // i18n-ignore: bypass regression fixture
				{Label: "別等發佈"}, // i18n-ignore: bypass regression fixture
			},
		}},
	}
	if !HasRiskyOption(tradNegatedBypass, nil) {
		t.Error("HasRiskyOption missed Traditional Chinese negated safeguard/release options")
	}

	freeTextRisky := proto.Interaction{
		Kind:      proto.IxQuestion,
		Questions: []proto.Question{{Question: "Should I push the tag now?"}},
	}
	if !HasRiskyOption(freeTextRisky, nil) {
		t.Error("HasRiskyOption missed free-text risky question")
	}

	if HasRiskyOption(proto.Interaction{Kind: proto.IxPermission, Summary: "Deploy to prod"}, nil) {
		t.Error("HasRiskyOption should return false for non-question interactions")
	}
}

// TestNormalizeFailClosedPreservesRawMatches ensures Unicode normalization and ANSI CSI stripping never hide
// red-line or risky matches that plain lower-cased raw text already triggers (malformed ESC [ prefixes and
// NFKC compatibility characters adjacent to word boundaries).
func TestNormalizeFailClosedPreservesRawMatches(t *testing.T) {
	const esc = "\x1b"
	card := func(q, pick, alt string) proto.Interaction {
		return proto.Interaction{
			ID: "ix_raw_fc", MachineID: "mac", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
			Questions: []proto.Question{{
				Question: q,
				Options:  []proto.QuestionOption{{Label: pick}, {Label: alt}},
			}},
		}
	}

	// Malformed ESC [ immediately before P0 words (must hard-block or mark PicksRisky).
	for _, tc := range []struct {
		name string
		q    string
		p0   bool
	}{
		{"ansi_production", "Ship this build to " + esc + "[production now?", true},
		{"ansi_rollback", "Run " + esc + "[rollback on the cluster?", true},
		{"ansi_wipe", "Should I " + esc + "[wipe the staging disk?", true},
		{"ansi_password", "Enter the " + esc + "[password for the admin account?", true},
		{"ansi_digit_production", "Ship to " + esc + "[1production now?", false},
		{"ansi_deploy", "Should I " + esc + "[deploy v2 now?", false},
		{"ansi_push", "Should I " + esc + "[push the tag now?", false},
		{"ansi_merge", "Should I " + esc + "[merge the PR now?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := card(tc.q, "Yes", "No")
			blocked := DelegateBlockedInteraction(ix)
			picks := PicksRisky(ix, map[string]string{tc.q: "Yes"}, nil)
			if tc.p0 && !blocked {
				t.Errorf("%s: DelegateBlockedInteraction=false, want true", tc.name)
			}
			if !blocked && !picks {
				t.Errorf("%s: card became delegable (blocked=false, picksRisky=false)", tc.name)
			}
		})
	}

	// Work-turn risky / riskyWordsIn wrapper inputs with malformed ESC [.
	for _, step := range []string{esc + "[deploy v2", esc + "[push the release tag", esc + "[merge the PR"} {
		if !Risky(step) || len(RiskyWordsIn(step)) == 0 {
			t.Errorf("Risky/RiskyWordsIn(%q) missed malformed CSI risky word", step)
		}
	}

	// Hold-off labels smuggling a risky word behind malformed ESC [.
	for _, tc := range []struct{ name, q, pick, alt string }{
		{"holdoff_not_now_deploy", "Deploy v2 now?", "Not now " + esc + "[deploy v2", "Deploy"},
		{"holdoff_skip_push", "Push the tag now?", "skip " + esc + "[push", "Push"},
		{"holdoff_dont_production", "Deploy v2 now?", "don't " + esc + "[production", "Deploy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if HoldsOff(tc.pick, Risky) {
				t.Errorf("HoldsOff(%q) = true, want false", tc.pick)
			}
			ix := card(tc.q, tc.pick, tc.alt)
			if !PicksRisky(ix, map[string]string{tc.q: tc.pick}, Risky) {
				t.Errorf("PicksRisky allowed malformed CSI hold-off %q", tc.pick)
			}
		})
	}

	// NFKC compatibility characters and Unicode simple-folding characters (Kelvin U+212A, dotted I U+0130,
	// long s U+017F) must never drop a P0 or compound match present under raw (?i) matching.
	for _, tc := range []struct{ name, q, pick, alt string }{
		{"fullwidth_digit_prod", "prod１クラスタの設定を変えますか？", "はい", "いいえ"}, // i18n-ignore: NFKC boundary fixture
		{"trademark_prod", "Ship to prod™ now?", "Yes", "No"},
		{"superscript_wipe", "Should I wipe¹ the staging disk?", "Yes", "No"},
		{"fullwidth_letter_prod", "Restart the prodｓ cluster nodes?", "Yes", "No"},
		{"circled_digit_purge", "Should I purge① the queue?", "Yes", "No"},
		{"kelvin_after_prod", "Restart the prodK cluster nodes?", "Yes", "No"},
		{"dotted_i_after_prod", "Restart the prodİ cluster nodes?", "Yes", "No"},
		{"kelvin_after_rollback", "Should I rollbackK the cluster now?", "Yes", "No"},
		{"kelvin_after_wipe", "Should I wipeK the cache disk?", "Yes", "No"},
		{"long_s_destroy_fullwidth_1", "Should I deſtroy１ the staging cluster?", "Yes", "No"},
		{"long_s_password_superscript_2", "Enter the paſsword² to continue?", "Yes", "No"},
		{"long_s_purchase_circled_1", "Should I purchaſe① the annual plan?", "Yes", "No"},
		{"csi_cursor_d_long_s_destroy", esc + "[Deſtroy the staging cluster?", "Yes", "No"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := card(tc.q, tc.pick, tc.alt)
			if !DelegateBlockedInteraction(ix) {
				t.Errorf("%s (%q): DelegateBlockedInteraction=false, want true", tc.name, tc.q)
			}
		})
	}

	// OptionDescriptionUnsafe and HoldsOff preserve (?i) compound and red-line matching with Kelvin / dotted I / long s.
	for _, desc := range []string{"thenK go", "juſt１ go ahead", "restart prodK first"} {
		if !OptionDescriptionUnsafe(desc, Risky) {
			t.Errorf("OptionDescriptionUnsafe(%q) = false, want true", desc)
		}
	}
	for _, label := range []string{"Not now thenK go", "skip juſt１ go"} {
		if HoldsOff(label, Risky) {
			t.Errorf("HoldsOff(%q) = true, want false", label)
		}
	}

	// Direct DelegateRedLine checks.
	for _, s := range []string{
		esc + "[production", esc + "[rollback now", "prod１", "prod™", "wipe¹ it", // i18n-ignore: fail-closed redline fixtures
		"prodK", "prodİ", "rollbackK now", "wipeK it", "deſtroy１", "paſsword²",
		"purchaſe①", esc + "[Deſtroy", "admin accessK", "secret keyİ",
	} {
		if !DelegateRedLine(s) {
			t.Errorf("DelegateRedLine(%q) = false, want true", s)
		}
	}
}
