package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/cardpolicy"
	"github.com/nwverse/persona/server/internal/assistant/sharedelegation"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	recurringConsentCreate  = "create"
	recurringConsentEdit    = "edit"
	recurringConsentPromote = "promote"
)

// recurringConsentRequest describes a recurring-task creation, edit, or
// one-off promotion that must either be verified as an explicit current-turn
// owner request or be confirmed by the owner on a prepared approval card.
type recurringConsentRequest struct {
	ToolName      string
	MachineID     string
	SessionID     string
	UserRequested bool
	Action        string
	TargetID      string
	TargetTitle   string
	Candidate     Task
	Previous      *Task
	NewRunIf      *RoutineCheck
}

var (
	// ownerRecurringCreateRe matches explicit recurring/scheduled phrasing in
	// Chinese, English, and Japanese. Matched only against hub-vouched text from
	// the owner's current turn, never against tool outputs or earlier turns.
	ownerRecurringCreateRe = lazyre.New(`(?i)` + strings.Join([]string{
		// Chinese recurrence / routine / scheduled phrasing
		`每(?:天|日|周|星期|礼拜|月|年|小时|半小时|分钟|隔|逢|个?(?:工作日|周末|周[一二三四五六七日天]|星期[一二三四五六七日天]|月|小时|分钟)|[一二三四五六七八九十两\d]+\s*(?:分钟|分|小时|个小时|天|日|周|星期|个月|月))`, // i18n-ignore: matches owner's Chinese recurring request
		`定时(?:任务|检查|巡检|发|推送|提醒|运行|执行|汇报|总结|刷新|更新|看|查|跑|拉取|同步|整理|通知|早报|晚报|日报|周报|月报)`,                                                           // i18n-ignore: matches owner's Chinese recurring request
		`周期(?:任务|性|巡检|检查|执行|运行)`,                    // i18n-ignore: matches owner's Chinese recurring request
		`定期|例行(?:任务|检查|巡检)?|循环(?:任务|执行|运行)`,         // i18n-ignore: matches owner's Chinese recurring request
		`工作日.{0,6}(?:点|\d{1,2}:\d{2}|早|晚|上午|下午|定时)`, // i18n-ignore: matches owner's Chinese recurring request
		// A frequency asked as a span plus a count ("至少一个小时要去巡视一遍", "一小时巡检一次",
		// "两个小时看一次"): the owner names how often, in words no 每/定时/定期 prefix carries.  The span
		// carries no 内/之后, so a one-off ("一小时内看一遍", "一小时之后看一次") still reads as one, and
		// the count (一次/一遍/一趟/一回) is what makes it a frequency at all.
		`(?:至少|最少|起码)?\s*(?:\d+|[一二两三四五六七八九十半几]+)\s*个?\s*(?:小时|钟头|分钟|天|日|周|星期)\s*(?:至少|要|需要|得|就|都|必须)?\s*(?:去|来|帮我|帮忙|给我)?\s*(?:巡|检查|查|看|盯|跑|扫|过)[^\n。！？!?]{0,8}?(?:一次|一遍|一趟|一回)`, // i18n-ignore: matches owner's Chinese frequency request
		`(?:\d+|[一二两三四五六七八九十半几]+)\s*个?\s*(?:小时|钟头|分钟|天|日|周)\s*(?:一次|一遍|一趟|一回)`,                                                                                                    // i18n-ignore: matches owner's Chinese frequency request
		`(?:每|隔)\s*(?:\d+|[一二两三四五六七八九十半几]+)?\s*个?\s*(?:小时|钟头|分钟|半天|天|日|周|月)[^\n。！？!?]{0,12}?(?:一次|一遍|一趟|一回)`,                                                                      // i18n-ignore: matches owner's Chinese frequency request
		// English recurrence / routine / cron phrasing
		`\bevery\s+(?:day|morning|evening|night|afternoon|noon|hour|minute|week|weekday|workday|weekend|month|year|mon|monday|tue|tues|tuesday|wed|wednesday|thu|thur|thurs|thursday|fri|friday|sat|saturday|sun|sunday|other\s+\w+|\d+\s*(?:m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|wk|wks|week|weeks)|half\s+(?:an\s+)?hour)\b`,
		`\b(?:daily|weekly|monthly|yearly|annually|hourly|weekdays|workdays|recurring|periodically|periodic|cron|routine|routines)\b`,
		`\brepeat(?:s|ing)?\s+(?:every|daily|weekly|hourly|monthly|on)\b`,
		`@(?:hourly|daily|weekly|monthly|yearly)\b`,
		// Japanese recurrence / routine phrasing
		`毎日|毎週|毎月|毎年|毎時|毎朝|毎晩|毎夜|定期的|定期(?:実行|タスク|確認|チェック|通知|報告|更新|巡回)|ルーティン|繰り返し|平日.{0,6}(?:時|\d{1,2}:\d{2})|\d+\s*(?:分|時間|日|週)(?:ごと|おき)`, // i18n-ignore: matches owner's Japanese recurring request
	}, `|`))

	// OwnerRecurringEditActionRe matches explicit modification or re-enable
	// verbs in the current turn. Creation-only phrasing ("每天帮我发早报") does
	// not match so a create request cannot silently authorize editing another task.
	OwnerRecurringEditActionRe = lazyre.New(`(?i)` + strings.Join([]string{
		`改(?:成|为|到|一下|下|掉|写|动|改)?|修改|调整|调(?:到|成|为|早|晚)|换(?:成|到|为)|更新|变更|重设|重新(?:设置|配置|开启|打开|启用)|设(?:成|为)|开启|打开|启用|恢复|重开|重启|加上|加入|添加|增加|补充|删掉|去掉|移除|清除|取消|切换|推迟|提前|延长|缩短|每次都?推|只在.{0,8}推`, // i18n-ignore: matches owner's Chinese edit verb
		`\b(?:change|changes|changing|update|updates|updating|edit|edits|editing|modify|modifies|modifying|adjust|adjusts|adjusting|switch|switches|switching|move|moves|moving|shift|reschedule|reschedules|rescheduling|reconfigure|configure|enable|re-enable|reenable|resume|resumes|resuming|restart|turn\s+on|add|include|append|remove|clear|drop|extend|shorten|make\s+it|keep\s+it)\b`,
		`\bset\b.*\bto\b`,
		`変更|修正|更新|調整|切り替え|切替|設定|再開|有効|オン|追加|削除|解除|変えて|直して|戻して|動かして`, // i18n-ignore: matches owner's Japanese edit verb
	}, `|`))

	ownerRecurringEditTargetRe = lazyre.New(`(?i)定时|周期|巡检|例行|scheduled\s+task|follow-?up|スケジュール|定期タスク`) // i18n-ignore: matches owner's schedule target phrasing
)

// commonRoutineNouns are short Chinese routine labels that may match when both
// the target task's title and the owner's current-turn message include the same
// noun (for example, target title "每日早报" and owner message "把早报改成 8:30").
var commonRoutineNouns = []string{
	"早报", // i18n-ignore: matches owner's Chinese routine noun
	"晚报", // i18n-ignore: matches owner's Chinese routine noun
	"日报", // i18n-ignore: matches owner's Chinese routine noun
	"周报", // i18n-ignore: matches owner's Chinese routine noun
	"月报", // i18n-ignore: matches owner's Chinese routine noun
	"简报", // i18n-ignore: matches owner's Chinese routine noun
	"巡检", // i18n-ignore: matches owner's Chinese routine noun
}

// IsUnattended reports whether (machine, session) is currently executing in an
// unattended, non-owner, or unverifiable context (scheduled round, external watch wake,
// handover, inbox, page routine, guest conversation, or non-interactive/unknown turn).
func (c *Component) IsUnattended(ctx context.Context, machine, session string) bool {
	return c.recurringCallUnattended(ctx, machine, session) || c.TurnProvenance(ctx, machine, session) != TurnInteractive
}

// recurringCallUnattended checks live activity only. verifiedOwnerTurn calls
// it before and after its own transcript read and checks scheduledTurn on that read.
func (c *Component) recurringCallUnattended(ctx context.Context, machine, session string) bool {
	if machine == "" || session == "" {
		return true
	}
	if c.roundUnderWay(machine, session) || c.CleanRoundSession(session) {
		return true
	}
	if _, waking := c.host.ActiveExternalWatchWake(machine, session, time.Now()); waking {
		return true
	}
	if c.host.HandedOver(session) {
		return true
	}
	if c.host.IsInboxAgent(session) || c.host.IsInboxModelCall(ctx, machine, session, "") {
		return true
	}
	if c.pages != nil && c.pages.IsSession(ctx, session) {
		return true
	}
	if c.host.IsGuest(ctx, machine, session) {
		return true
	}
	return false
}

// VerifiedOwnerTurnTexts is the words of the latest turn of (machine, session)
// when verifiedOwnerTurn vouches for that turn and it has words; false for a
// turn of pictures alone, which no word in it can authorize.
func (c *Component) VerifiedOwnerTurnTexts(ctx context.Context, machine, session string) ([]string, bool) {
	texts, ok := c.verifiedOwnerTurn(ctx, machine, session)
	return texts, ok && len(texts) > 0
}

// VerifiedOwnerTurn says whether verifiedOwnerTurn vouches for the latest turn
// of (machine, session), with words or without (a later message's pictures
// alone; never a new conversation's first message with a picture): the same walk
// as VerifiedOwnerTurnTexts, for a caller that asks who sent the turn, not what
// it says (home_terminal_read's OwnerSentTurn).
func (c *Component) VerifiedOwnerTurn(ctx context.Context, machine, session string) bool {
	_, ok := c.verifiedOwnerTurn(ctx, machine, session)
	return ok
}

// verifiedOwnerTurn reads the latest turn of (machine, session) and returns
// its hub-vouched owner message texts, ok only when:
//  1. the conversation is user-opened (OriginUser, originByStart, no extension);
//  2. no unattended activity (scheduled round, handover, inbox, page routine,
//     guest) is active before OR after the transcript RPC;
//  3. every non-tool-result user item in the current turn is a hub-vouched owner
//     message (a picture too) with no scheduled/supervision/relay/injected/task/
//     wake provenance.
//
// A vouched turn may have no words (a picture alone, a context block alone):
// texts is then empty and ok true. A new conversation's first message is the
// exception: the node gives its line no client_msg_id, so only its words are
// vouched (HumanSentFirst, Start's record of them) and a picture on that line,
// with words or alone, is vouched by nothing: the turn is refused.
func (c *Component) verifiedOwnerTurn(ctx context.Context, machine, session string) ([]string, bool) {
	if c.recurringCallUnattended(ctx, machine, session) {
		return nil, false
	}
	if !c.host.UserOpened(ctx, session) {
		return nil, false
	}
	var res struct {
		Items    []proto.Item `json:"items"`
		Partial  bool         `json:"partial"`
		Fallback bool         `json:"fallback"`
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.host.Call(cctx, machine, assistantwire.DeviceSessionItems, map[string]any{"session_id": session, "turns": 1, "lazy_images": true}, &res); err != nil {
		return nil, false
	}
	if res.Partial || res.Fallback || len(res.Items) == 0 || len(res.Items) >= sharedelegation.HandoffTurnMost {
		return nil, false
	}
	if scheduledTurn(res.Items) {
		return nil, false
	}
	if first := res.Items[0]; first.Role != "user" || (first.Kind != proto.KindText && first.Kind != proto.KindImage) || first.Queued {
		return nil, false
	}
	var texts []string
	for idx, it := range res.Items {
		if it.Role != "user" || it.Kind == proto.KindToolResult || it.ToolUseID != "" {
			continue
		}
		if it.Source != nil || it.Injected != nil || it.From != "" || it.Task != nil || it.Wake || prompts.ItemSource(it) != nil {
			return nil, false
		}
		line := sharedelegation.HandoffLine(it.ID)
		if it.Kind == proto.KindImage {
			if !c.host.HumanSentHas(session, it.ClientMsgID, "", true, line) {
				return nil, false
			}
			continue
		}
		if it.Kind != proto.KindText {
			return nil, false
		}
		if it.ClientMsgID != "" {
			if !c.host.HumanSentHas(session, it.ClientMsgID, it.Text, false, line) {
				return nil, false
			}
		} else if idx != 0 || !c.host.HumanSentFirst(session, it.Text, line) {
			return nil, false
		}
		if cleaned := strings.TrimSpace(sharedelegation.WithoutContext(it.Text)); cleaned != "" {
			texts = append(texts, cleaned)
		}
	}
	// Recheck live unattended activity after the RPC in case a scheduled round
	// or handover began while the transcript still showed an earlier owner turn.
	if c.recurringCallUnattended(ctx, machine, session) {
		return nil, false
	}
	return texts, true
}

// ownerExplicitlyRequestedRecurring verifies on the server that the current
// call is directly authorized by an explicit owner message in this turn.
// The model's user_requested flag is necessary (to distinguish model-inferred
// proposals) but never sufficient on its own.
func (c *Component) ownerExplicitlyRequestedRecurring(ctx context.Context, req recurringConsentRequest) bool {
	if !req.UserRequested {
		return false
	}
	texts, ok := c.VerifiedOwnerTurnTexts(ctx, req.MachineID, req.SessionID)
	if !ok {
		return false
	}
	combined := strings.TrimSpace(strings.Join(texts, "\n"))
	if combined == "" {
		return false
	}
	switch req.Action {
	case recurringConsentCreate, recurringConsentPromote:
		return ownerTextRequestsRecurringCreate(combined, req.Candidate.Cron)
	case recurringConsentEdit:
		return ownerTextRequestsRecurringEdit(combined, req.TargetID, req.TargetTitle, req.Candidate.Cron)
	default:
		return false
	}
}

func ownerTextRequestsRecurringCreate(text, cronExpr string) bool {
	if ownerRecurringCreateRe.MatchString(text) {
		return true
	}
	if cronExpr = strings.TrimSpace(cronExpr); cronExpr != "" && strings.Contains(strings.ToLower(text), strings.ToLower(cronExpr)) {
		return true
	}
	return false
}

func ownerTextRequestsRecurringEdit(text, targetID, targetTitle, cronExpr string) bool {
	if !OwnerRecurringEditActionRe.MatchString(text) {
		return false
	}
	if ownerTextRequestsRecurringCreate(text, cronExpr) || ownerRecurringEditTargetRe.MatchString(text) {
		return true
	}
	lowerText := strings.ToLower(text)
	if id := strings.TrimSpace(targetID); id != "" && strings.Contains(lowerText, strings.ToLower(id)) {
		return true
	}
	if title := strings.TrimSpace(targetTitle); title != "" {
		lowerTitle := strings.ToLower(title)
		minRunes := 3
		if len(title) > utf8.RuneCountInString(title) { // contains non-ASCII (e.g. CJK)
			minRunes = 2
		}
		if utf8.RuneCountInString(title) >= minRunes && strings.Contains(lowerText, lowerTitle) {
			return true
		}
		for _, noun := range commonRoutineNouns {
			if strings.Contains(title, noun) && strings.Contains(text, noun) {
				return true
			}
		}
	}
	return false
}

// taskDefinitionSnapshot captures every user-configurable definition field of a
// Task so no-op detection and stale-edit checks ignore runtime-only timestamps
// (LastRun, LastStatus, etc.) while catching any real schedule/prompt change.
type taskDefinitionSnapshot struct {
	Tags               []string      `json:"tags,omitempty"`
	Title              string        `json:"title,omitempty"`
	Prompt             string        `json:"prompt,omitempty"`
	Repeat             string        `json:"repeat,omitempty"`
	Time               string        `json:"time,omitempty"`
	Weekdays           []int         `json:"weekdays,omitempty"`
	Cron               string        `json:"cron,omitempty"`
	EveryMinutes       int           `json:"every_minutes,omitempty"`
	At                 time.Time     `json:"at,omitzero"`
	Enabled            bool          `json:"enabled"`
	Report             bool          `json:"report,omitempty"`
	Push               string        `json:"push,omitempty"`
	Inbox              string        `json:"inbox,omitempty"`
	Until              time.Time     `json:"until,omitzero"`
	CatchUpMinutes     int           `json:"catch_up_window_minutes,omitempty"`
	RunIf              *RoutineCheck `json:"run_if,omitempty"`
	FreshEachRun       bool          `json:"fresh_each_run,omitempty"`
	TodoID             string        `json:"todo_id,omitempty"`
	StallPolicy        string        `json:"stall_policy,omitempty"`
	PageID             string        `json:"page_id,omitempty"`
	Tier               string        `json:"tier,omitempty"`
	Delivery           *TaskDelivery `json:"delivery,omitempty"`
	SessionID          string        `json:"session_id,omitempty"`
	PromptSelections   bool          `json:"prompt_selections,omitempty"`
	ExecutionMachineID string        `json:"execution_machine_id,omitempty"`
	Cwd                string        `json:"cwd,omitempty"`
	Launcher           string        `json:"launcher,omitempty"`
	Model              string        `json:"model,omitempty"`
	PermissionMode     string        `json:"permission_mode,omitempty"`
	Effort             string        `json:"effort,omitempty"`
	Space              string        `json:"space,omitempty"`
	Facts              bool          `json:"facts,omitempty"`
	WakeOn             *TaskWakeOn   `json:"wake_on,omitempty"`
	Visitor            bool          `json:"visitor,omitempty"`
}

func canonicalTaskDefinition(t Task) []byte {
	at := t.At
	if t.Repeat != RepeatOnce {
		// Repeating tasks recompute At on runs and rearm; ignore next-run drift
		// so only real schedule/definition changes mark a task changed or stale.
		at = time.Time{}
	}
	raw, _ := json.Marshal(taskDefinitionSnapshot{
		Tags:               t.Tags,
		Title:              t.Title,
		Prompt:             t.Prompt,
		Repeat:             t.Repeat,
		Time:               t.Time,
		Weekdays:           t.Weekdays,
		Cron:               t.Cron,
		EveryMinutes:       t.EveryMinutes,
		At:                 at.UTC(),
		Enabled:            t.Enabled,
		Report:             t.Report,
		Push:               t.Push,
		Inbox:              t.Inbox,
		Until:              t.Until.UTC(),
		CatchUpMinutes:     t.CatchUpMinutes,
		RunIf:              t.RunIf,
		FreshEachRun:       t.FreshEachRun,
		TodoID:             t.TodoID,
		StallPolicy:        t.StallPolicy,
		PageID:             t.PageID,
		Tier:               t.Tier,
		Delivery:           t.Delivery,
		SessionID:          t.SessionID,
		PromptSelections:   t.PromptSelections,
		ExecutionMachineID: t.ExecutionMachineID,
		Cwd:                t.Cwd,
		Launcher:           t.Launcher,
		Model:              t.Model,
		PermissionMode:     t.PermissionMode,
		Effort:             t.Effort,
		Space:              t.Space,
		Facts:              t.Facts,
		WakeOn:             t.WakeOn,
		Visitor:            t.Visitor,
	})
	return raw
}

func sameTaskDefinition(a, b Task) bool {
	return bytes.Equal(canonicalTaskDefinition(a), canonicalTaskDefinition(b))
}

func scheduleConsentPushLabel(l i18n.Lang, t Task) string {
	if t.PushesOnlyAsked() {
		return i18n.T(l, "assistant-schedule.consent_push_asked")
	}
	return i18n.T(l, "assistant-schedule.consent_push_every")
}

func scheduleConsentSummary(l i18n.Lang, loc *time.Location, req recurringConsentRequest) string {
	key := "assistant-schedule.consent_create"
	switch req.Action {
	case recurringConsentEdit:
		key = "assistant-schedule.consent_edit"
	case recurringConsentPromote:
		key = "assistant-schedule.consent_promote"
	}
	title := req.Candidate.LabelIn(l)
	schedule := RuleText(req.Candidate, loc)
	pushLabel := scheduleConsentPushLabel(l, req.Candidate)
	lines := []string{
		i18n.T(l, key, i18n.Args{"title": title, "schedule": schedule, "push": pushLabel}),
	}
	if promptSummary := textfmt.Clip(textfmt.OneLine(req.Candidate.Prompt), 160); promptSummary != "" {
		lines = append(lines, i18n.T(l, "assistant-schedule.consent_prompt", i18n.Args{"prompt": promptSummary}))
	}
	if req.NewRunIf != nil && strings.TrimSpace(req.NewRunIf.Command) != "" {
		lines = append(lines, i18n.T(l, "assistant-schedule.consent_run_if", i18n.Args{"command": textfmt.Clip(textfmt.OneLine(req.NewRunIf.Command), 160)}))
	}
	return strings.Join(lines, "\n")
}

func scheduleConsentToolInput(loc *time.Location, req recurringConsentRequest) json.RawMessage {
	type taskSummary struct {
		ID       string        `json:"id,omitempty"`
		Title    string        `json:"title,omitempty"`
		Schedule string        `json:"schedule,omitempty"`
		Enabled  bool          `json:"enabled"`
		Push     string        `json:"push,omitempty"`
		Inbox    string        `json:"inbox,omitempty"`
		Tier     string        `json:"tier,omitempty"`
		Until    string        `json:"until,omitempty"`
		Prompt   string        `json:"prompt,omitempty"`
		RunIf    *RoutineCheck `json:"run_if,omitempty"`
	}
	summarize := func(t Task) taskSummary {
		s := taskSummary{
			ID:       t.ID,
			Title:    t.Label(),
			Schedule: RuleText(t, loc),
			Enabled:  t.Enabled,
			Push:     t.Push,
			Inbox:    t.Inbox,
			Tier:     t.Tier,
			Prompt:   t.Prompt,
			RunIf:    t.RunIf,
		}
		if !t.Until.IsZero() {
			s.Until = t.Until.In(loc).Format("2006-01-02 15:04")
		}
		return s
	}
	payload := struct {
		Action   string       `json:"action"`
		Task     taskSummary  `json:"task"`
		Previous *taskSummary `json:"previous,omitempty"`
	}{
		Action: req.Action,
		Task:   summarize(req.Candidate),
	}
	if req.Previous != nil {
		prev := summarize(*req.Previous)
		payload.Previous = &prev
	}
	raw, _ := json.Marshal(payload)
	return raw
}

// confirmRecurringTask routes an unverified, model-inferred, unattended, or
// cross-turn recurring task change through waitPreparedCard so the owner sees
// a phone confirmation card (75s initial wait, 24h retained card). Nothing is
// written unless the owner explicitly approves.
func (c *Component) confirmRecurringTask(ctx context.Context, req recurringConsentRequest, apply func(context.Context, proto.Resolution) (string, error)) (string, error) {
	l := c.host.Lang(ctx)
	loc := c.host.Location(ctx)
	now := time.Now().UTC()
	replacement := req.MachineID + "\x00" + req.SessionID + "\x00schedule\x00new\x00" + req.Candidate.Label() + "\x00" + RuleText(req.Candidate, loc)
	if req.TargetID != "" {
		replacement = req.MachineID + "\x00" + req.SessionID + "\x00schedule\x00" + req.TargetID
	}
	ix := proto.Interaction{
		ID:            "ix_" + randomHex(6),
		MachineID:     req.MachineID,
		SessionID:     req.SessionID,
		Kind:          proto.IxPermission,
		ToolName:      req.ToolName,
		Summary:       scheduleConsentSummary(l, loc, req),
		ToolInput:     scheduleConsentToolInput(loc, req),
		SessionTitle:  "Persona",
		DecisionClass: proto.DecisionDirection,
		CreatedAt:     now,
		ExpiresAt:     now.Add(c.host.SettingCardWait()),
	}
	op := approvalops.Operation{
		Replacement: replacement,
		Denied:      "The owner declined this recurring task change; nothing changed.",
		Unanswered:  prompts.RenderSettingUnanswered(),
		Apply:       apply,
	}
	outcome, err := c.host.WaitPreparedCard(ctx, ix, op)
	return outcome.Text, err
}

func (c *Component) fleetAutonomyRecurringEligible(ctx context.Context, req recurringConsentRequest) bool {
	if c.fleetAutonomyAllowed == nil || c.fleetAutonomyAudit == nil {
		return false
	}
	if c.IsUnattended(ctx, req.MachineID, req.SessionID) {
		return false
	}
	targetMachine := c.TaskMachine(ctx, req.Candidate)
	if !c.fleetAutonomyAllowed(ctx, req.MachineID, req.SessionID, targetMachine) {
		return false
	}
	callerSpace, _ := c.host.SelfSpace(ctx, req.SessionID)
	prevSpace := ""
	hasPromptSelections := req.Candidate.PromptSelections
	if req.Previous != nil {
		prevSpace = req.Previous.Space
		hasPromptSelections = hasPromptSelections || req.Previous.PromptSelections
	}
	hasNewRunIf := req.NewRunIf != nil || (req.Action == recurringConsentCreate && req.Candidate.RunIf != nil)
	usesAPI := req.Candidate.Launcher != "" && c.host.Models().IsAPILauncher(ctx, req.Candidate.Launcher)
	cronMinGap := 0
	if req.Candidate.Repeat == RepeatCron {
		r, err := ParseCron(req.Candidate.Cron)
		if err != nil {
			return false
		}
		cronMinGap = r.Gap()
	}
	return cardpolicy.InternalScheduleEligible(cardpolicy.NewInternalScheduleInput(
		true, true, hasNewRunIf, hasPromptSelections,
		callerSpace, req.Candidate.Space, prevSpace,
		req.Candidate.Push, req.Candidate.Inbox,
		usesAPI, req.Candidate.Repeat, req.Candidate.EveryMinutes, cronMinGap, !req.Candidate.Until.IsZero(),
	))
}

func (c *Component) applyFleetAutonomyRecurring(ctx context.Context, req recurringConsentRequest, commit func(context.Context) (string, error)) (string, error) {
	l := c.host.Lang(ctx)
	loc := c.host.Location(ctx)
	summary := scheduleConsentSummary(l, loc, req)
	before := json.RawMessage("null")
	if req.Previous != nil {
		before = canonicalTaskDefinition(*req.Previous)
	}
	after := canonicalTaskDefinition(req.Candidate)
	restoreTool := req.ToolName
	var restoreArgs json.RawMessage
	switch {
	case req.Action == recurringConsentCreate && req.ToolName == "schedule_followup":
		restoreTool = "cancel_followup"
		restoreArgs, _ = json.Marshal(struct {
			ID string `json:"id"`
		}{ID: req.Candidate.ID})
	case req.Action == recurringConsentCreate:
		restoreTool = "schedule_routine"
		restoreArgs, _ = json.Marshal(struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}{ID: req.Candidate.ID, Enabled: false})
	case req.Previous != nil:
		restoreArgs, _ = json.Marshal(struct {
			ID       string          `json:"id"`
			Previous json.RawMessage `json:"previous"`
		}{ID: req.Candidate.ID, Previous: before})
	}
	var out string
	err := c.fleetAutonomyAudit(ctx, req.MachineID, req.SessionID, req.ToolName, req.ToolName+"."+req.Action, req.Candidate.ID, summary, before, after, restoreTool, restoreArgs, func(saveCtx context.Context) error {
		var saveErr error
		out, saveErr = commit(saveCtx)
		return saveErr
	})
	return out, err
}
