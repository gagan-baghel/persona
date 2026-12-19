// Package acceptlanding holds the deterministic, model-free rules behind the
// acceptance landing guards: goal-vs-delivery alignment, unlanded-delivery
// follow-up requirement, structured cross-conversation handoff detection and
// stale-card topic reply classification/receipt throttling.
//
// It is a leaf component: it knows only wire types, closeout parsing and the
// transcript item shape, never the assistant root Service. The root package
// owns settings, brief reads and turn attribution and calls these rules.
//
//persona:layer application
package acceptlanding

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// GoalLandingPattern matches a goal/completion request that asks for a merge,
// PR, release or deployment. It matches source data (the owner's goal text in
// any language), not UI copy, hence the i18n-ignore annotations.
var GoalLandingPattern = lazyre.New(`(?i)(?:pull[[:space:]]*request|\bPR\b|merge(?:d|ing|able)?(?:[[:space:]]+(?:it[[:space:]]+|this[[:space:]]+|the[[:space:]]+)?(?:pr|pull[[:space:]]*request|upstream|main|master|branch))?|merged?[[:space:]]+(?:into|to)[[:space:]]+|submit[[:space:]]+(?:a[[:space:]]+)?(?:pr|pull[[:space:]]*request)|合入|可合入|合并(?:到|至|进|入)?(?:上游|主干|主分支|主线|main|master|upstream|分支)?|提交[[:space:]]*(?:个|一个)?[[:space:]]*PR|提[[:space:]]*PR|プルリクエスト|プルリク|\bdeploy(?:ed|ment|ing)?\b|roll[[:space:]]?out|release[[:space:]]+(?:it|this)?|\bship(?:ped|ping)?\b|go[[:space:]]live|上线|发布|部署|上线发布|リリース|デプロイ|公開)`) // i18n-ignore: goal text supplied by the owner

// GoalLocalOnlyPattern matches an explicit clause that the goal itself is only
// local work (no push / PR). A negation inside the goal cancels the demand.
var GoalLocalOnlyPattern = lazyre.New(`(?i)(?:local[[:space:]]+(?:commit|branch|only)|commit(?:ted)?[[:space:]]+locally|do[[:space:]]+not[[:space:]]+(?:push|open|create|submit)[^;；\n.,，。!?！？]*(?:pr|pull[[:space:]]*request|push)|no[[:space:]]+(?:push|pr|pull[[:space:]]*request)[^;；\n.,，。!?！？]*|only[[:space:]]+local|只(?:要|需|做|本地)?[[:space:]]*(?:本地)?[[:space:]]*commit|仅[[:space:]]*(?:本地|local)[^;；\n]*|不[[:space:]]*(?:push|推送|建|开|提)[^;；\n]*(?:PR|pr|pull|请求|合并|上游)?|ローカル[[:space:]]*コミット[[:space:]]*のみ|push[[:space:]]*しない)`) // i18n-ignore: goal text supplied by the owner

// LocalDeliveryPattern matches evidence that the delivery stopped at a local
// commit/branch. Strong signal: it directly names local-only work.
var LocalDeliveryPattern = lazyre.New(`(?i)(?:local[[:space:]]+(?:commit|branch|commits|branches)|committed?[[:space:]]+locally|local[[:space:]]+git|git[[:space:]]+commit(?:ted)?|commit(?:ted)?[[:space:]]+(?:on|to)[[:space:]]+(?:a[[:space:]]+)?local[[:space:]]+branch|未[[:space:]]*推送|没有[[:space:]]*推送|仅[[:space:]]*本地(?:提交|commit|分支)?|本地(?:提交|commit|分支|已提交)|只[[:space:]]*本地(?:commit|提交)|ローカル(?:コミット|ブランチ|にコミット))`) // i18n-ignore: agent delivery evidence

// DraftProposalPattern matches a deliverable that is a draft, proposal or report.
var DraftProposalPattern = lazyre.New(`(?i)(?:\bproposal\b|\breport\b|\bdraft\b|design[[:space:]]+doc(?:ument)?|方案|建议书?|提案|报告|草稿|設計書|提案書|レポート|下書き)`) // i18n-ignore: agent delivery evidence

// ResearchGoalPattern exempts pure research/report goals from the weak-delivery
// follow-up requirement: the report is the deliverable.
var ResearchGoalPattern = lazyre.New(`(?i)(?:research|investigation|survey|analysis|explore|look[[:space:]]+into|调研|调查|研究|分析|勘察|探索|調査|研究|分析)`) // i18n-ignore: goal text supplied by the owner

// CodeWorkPattern marks a code/repository task so proposal/report wording alone
// does not force a follow-up on a pure research task.
var CodeWorkPattern = lazyre.New(`(?i)(?:\bcode\b|\bfix(?:ed|ing)?\b|\bbug\b|\bfeature\b|\bimplement(?:ed|ation)?\b|\brefactor\b|\btest(?:s|ing)?\b|\bPR\b|pull[[:space:]]*request|repository|repo|branch|commit|代码|修复|修復|缺陷|功能|实现|重构|测试|仓库|分支|提交|コード|修正|実装|リファクタ)`) // i18n-ignore: task evidence

// CrossConversationHandoffPattern detects a closeout delegation sentence: the
// remaining work (PR/Issue/CI/merge/release/收尾) is handed to the main or
// another conversation. It matches source prose in any language, hence the
// i18n-ignore. Ordinary mentions of another chat without a handoff verb or
// closeout action do not match.
var CrossConversationHandoffPattern = lazyre.New(`(?i)(?:(?:由|交给|交由|转给|转由|委托|让|请)[^。！？!?\n]{0,24}(?:主对话|主会话|主线对话|另一个?对话|别的?对话|其他?对话|其它?对话|另一个?会话|别的?会话|main[[:space:]]*(?:conversation|chat))[^。！？!?\n]{0,48}(?:收口|收尾|续做|跟进|处理|负责|完成|接住|接手|推进|pr|pull[[:space:]]*request|issue|ci|合并|合入|上线|发布|部署)|(?:pr|pull[[:space:]]*request|issue|ci|合并|合入|上线|发布|部署|收口|收尾)[^。！？!?\n]{0,24}(?:由|交给|交由|归|转给)[^。！？!?\n]{0,24}(?:主对话|主会话|另一个?对话|别的?对话|其他?对话|main[[:space:]]*(?:conversation|chat))|hand(?:ed|ing)?[[:space:]]+(?:it|this|the|off|over)[^.！？!?\n]{0,60}(?:main[[:space:]]*(?:conversation|chat)|another[[:space:]]+(?:conversation|chat)|other[[:space:]]+(?:conversation|chat))[^.！？!?\n]{0,60}(?:finish|close|merge|pr|ci|release|deploy|follow[[:space:]]?up)|(?:pr|pull[[:space:]]*request|issue|ci|merge|release|deploy|close[[:space:]]?out)[^.！？!?\n]{0,40}(?:handled|handed|hand[[:space:]]+off|left[[:space:]]+to|owned[[:space:]]+by|taken[[:space:]]+over[[:space:]]+by)[^.！？!?\n]{0,40}(?:main[[:space:]]*(?:conversation|chat)|another[[:space:]]+(?:conversation|chat))|(?:handled|done|closed|finished)[^.！？!?\n]{0,30}by[[:space:]]+(?:the[[:space:]]+)?(?:main[[:space:]]*(?:conversation|chat)|another[[:space:]]+(?:conversation|chat))|(?:メイン会話|別の会話|他の会話)[^。！？!?\n]{0,40}(?:引き継|対応|処理|完了|マージ|PR|CI|リリース|デプロイ|締め))`) // i18n-ignore: handoff prose supplied by agents

// GoalDemand reports whether the goal/mode requires external landing and
// returns the matched phrase for the error message.
func GoalDemand(goal string, mode assistantwire.CompletionMode) (bool, string) {
	if mode == assistantwire.CompletionModeLanded || mode == assistantwire.CompletionModeVerified {
		return true, string(mode)
	}
	m := GoalLandingPattern.FindString(goal)
	if m == "" {
		return false, ""
	}
	// A local-only clause inside the goal itself cancels the demand when the
	// matched landing phrase and the negation sit in the same statement.
	for _, statement := range SplitStatements(goal) {
		if strings.Contains(strings.ToLower(statement), strings.ToLower(strings.TrimSpace(m))) &&
			GoalLocalOnlyPattern.MatchString(statement) {
			return false, ""
		}
	}
	return true, strings.TrimSpace(m)
}

// SplitStatements splits prose on sentence/clause boundaries so negation applies
// to its own clause only.
func SplitStatements(text string) []string {
	var out []string
	for _, s := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune(";；\n.,，。!?！？", r) // i18n-ignore: statement separators
	}) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// LocalOnlySignal returns the matched local-only phrase when the review
// note/reason or the closeout report shows work that never left the machine.
func LocalOnlySignal(note, reason, report string) string {
	for _, text := range []string{note, reason, report} {
		if m := LocalDeliveryPattern.FindString(text); m != "" {
			return strings.TrimSpace(m)
		}
	}
	return ""
}

// ProposalSignal detects draft/proposal/report wording in the delivery text,
// gated by code-work context so pure research deliverables are exempt.
func ProposalSignal(goal, note, reason, report string, codeContext bool) (bool, string) {
	text := strings.Join([]string{note, reason, report}, "\n")
	m := DraftProposalPattern.FindString(text)
	if m == "" {
		return false, ""
	}
	// A research/report goal is allowed to finish on the report itself.
	if ResearchGoalPattern.MatchString(goal) && !CodeWorkPattern.MatchString(goal) {
		return false, ""
	}
	if !codeContext && !CodeWorkPattern.MatchString(goal+"\n"+text) {
		return false, ""
	}
	return true, strings.TrimSpace(m)
}

// HandoffPhrase returns the matched cross-conversation delegation phrase.
func HandoffPhrase(text string) string {
	return strings.TrimSpace(CrossConversationHandoffPattern.FindString(text))
}

// CodeContext decides whether a task is code work for G2's proposal branch:
// a code-like goal/criterion, PR bindings, or repository delivery links.
func CodeContext(goal string, criteria []string, prURL string, prs []string, repoPRCount int) bool {
	if CodeWorkPattern.MatchString(goal) || strings.TrimSpace(prURL) != "" || len(prs) > 0 || repoPRCount > 0 {
		return true
	}
	for _, c := range criteria {
		if CodeWorkPattern.MatchString(c) {
			return true
		}
	}
	return false
}
