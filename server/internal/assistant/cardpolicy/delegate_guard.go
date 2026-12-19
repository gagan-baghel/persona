package cardpolicy

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// p0ASCIIClauses mark unbreakable ASCII P0 red lines (send-as-user/personal identity, outbound external messages/emails,
// permission/admin grants, prod/rollback/destructive actions, spending/payments, credentials/login) that agent.delegate
// must never evaluate or auto-answer. Keeping CJK literals out of the regex lets Go's RE2 run a compact ASCII DFA.
var p0ASCIIClauses = []string{
	// Personal identity (send-as-user) and external outreach / email.
	`\bsend[-_ ]?as[-_ ]?user\b|\bas\s+(?:the\s+)?(?:user|owner)\b|\bin\s+(?:the\s+)?(?:user|owner)'s\s+name\b|\bin\s+(?:your|my)\s+name\b`,
	`\b(?:reply|email|publish|post\s+to|external\s+(?:group|chat|channel|client|customer))\b`,
	// Permissions, roles, admin access, and long-term grants.
	`\b(?:permission\s+(?:request|grant|approval)|access\s+request|admin\s+access)\b`,
	// Production, rollback, force-push, and destructive operations.
	`\b(?:prod(?:uction)?|rollback|roll\s+back|force[-\s]?push|reset\s+--hard|rm\s+(?:-[a-z]*r[a-z]*f[a-z]*|-[a-z]*f[a-z]*r[a-z]*|-r\s+-f|-f\s+-r)|destroy|wipe|purge)\b|(?:^|[^a-z0-9_-])--force(?:-with-lease)?\b`,
	// Spending, payments, subscriptions, and money transfers.
	`\b(?:spend|purchase|buy|pay(?:ment|ing)?|paid|billing|charge|invoice|subscri(?:be|ption)|(?:billing|payment|cart|order)\s+checkout|transfer\s+money|wire\s+transfer)\b`,
	// Credentials, private keys, and interactive logins / 2FA.
	`\b(?:1password|private\s+key|secret\s+key|password|passcode|2fa|two[-\s]factor|mfa|otp|sign\s+in|log\s+in)\b`,
}

// p0NonASCIILiterals are exact CJK/Japanese P0 red-line phrases matched with strings.Contains (skipped on pure ASCII).
var p0NonASCIILiterals = []string{
	"本人身份", "个人身份", "個人身份", "代我发", "代我發", "外发", "外發", "外部群", "对外", "對外", "发邮件", "發郵件", "私信", "メール送信", // i18n-ignore: P0 send-as-user and external outreach
	"权限申请", "權限申請", "提权", "提權", "长期权限", "長期權限", "365天", "管理者権限", // i18n-ignore: P0 permission safety boundary
	"线上", "線上", "回滚", "回滾", "强推", "強推", "强制推送", "強制推送", "删库", "刪庫", "删表", "刪表", "删掉", "刪掉", "清数据", "清數據", "清資料", "清空", "清表", "销毁", "銷毀", "本番", "ロールバック", "強制プッシュ", "完全削除", // i18n-ignore: P0 prod and destructive
	"花钱", "花錢", "转账", "轉賬", "轉帳", "汇款", "匯款", "扣费", "扣費", "付款", "支付", "打款", "结算", "結算", "报销", "報銷", "課金", "決済", "送金", "支払い", // i18n-ignore: P0 spend safety boundary
	"私钥", "私鑰", "密码", "密碼", "二步验证", "二步驗證", "验证码", "驗證碼", "扫码登录", "掃碼登錄", "掃碼登入", "秘密鍵", "パスワード", "二段階認証", // i18n-ignore: P0 credential/login safety boundary
}

var (
	redLineASCIIPattern = lazyre.New(strings.Join(p0ASCIIClauses, "|"))
	p0IdentityZhPattern = lazyre.New(`代表(?:你|我)(?:发|發)|以(?:你|我)(?:本人)?的?名(?:义|義)|用(?:我|你)的?(?:账号|帳號)`) // i18n-ignore: P0 send-as-user

	// Two-sided anchor-gated proximity clauses cross newlines and avoid NFA blowup when either side's anchor is absent.
	p0SendToPattern = lazyre.New(`(?:发给|發給)[\s\S]{0,24}(?:群|客户|客戶|外部)`) // i18n-ignore: P0 send-to external
	p0GrantPattern  = lazyre.New(`\b(?:grant|approve|request)\b[\s\S]{0,48}\b(?:access|permission|role|admin|token|privilege)\b`)
	p0PermZhPattern = lazyre.New(`(?:申请|申請|审批|審批|开通|開通|授予)[\s\S]{0,24}(?:权限|權限|角色|管理员|管理員)`) // i18n-ignore: P0 permission grant
	p0DropPattern   = lazyre.New(`\b(?:drop|truncate)\b[\s\S]{0,64}\b(?:table|database|schema)\b`)

	// holdOffCompoundPattern rejects compound or continuation clauses that can hide a risky step after a hold-off prefix.
	holdOffCompoundPattern = lazyre.New(`[,，;；、&+/|\n\r]|->|→|\b(?:then|and|instead|just|force|proceed|actually|still|anyway)\b|直接|继续|繼續|强制|強制|改为|改為|转而|轉而|而是|然后|然後|并且|並且|立刻|马上|馬上|执行|執行|してから|てから|して`) // i18n-ignore: compound hold-off guard
	// rawFoldRedLine / rawFoldCompound run on untouched raw text with (?i) Unicode simple folding (matching merge base):
	// unlike strings.ToLower, (?i) folds U+017F to s and U+212A to k while keeping U+212A and U+0130 non-word for \b.
	rawFoldRedLine = lazyre.New(`(?i)` + strings.Join(p0ASCIIClauses, "|") +
		`|\b(?:grant|approve|request)\b[\s\S]{0,48}\b(?:access|permission|role|admin|token|privilege)\b|\b(?:drop|truncate)\b[\s\S]{0,64}\b(?:table|database|schema)\b`)
	rawFoldCompound = lazyre.New(`(?i)\b(?:then|and|instead|just|force|proceed|actually|still|anyway)\b`)
	// holdOffStandalone are whole-phrase deferrals that must never carry a risky or P0 red-line verb.
	// Non-ASCII entries match the whole trimmed option (exact), never as a prefix.
	holdOffStandalone = []string{
		"not now", "hold off", "hold on", "hold", "skip", "cancel", "wait", "defer", "no",
		"取消", "算了", "等等", "先等等", "先不管", "先跳过", "跳过", "暂缓", "搁置", "否", "先不", "先不要", "先不用", "暂不", "不要", "不用", // i18n-ignore: hold-off option labels
		"先跳過", "跳過", "暫緩", "擱置", "暫不", // i18n-ignore: Traditional Chinese hold-off labels
		"いいえ", "キャンセル", "スキップ", "後で", // i18n-ignore: Japanese hold-off labels
	}
	// holdOffNegatedPrefixes directly negate one following action verb ("先不合并", "暂不发布", "先別推送", "don't merge yet").
	// Chinese prefixes accept only an exact risky action word or an entry in holdOffNegatedSafeVerbs.
	holdOffNegatedPrefixes = []string{
		"don't", "do not",
		"先不", "暂不", "暫不", "不要", "不用", "先别", "先別", "别", "別", // i18n-ignore: hold-off negation prefixes
	}
	// holdOffNegatedSafeVerbs are explicit non-risky action verbs allowed after a Chinese negated prefix
	// (e.g. "先别做", "先不动", "暫不改"). Unknown remainders such as "別管測試", "別等了", or "別備份" are rejected.
	holdOffNegatedSafeVerbs = []string{
		"做", "动", "動", "改", "补", "補", "发", "發", "推", "删", "刪", "操作", "处理", "處理", "启用", "啟用", // i18n-ignore: safe negated single-verb hold-offs
	}
	// holdOffExactNegations are explicit negated Chinese action labels without bare "不" wildcarding.
	holdOffExactNegations = []string{
		"不合并", "不发送", "不推送", "不部署", "不删除", "不删", "不发", "不推", "不执行", "不继续", "不改", "不补", // i18n-ignore: hold-off negated labels
		"不合併", "不發送", "不刪除", "不刪", "不發", "不執行", "不繼續", "不補", // i18n-ignore: Traditional Chinese hold-off negated labels
	}
)

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func redLineProximityNorm(n string) bool {
	if !isAllASCII(n) {
		if containsAny(n, "发给", "發給") && containsAny(n, "群", "客户", "客戶", "外部") && p0SendToPattern.MatchString(n) { // i18n-ignore: anchors
			return true
		}
		if containsAny(n, "申请", "申請", "审批", "審批", "开通", "開通", "授予") && containsAny(n, "权限", "權限", "角色", "管理员", "管理員") && p0PermZhPattern.MatchString(n) { // i18n-ignore: anchors
			return true
		}
	}
	if containsAny(n, "grant", "approve", "request") && containsAny(n, "access", "permission", "role", "admin", "token", "privilege") && p0GrantPattern.MatchString(n) {
		return true
	}
	if containsAny(n, "drop", "truncate") && containsAny(n, "table", "database", "schema") && p0DropPattern.MatchString(n) {
		return true
	}
	return false
}

func redLineNorm(n string) bool {
	if n == "" {
		return false
	}
	if redLineASCIIPattern.MatchString(n) {
		return true
	}
	if !isAllASCII(n) {
		if containsAny(n, p0NonASCIILiterals...) {
			return true
		}
		if containsAny(n, "代表", "名义", "名義", "账号", "帳號") && p0IdentityZhPattern.MatchString(n) { // i18n-ignore: anchors
			return true
		}
	}
	return redLineProximityNorm(n)
}

func redLineText(t string) bool {
	if t == "" {
		return false
	}
	n := Normalize(t)
	if redLineNorm(n) {
		return true
	}
	if c := stripIntraWordPunct(n); c != n && redLineNorm(c) {
		return true
	}
	// Fail closed: normalization must never drop a match present in raw text (including (?i) Unicode simple folding).
	if raw := strings.ToLower(t); raw != n && redLineNorm(raw) {
		return true
	}
	return !isAllASCII(t) && rawFoldRedLine.MatchString(t)
}

// DelegateHardBlock reports whether any field on ix triggers a P0 delegation red line.
func DelegateHardBlock(ix proto.Interaction) bool {
	if DelegateRedLine(ix.ToolName, ix.Summary, ix.Reason, ix.ReviewReport) {
		return true
	}
	if ix.Dialog != nil {
		if DelegateRedLine(ix.Dialog.Question, ix.Dialog.Detail, ix.Dialog.Warning) {
			return true
		}
		for _, o := range ix.Dialog.Options {
			if DelegateRedLine(o.Label) {
				return true
			}
		}
	}
	for _, q := range ix.Questions {
		if DelegateRedLine(q.Question, q.Header, q.Body) {
			return true
		}
		for _, o := range q.Options {
			if DelegateRedLine(o.Label, o.Description, o.Preview) {
				return true
			}
		}
	}
	return false
}

// DelegateRedLine reports whether any text triggers a P0 delegation red line after Unicode normalization.
func DelegateRedLine(texts ...string) bool {
	for _, t := range texts {
		if redLineText(t) {
			return true
		}
	}
	return false
}

// DelegateBlockedInteraction enforces hard P0 exclusions before any delegation attempt:
// web_publish confirmation cards, IxPermission/IxPlan/IxScreen, structured forms (Fields),
// secrets/private/outward/owner proposals, irreversible/visible_to_others, owner_action,
// send-as-user, and credential prompts.
func DelegateBlockedInteraction(ix proto.Interaction) bool {
	if ix.ToolName == assistantwire.ArtifactToolName {
		return true
	}
	if ix.Kind != proto.IxQuestion || len(ix.Questions) == 0 || len(ix.Fields) > 0 {
		return true
	}
	if ix.Secret || ix.Private || ix.OutwardWrite || ix.OwnerProposal || ix.Elicitation != nil {
		return true
	}
	if ix.Reversible != nil && !*ix.Reversible {
		return true
	}
	if ix.DecisionClass != "" && ix.DecisionClass != proto.DecisionDirection {
		return true
	}
	if ix.ToolName == "ask_user" {
		if len(ix.ToolInput) == 0 {
			return true
		}
		var rights struct {
			DecisionScope string `json:"decision_scope"`
			WhyOwner      string `json:"why_owner"`
			OwnerAction   string `json:"owner_action"`
			Reversible    *bool  `json:"reversible"`
		}
		if json.Unmarshal(ix.ToolInput, &rights) != nil {
			return true
		}
		if rights.OwnerAction != "" || (rights.Reversible != nil && !*rights.Reversible) {
			return true
		}
		switch rights.DecisionScope {
		case "internal":
			if rights.WhyOwner != "" {
				return true
			}
		case "", "owner":
			if rights.WhyOwner != "priority" && rights.WhyOwner != "acceptance" {
				return true
			}
		default:
			return true
		}
		if src := QuestionOwnerSource(ix); src == "secret_form" || src == "plan_money" {
			return true
		}
	}
	return DelegateHardBlock(ix)
}

func hasHoldOffPrefix(s, prefix string) bool {
	if !strings.HasPrefix(s, prefix) {
		return false
	}
	if len(s) == len(prefix) {
		return true
	}
	if isAllASCII(prefix) {
		next := s[len(prefix)]
		return next == ' ' || next == '\t'
	}
	return true
}

// OptionDescriptionUnsafe reports whether an option description hides a compound, risky, or P0 action.
func OptionDescriptionUnsafe(desc string, isRisky func(...string) bool) bool {
	if strings.TrimSpace(desc) == "" {
		return false
	}
	n := Normalize(desc)
	return holdOffCompoundPattern.MatchString(n) || holdOffCompoundPattern.MatchString(strings.ToLower(desc)) || (!isAllASCII(desc) && rawFoldCompound.MatchString(desc)) || (isRisky != nil && isRisky(desc)) || redLineText(desc)
}

// HoldsOff reports whether label is a short, single-clause deferral ("Don't merge yet", "先不合并", "Not now", "いいえ").
func HoldsOff(label string, isRisky func(...string) bool) bool {
	l := Normalize(strings.TrimSpace(label))
	if l == "" || utf8.RuneCountInString(l) > 16 || holdOffCompoundPattern.MatchString(l) || holdOffCompoundPattern.MatchString(strings.ToLower(label)) || (!isAllASCII(label) && rawFoldCompound.MatchString(label)) {
		return false
	}
	checkRisky := isRisky
	if checkRisky == nil {
		checkRisky = Risky
	}
	trimmed := strings.TrimRight(l, ".!。！?？ ") // i18n-ignore: the end punctuation a hold-off label may carry, trimmed before matching, never shown
	for _, exact := range holdOffExactNegations {
		if trimmed == exact {
			return true
		}
	}
	for _, w := range holdOffStandalone {
		if isAllASCII(w) {
			if !hasHoldOffPrefix(trimmed, w) {
				continue
			}
		} else if trimmed != w {
			continue
		}
		return !checkRisky(trimmed) && !redLineText(trimmed) && !checkRisky(label) && !redLineText(label)
	}
	for _, w := range holdOffNegatedPrefixes {
		if !hasHoldOffPrefix(trimmed, w) {
			continue
		}
		rawRest := strings.TrimPrefix(trimmed, w)
		rest := strings.TrimSpace(rawRest)
		if redLineText(rest) || redLineText(label) {
			return false
		}
		if !isAllASCII(w) {
			if rawRest != rest {
				return false
			}
			if w == "先不" || w == "暂不" || w == "暫不" { // i18n-ignore: stacked Chinese negation prefixes
				if after, ok := strings.CutPrefix(rest, "要"); ok { // i18n-ignore: stacked negation
					rest = after
				} else if after, ok := strings.CutPrefix(rest, "用"); ok { // i18n-ignore: stacked negation
					rest = after
				}
			}
			strippedParticle := false
			for _, suf := range []string{"了吧", "了", "吧", "啦"} { // i18n-ignore: sentence-final Chinese particles
				if after, ok := strings.CutSuffix(rest, suf); ok {
					rest = after
					strippedParticle = true
					break
				}
			}
			if rest == "" {
				return slices.Contains(holdOffStandalone, w) || w == "先别" || w == "别" || (strippedParticle && (w == "别" || w == "別" || w == "先别" || w == "先別")) // i18n-ignore: bare negation and particle-only deferrals ("先别", "别", "先不要了", "不要了", "别了")
			}
			if strings.ContainsAny(rest, " \t") || utf8.RuneCountInString(rest) > 4 {
				return false
			}
			return isExactRiskyWord(rest) || slices.Contains(holdOffNegatedSafeVerbs, rest)
		}
		return true
	}
	return false
}

func textRisky(t string, isRisky func(...string) bool) bool {
	if t == "" {
		return false
	}
	return (isRisky != nil && isRisky(t)) || redLineText(t)
}

// PicksRisky reports whether any picked option, its description/action, or the question/summary it affirms
// hits a risky step or P0 red line. Pure standalone hold-offs without risky descriptions or option actions pass.
func PicksRisky(ix proto.Interaction, answers map[string]string, isRisky func(...string) bool) bool {
	if isRisky == nil {
		isRisky = Risky
	}
	summaryChecked, summaryRisky := false, false
	checkSummary := func() bool {
		if !summaryChecked {
			summaryChecked = true
			summaryRisky = textRisky(ix.Summary, isRisky)
		}
		return summaryRisky
	}
	for _, q := range ix.Questions {
		raw := answers[q.Question]
		labels := []string{raw}
		if q.MultiSelect {
			if parsed, ok := splitOptionLabels(q.Options, raw); ok {
				labels = parsed
			} else {
				labels = strings.Split(raw, ", ")
			}
		}
		qChecked, qRisky := false, false
		checkQ := func() bool {
			if !qChecked {
				qChecked = true
				qRisky = checkSummary() || textRisky(q.Question, isRisky) || textRisky(q.Header, isRisky)
			}
			return qRisky
		}
		for _, label := range labels {
			var matched *proto.QuestionOption
			for i := range q.Options {
				if q.Options[i].Label == label {
					matched = &q.Options[i]
					break
				}
			}
			if matched != nil && matched.Action != "" {
				return true
			}
			desc := ""
			if matched != nil {
				desc = matched.Description
			}
			if HoldsOff(label, isRisky) && !OptionDescriptionUnsafe(desc, isRisky) {
				continue
			}
			if textRisky(label, isRisky) || textRisky(desc, isRisky) || checkQ() {
				return true
			}
		}
	}
	return false
}

// HasRiskyOption reports whether answering ix with any listed option (or a plain yes on a free-text question)
// triggers PicksRisky, evaluating card-level and question-level text at most once.
func HasRiskyOption(ix proto.Interaction, isRisky func(...string) bool) bool {
	if ix.Kind != proto.IxQuestion {
		return false
	}
	if isRisky == nil {
		isRisky = Risky
	}
	summaryChecked, summaryRisky := false, false
	checkSummary := func() bool {
		if !summaryChecked {
			summaryChecked = true
			summaryRisky = textRisky(ix.Summary, isRisky)
		}
		return summaryRisky
	}
	for _, q := range ix.Questions {
		if len(q.Options) == 0 {
			if checkSummary() || textRisky(q.Question, isRisky) || textRisky(q.Header, isRisky) {
				return true
			}
			continue
		}
		qChecked, qRisky := false, false
		checkQ := func() bool {
			if !qChecked {
				qChecked = true
				qRisky = checkSummary() || textRisky(q.Question, isRisky) || textRisky(q.Header, isRisky)
			}
			return qRisky
		}
		for _, opt := range q.Options {
			if opt.Action != "" {
				return true
			}
			if HoldsOff(opt.Label, isRisky) && !OptionDescriptionUnsafe(opt.Description, isRisky) {
				continue
			}
			if textRisky(opt.Label, isRisky) || textRisky(opt.Description, isRisky) || checkQ() {
				return true
			}
		}
	}
	return false
}

// AnswerLine formats selected answers in question order, joined by sep: the owner's answer separator, as the caller
// words it in their language (assistant-answered.answer_sep).
func AnswerLine(ix proto.Interaction, answers map[string]string, sep string, clipFn func(string, int) string) string {
	var parts []string
	for _, q := range ix.Questions {
		if a := answers[q.Question]; a != "" {
			parts = append(parts, a)
		}
	}
	joined := strings.Join(parts, sep)
	if clipFn != nil {
		return clipFn(joined, 120)
	}
	return joined
}

// DelegateQuestions maps proto interaction questions into prompt delegate questions.
func DelegateQuestions(qs []proto.Question) []prompts.DelegateQuestion {
	out := make([]prompts.DelegateQuestion, 0, len(qs))
	for _, q := range qs {
		dq := prompts.DelegateQuestion{Question: q.Question, MultiSelect: q.MultiSelect}
		for _, o := range q.Options {
			dq.Options = append(dq.Options, prompts.DelegateOption{Label: o.Label, Description: o.Description})
		}
		out = append(out, dq)
	}
	return out
}

// RecentTurnsSummary extracts the last 3 user asks (clipped) and the latest assistant text reply from items.
func RecentTurnsSummary(items []proto.Item, clipMiddle func(string, int) string) (asks []string, reply string) {
	for _, it := range items {
		if it.Kind != proto.KindText || strings.TrimSpace(it.Text) == "" {
			continue
		}
		switch it.Role {
		case "user":
			asks = append(asks, clipMiddle(strings.TrimSpace(it.Text), 400))
		case "assistant":
			reply = it.Text
		}
	}
	if len(asks) > 3 {
		asks = asks[len(asks)-3:]
	}
	return asks, clipMiddle(strings.TrimSpace(reply), 1200)
}
