package cardpolicy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

var (
	standingRequest            = lazyre.New(`(?i)^(?:(?:should|may|can) i |please |是否|可以|请)?(merge|push|deploy-test|deploy-production|send|delete|spend|合并|推送|部署测试|部署生产|发送|删除|花钱)(?:\s+(?:(?:the|this) )?(?:pr|branch|changes|message|files|money))?(?:\s+(https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*))?\s*(?:now|现在)?[?.？。!！]?$`) // i18n-ignore: matched requests
	standingConfirmationLabel  = lazyre.New(`(?i)^(yes|no|continue|not now|cancel|approve|proceed|是|否|继续|暂不|取消|批准|はい|いいえ|続行|キャンセル)(?: \(recommended\))?$`)                                                                                                                                                                                                   // i18n-ignore: matched option labels
	standingConfirmationHeader = lazyre.New(`(?i)^(confirm|confirmation|approval|merge|push|确认|审批|合并|推送|確認|承認)$`)                                                                                                                                                                                                                                            // i18n-ignore: matched question headers
	standingKnownActions       = []string{"merge", "push", "deploy-test", "deploy-production", "send", "delete", "spend", "read", "verify", "edit"}
	standingSensitiveWords     = []struct {
		action  string
		pattern *lazyre.Regexp
	}{
		{"deploy-production", lazyre.New(`(?i)\bproduction\b|\bprod\b|\brelease\b|testflight|app store|生产|线上|上线|发版`)},                                                                                                // i18n-ignore: card action data
		{"send", lazyre.New(`(?i)\bsend\b|\breply\b|\bcomment\b|发送|发消息|发邮件|对外|回复|评论`)},                                                                                                                               // i18n-ignore: card action data
		{"delete", lazyre.New(`(?i)\bdelete\b|\bremove\b|\bdrop\b|force[-\s]+push(?:ing)?|rewrit(?:e|ing)[-\s]+(?:remote[-\s]+)?history|reset\s+--hard|--force(?:-with-lease)?|强推|强制推送|改写历史|重写历史|覆盖远端|删除|删掉|清空|削除`)}, // i18n-ignore: card action data
		{"spend", lazyre.New(`(?i)\bspend\b|\bpurchase\b|\bbuy\b|\bpay\b|购买|花钱|付费|续费|充值|購入|支払`)},                                                                                                                     // i18n-ignore: card action data
	}
	standingDeployWords    = lazyre.New(`(?i)\bdeploy(?:ment)?\b|部署|发布|デプロイ`)                                                                                                                                                                                                                                        // i18n-ignore: card action data
	standingTestDeployment = lazyre.New(`(?i)\bdeploy-test\b|\bdeploy(?:ment)?\s+[^.;,\n]{0,80}?\bto\s+(?:test(?:ing)?|staging|ppe|boe)\b|\bdeploy(?:ment)?(?:[- ]to)?\s+(?:to\s+)?(?:the\s+)?(?:test(?:ing)?(?:[- ]environment)?|staging|ppe|boe)\b|部署(?:到|至)?(?:测试|预发)|发布(?:到|至)(?:测试|预发)|テスト(?:環境)?(?:に|へ)?デプロイ`) // i18n-ignore: environment data
	standingNegativeAnswer = lazyre.New(`(?i)^(?:no\b|not\b|never\b|don't\b|do not\b|wait\b|hold\b|cancel\b|defer\b|skip\b|stop\b|先不|暂不|不要|不用|别|先别|不|否|取消|等待|いいえ|キャンセル)`)                                                                                                                                            // i18n-ignore: negative options
)

// StandingTaskPaths collects all target paths required for revocation checking on one task.
// Missing required paths are represented as "" so MatchRevokedScopes fails closed on machines with revocations.
func StandingTaskPaths(isContainer, isScratchOrSpace bool, cwd, runDir, targetDir string, repoPaths, extra []string) []string {
	var paths []string
	switch {
	case isContainer:
		if cwd != "" {
			paths = append(paths, cwd)
		}
		if runDir != "" {
			paths = append(paths, runDir)
		}
		if len(repoPaths) == 0 {
			paths = append(paths, "")
		} else {
			paths = append(paths, repoPaths...)
		}
	case isScratchOrSpace:
		if runDir != "" {
			paths = append(paths, runDir)
		} else if cwd != "" {
			paths = append(paths, cwd)
		} else {
			paths = append(paths, "")
		}
		if targetDir != "" {
			paths = append(paths, targetDir)
		}
	default:
		paths = append(paths, cwd)
		if runDir != "" && runDir != cwd {
			paths = append(paths, runDir)
		}
		paths = append(paths, repoPaths...)
	}
	for _, p := range extra {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// StandingCardText returns the JSON representation of the user-facing fields of ix for standing-action assessment.
func StandingCardText(ix proto.Interaction) string {
	data := struct {
		Questions []proto.Question `json:"questions,omitempty"`
		Plan      string           `json:"plan,omitempty"`
		Summary   string           `json:"summary,omitempty"`
		Reason    string           `json:"reason,omitempty"`
	}{ix.Questions, ix.Plan, ix.Summary, ix.Reason}
	raw, _ := json.Marshal(data)
	return string(raw)
}

// StandingKnownAction reports whether action is a recognized standing-authorization action kind.
func StandingKnownAction(action string) bool {
	return slices.Contains(standingKnownActions, action)
}

// StandingNegativeAnswer reports whether answer holds off, declines, or cancels the action.
func StandingNegativeAnswer(answer string) bool {
	return standingNegativeAnswer.MatchString(strings.TrimSpace(answer))
}

// StandingSensitiveActions detects conservative sensitive action categories mentioned in text.
func StandingSensitiveActions(text string) []string {
	var actions []string
	for _, rule := range standingSensitiveWords {
		if rule.pattern.MatchString(text) {
			actions = append(actions, rule.action)
		}
	}
	if standingDeployWords.MatchString(standingTestDeployment.ReplaceAllString(text, "")) && !slices.Contains(actions, "deploy-production") {
		actions = append(actions, "deploy-production")
	}
	return actions
}

// StandingActionsAllowed reports whether grantActions (with grantReversible) cover assessedActions plus sensitive words in ix.
func StandingActionsAllowed(grantActions []string, grantReversible bool, assessedActions []string, ix proto.Interaction) bool {
	if !StandingCardCandidate(ix) || len(assessedActions) == 0 {
		return false
	}
	actions := append(slices.Clone(assessedActions), StandingSensitiveActions(StandingCardText(ix))...)
	covered := false
	for _, action := range actions {
		if !slices.Contains(standingKnownActions, action) {
			return false
		}
		if slices.Contains([]string{"read", "verify", "edit"}, action) {
			continue
		}
		covered = true
		if !slices.Contains(grantActions, action) {
			return false
		}
		if slices.Contains([]string{"deploy-production", "send", "delete", "spend"}, action) && !grantReversible {
			return false
		}
	}
	return covered
}

// StandingRequestSubmatch returns the standingRequest regex match groups for question.
func StandingRequestSubmatch(question string) []string {
	return standingRequest.FindStringSubmatch(question)
}

// StandingCardCandidate reports whether ix is a plain question or plan eligible for standing-authorization evaluation.
func StandingCardCandidate(ix proto.Interaction) bool {
	if ix.Kind != proto.IxQuestion && ix.Kind != proto.IxPlan {
		return false
	}
	if ix.Kind == proto.IxQuestion && (len(ix.Questions) == 0 || ix.ToolName == "ask_user" || proto.HasDuplicateQuestionText(ix.Questions)) {
		return false
	}
	if ix.Kind == proto.IxPlan && strings.TrimSpace(ix.Plan) == "" {
		return false
	}
	if ix.Secret || len(ix.Fields) > 0 || ix.Elicitation != nil {
		return false
	}
	if len(ix.ToolInput) > 0 {
		var input struct {
			Questions []struct {
				Question        string                 `json:"question"`
				Header          string                 `json:"header"`
				MultiSelect     *bool                  `json:"multiSelect"`
				MultiSelectWire *bool                  `json:"multi_select"`
				Options         []proto.QuestionOption `json:"options"`
			} `json:"questions"`
			Plan string `json:"plan"`
		}
		decoder := json.NewDecoder(bytes.NewReader(ix.ToolInput))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
			return false
		}
		if ix.Kind == proto.IxPlan && input.Plan != ix.Plan {
			return false
		}
		if ix.Kind == proto.IxQuestion {
			questions := make([]proto.Question, 0, len(input.Questions))
			for _, q := range input.Questions {
				multiple := false
				if q.MultiSelect != nil {
					multiple = *q.MultiSelect
				}
				if q.MultiSelectWire != nil {
					if q.MultiSelect != nil && *q.MultiSelect != *q.MultiSelectWire {
						return false
					}
					multiple = *q.MultiSelectWire
				}
				questions = append(questions, proto.Question{Question: q.Question, Header: q.Header, MultiSelect: multiple, Options: q.Options})
			}
			a, _ := json.Marshal(questions)
			b, _ := json.Marshal(ix.Questions)
			if !bytes.Equal(a, b) {
				return false
			}
		}
	}
	return true
}

// StandingInteractionAction matches deterministic plain confirmation cards without a model call.
func StandingInteractionAction(ix proto.Interaction) (action, target, question string, ok bool) {
	if !StandingCardCandidate(ix) {
		return
	}
	switch ix.Kind {
	case proto.IxQuestion:
		if len(ix.Questions) != 1 || ix.Questions[0].MultiSelect || ix.ToolName == "ask_user" {
			return
		}
		q := ix.Questions[0]
		if q.Header != "" && !standingConfirmationHeader.MatchString(q.Header) {
			return
		}
		for _, option := range q.Options {
			if option.Description != "" || option.Action != "" || !standingConfirmationLabel.MatchString(strings.TrimSpace(option.Label)) {
				return
			}
		}
		question = q.Question
	case proto.IxPlan:
		question = ix.Plan
	default:
		return
	}
	if ix.Summary != "" && strings.TrimSpace(ix.Summary) != strings.TrimSpace(question) || ix.Reason != "" {
		return
	}
	match := standingRequest.FindStringSubmatch(strings.TrimSpace(question))
	if len(match) == 0 {
		return
	}
	action = strings.ToLower(match[1])
	target = match[2]
	switch action {
	case "合并": // i18n-ignore: matched action
		action = "merge"
	case "推送": // i18n-ignore: matched action
		action = "push"
	case "部署测试": // i18n-ignore: matched action
		action = "deploy-test"
	case "部署生产": // i18n-ignore: matched action
		action = "deploy-production"
	case "发送": // i18n-ignore: matched action
		action = "send"
	case "删除": // i18n-ignore: matched action
		action = "delete"
	case "花钱": // i18n-ignore: matched action
		action = "spend"
	}
	return action, target, question, true
}

// StandingQuestionHasNoOptions reports whether ix has a question matching question with no selectable options.
func StandingQuestionHasNoOptions(ix proto.Interaction, question string) bool {
	for _, q := range ix.Questions {
		if q.Question == question {
			return len(q.Options) == 0
		}
	}
	return false
}

// Quoted paths stay whole: unsupported quoting, shell expansion and ambiguous paths remain manual.
var (
	standingPathToken    = lazyre.New("\"[^\"]*\"|'[^']*'|`[^`]*`|[^\\s\"'`()<>;,!?。；，！？]+") // i18n-ignore: punctuation separates paths in incoming text
	standingPRReference  = lazyre.New(`(?i)https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*|(?:\bPR\s*#?|#)([1-9][0-9]*)`)
	standingTaskReadonly = lazyre.New(`(?i)read[- ]only|只读|読み取り専用`)                             // i18n-ignore: task constraints
	standingTaskNegation = lazyre.New(`(?i)\b(?:no|not|never|don't|without)\b|不|别|勿|禁止|しない|せず`) // i18n-ignore: task constraints
	standingStopAtPR     = lazyre.New(`(?i)stop at (?:a |the )?pr|停在.*pr|只.*pr`)                // i18n-ignore: task constraints
	standingTaskClauses  = lazyre.New(`[.;!?\n。；！？]`)                                           // i18n-ignore: clause punctuation
	standingNoConflicts  = lazyre.New(`(?i)no (?:merge )?conflicts|without (?:asking|confirmation|further review)`)
)

// StandingTaskForbids reports whether task text or decision prose explicitly forbids action.
func StandingTaskForbids(text, action string) bool {
	if standingTaskReadonly.MatchString(text) || action != "push" && standingStopAtPR.MatchString(text) {
		return true
	}
	words := map[string][]string{
		"read":              {"read", "inspect", "读取", "查看", "読み"},                                         // i18n-ignore: matched actions
		"verify":            {"verify", "test", "check", "验证", "测试", "確認", "テスト"},                          // i18n-ignore: matched actions
		"edit":              {"edit", "modify", "write", "change", "编辑", "修改", "写入", "変更"},                 // i18n-ignore: matched actions
		"merge":             {"merge", "合并", "合入", "マージ"},                                                  // i18n-ignore: matched actions
		"push":              {"push", "推送", "推到", "プッシュ"},                                                  // i18n-ignore: matched actions
		"deploy-test":       {"deploy", "test", "部署", "发布", "测试", "テスト", "デプロイ"},                           // i18n-ignore: matched actions
		"deploy-production": {"deploy", "production", "release", "部署", "发布", "线上", "生产", "本番", "デプロイ"},     // i18n-ignore: matched actions
		"send":              {"send", "message", "reply", "comment", "发", "发送", "回复", "评论", "送信"},          // i18n-ignore: matched actions
		"delete":            {"delete", "remove", "删除", "删", "削除"},                                         // i18n-ignore: matched actions
		"spend":             {"spend", "pay", "purchase", "buy", "购买", "花钱", "付费", "续费", "充值", "支払", "購入"}, // i18n-ignore: matched actions
	}[action]
	for _, clause := range standingTaskClauses.Split(strings.ToLower(text), -1) {
		clause = standingNoConflicts.ReplaceAllString(clause, "")
		if standingTaskNegation.MatchString(clause) {
			for _, w := range words {
				if strings.Contains(clause, w) {
					return true
				}
			}
		}
	}
	return false
}

// StandingCardPaths extracts candidate filesystem paths mentioned in ix, returning false on unsupported quoting or shell syntax.
func StandingCardPaths(ix proto.Interaction) ([]string, bool) {
	texts := []string{ix.Plan, ix.Summary, ix.Reason}
	for _, q := range ix.Questions {
		texts = append(texts, q.Question, q.Header)
		for _, option := range q.Options {
			texts = append(texts, option.Label, option.Description, option.Action)
		}
	}
	var paths []string
	for _, text := range texts {
		for _, token := range standingPathToken.FindAllString(text, -1) {
			if strings.ContainsAny(token[:1], "\"'`") && strings.ContainsAny(token, "~$") {
				return nil, false
			}
			token = strings.Trim(token, "\"'`")
			if strings.HasPrefix(token, "https://") || strings.HasPrefix(token, "http://") {
				if strings.ContainsAny(token, "$;|&`\\*?[]<>(){}") || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
					return nil, false
				}
				continue
			}
			if !strings.ContainsAny(token, "/~$\\") && token != "." && token != ".." {
				continue
			}
			if strings.ContainsAny(token, "\\*?[];|&<>=()") || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
				return nil, false
			}
			paths = append(paths, token)
		}
	}
	return paths, true
}

// StandingNormalizePathToken expands known safe session variables ($HOME/$PWD) and resolves relative paths against cwd.
func StandingNormalizePathToken(token, cwd string) (string, bool) {
	for _, variable := range []struct{ name, value string }{
		{"${HOME}", "~"}, {"$HOME", "~"}, {"${PWD}", cwd}, {"$PWD", cwd},
	} {
		if token == variable.name || strings.HasPrefix(token, variable.name+"/") {
			token = variable.value + strings.TrimPrefix(token, variable.name)
			break
		}
	}
	if strings.ContainsAny(token, "$\\{}") || strings.Contains(token, "~") && token != "~" && !strings.HasPrefix(token, "~/") {
		return "", false
	}
	if !path.IsAbs(token) && token != "~" && !strings.HasPrefix(token, "~/") {
		token = cwd + "/" + token
	}
	return token, true
}

// StandingCardTarget extracts a unique GitHub PR reference from ix, returning false if multiple distinct PRs appear.
func StandingCardTarget(ix proto.Interaction) (string, bool) {
	var target string
	for _, match := range standingPRReference.FindAllStringSubmatch(StandingCardText(ix), -1) {
		next := match[0]
		if match[1] != "" {
			next = "#" + match[1]
		}
		if target != "" && target != next {
			if strings.HasSuffix(target, "/pull/"+strings.TrimPrefix(next, "#")) {
				continue
			}
			if strings.HasSuffix(next, "/pull/"+strings.TrimPrefix(target, "#")) {
				target = next
				continue
			}
			return "", false
		}
		target = next
	}
	return target, true
}

type standingPRSnapshot struct {
	PR *struct {
		URL            string `json:"url"`
		Number         int    `json:"number"`
		HeadOID        string `json:"head_oid"`
		State          string `json:"state"`
		Draft          bool   `json:"draft"`
		Mergeable      string `json:"mergeable"`
		ChecksComplete bool   `json:"checks_complete"`
		Checks         []struct {
			State string `json:"state"`
		} `json:"checks"`
	} `json:"pr"`
}

// StandingKnownConditions reports whether every condition in conditions is independently verifiable.
func StandingKnownConditions(conditions []string) bool {
	for _, c := range conditions {
		if c != "ci_green" && c != "no_conflicts" {
			return false
		}
	}
	return true
}

// StandingActionRequiresHeadMatch reports whether action requires the local HEAD OID to match the PR head.
func StandingActionRequiresHeadMatch(action string) bool {
	parts := strings.Split(action, ",")
	return slices.Contains(parts, "push") || slices.Contains(parts, "deploy-test")
}

// StandingPRConditionsValid decodes the git.pr JSON response and checks target, open/non-draft PR state,
// and ci_green/no_conflicts, returning the PR head OID on success.
func StandingPRConditionsValid(raw json.RawMessage, target string, conditions []string) (string, bool) {
	var snapshot standingPRSnapshot
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.PR == nil {
		return "", false
	}
	pr := snapshot.PR
	if target != "" && pr.URL != target && "#"+strconv.Itoa(pr.Number) != target {
		return "", false
	}
	if len(conditions) == 0 {
		return pr.HeadOID, true
	}
	if pr.HeadOID == "" || pr.Draft || pr.State != "OPEN" {
		return "", false
	}
	for _, c := range conditions {
		switch c {
		case "no_conflicts":
			if pr.Mergeable != "MERGEABLE" {
				return "", false
			}
		case "ci_green":
			if !pr.ChecksComplete || len(pr.Checks) == 0 || len(pr.Checks) >= 100 {
				return "", false
			}
			for _, check := range pr.Checks {
				if check.State != "pass" {
					return "", false
				}
			}
		}
	}
	return pr.HeadOID, true
}

// StandingPlainConfirmation picks the unique affirmative option on a plain confirmation card.
func StandingPlainConfirmation(ix proto.Interaction) (action string, answers map[string]string, matched bool, err error) {
	act, _, question, ok := StandingInteractionAction(ix)
	if !ok {
		return "", nil, false, nil
	}
	answers = map[string]string{question: ""}
	if ix.Kind == proto.IxQuestion && len(ix.Questions[0].Options) > 0 {
		picked := ""
		for _, option := range ix.Questions[0].Options {
			if !StandingNegativeAnswer(option.Label) {
				if picked != "" {
					return "", nil, true, errors.New("ambiguous confirmation options")
				}
				picked = option.Label
			}
		}
		if picked == "" {
			return "", nil, true, errors.New("no affirmative confirmation option")
		}
		answers[question] = picked
	}
	return act, answers, true, nil
}

// StandingValidateAnswers verifies that selected question answers are affirmative and carry no runtime actions.
func StandingValidateAnswers(ix proto.Interaction, answers map[string]string) error {
	for _, q := range ix.Questions {
		for _, picked := range strings.Split(answers[q.Question], ", ") {
			if StandingNegativeAnswer(picked) {
				return errors.New("standing answer holds off the action")
			}
			for _, option := range q.Options {
				if option.Label == picked && option.Action != "" {
					return errors.New("selected answer has a runtime action")
				}
			}
		}
	}
	return nil
}

// CachedIdentityReader wraps read in a per-call cache keyed by (machine, directory).
func CachedIdentityReader(read func(machine, dir string) (proto.RepositoryIdentity, bool)) func(machine, dir string) (proto.RepositoryIdentity, bool) {
	type entry struct {
		id proto.RepositoryIdentity
		ok bool
	}
	cache := map[[2]string]entry{}
	return func(machine, dir string) (proto.RepositoryIdentity, bool) {
		key := [2]string{machine, dir}
		if c, seen := cache[key]; seen {
			return c.id, c.ok
		}
		id, ok := read(machine, dir)
		cache[key] = entry{id: id, ok: ok}
		return id, ok
	}
}

// StandingCardQuestionText returns the combined question prompt text of ix for decision logging.
func StandingCardQuestionText(ix proto.Interaction) string {
	if ix.Kind != proto.IxQuestion {
		return ix.Plan
	}
	questions := make([]string, 0, len(ix.Questions))
	for _, q := range ix.Questions {
		questions = append(questions, q.Question)
	}
	return strings.Join(questions, "\n")
}

// StandingCardResolution builds the assistant-approved proto.Resolution for ix from answers, answer text, and reason.
func StandingCardResolution(ix proto.Interaction, answers map[string]string, answer, reason string) proto.Resolution {
	r := proto.Resolution{AnsweredBy: proto.AnsweredByAssistant, Reason: answer + "\n" + reason}
	if ix.Kind == proto.IxQuestion {
		r.Answers = make(map[string]string, len(answers))
		for q, picked := range answers {
			if picked == "" || StandingQuestionHasNoOptions(ix, q) {
				picked = answer + "\n" + reason
			}
			r.Answers[q] = picked
		}
		return r
	}
	approve := true
	r.Approve, r.Mode, r.Feedback = &approve, "default", answer+"\n"+reason
	return r
}

// StandingValidateAssessment validates model-assessed standing actions and augments them with deterministic sensitive actions.
func StandingValidateAssessment(ix proto.Interaction, reason string, actions []string) ([]string, error) {
	if strings.TrimSpace(reason) == "" || len(actions) == 0 {
		return nil, errors.New("incomplete standing action classification")
	}
	for _, action := range actions {
		if !StandingKnownAction(action) {
			return nil, errors.New("unknown standing action classification")
		}
	}
	out := slices.Clone(actions)
	for _, action := range StandingSensitiveActions(StandingCardText(ix)) {
		if !slices.Contains(out, action) {
			out = append(out, action)
		}
	}
	return out, nil
}

// StandingDecodeFreeformAnswers decodes freeform question answers when options are omitted.
func StandingDecodeFreeformAnswers(ix proto.Interaction, raw map[string]json.RawMessage, checkOptions func(proto.Question, string) error) (map[string]string, error) {
	out := make(map[string]string, len(ix.Questions))
	for _, q := range ix.Questions {
		var answer string
		if json.Unmarshal(raw[q.Question], &answer) != nil || strings.TrimSpace(answer) == "" {
			return nil, errors.New("missing standing question answer")
		}
		if len(q.Options) > 0 && checkOptions != nil && checkOptions(q, answer) != nil {
			return nil, errors.New("invalid standing question answer")
		}
		out[q.Question] = answer
	}
	return out, nil
}

// StandingAllQuestionsHaveOptions reports whether every question on ix provides explicit options.
func StandingAllQuestionsHaveOptions(ix proto.Interaction) bool {
	for _, q := range ix.Questions {
		if len(q.Options) == 0 {
			return false
		}
	}
	return true
}

// StandingHoldPlanID derives a deterministic plan ID for one launch-time standing hold so recovery
// recreates the same owner Start card idempotently without ever producing duplicate open cards.
func StandingHoldPlanID(planID string, index int, todoID string) string {
	sum := sha256.Sum256([]byte(planID + "\x00" + strconv.Itoa(index) + "\x00" + todoID))
	return "plan_hold_" + hex.EncodeToString(sum[:6])
}

// StandingFormatCardLines renders the plain-text summary lines for a standing-authorization approval card.
func StandingFormatCardLines(title, note, addedLabel string, addedMessageScopes [][2]string, fields [][2]string) string {
	var lines []string
	quotes := make(map[string]string, len(addedMessageScopes))
	for _, pair := range addedMessageScopes {
		lines = append(lines, pair[0], "")
		quotes[pair[0]+"\n"+pair[1]] = pair[1]
	}
	lines = append(lines, title, note)
	for _, f := range fields {
		v := f[1]
		if quote, ok := quotes[v]; ok && f[0] == addedLabel {
			v = quote
		}
		lines = append(lines, f[0]+" · "+v)
	}
	return strings.Join(lines, "\n")
}
