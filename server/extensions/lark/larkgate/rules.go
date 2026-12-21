package larkgate

import (
	"encoding/json"
	"strings"
)

// These values match the action boundaries in the node gate port.
const (
	BoundaryOrdinary = 0
	BoundaryOutbound = 1
	BoundaryDeletion = 2
	cliMissingRisk   = "missing"
)

type actionRule struct {
	matches  func(string) bool
	what     string
	boundary int
}

// larkActions holds only the module-specific lark-cli patterns.
// Generic HTTP deletion, comment, mail and conversation-message patterns, plus the OpenAPI IM route,
// stay in the host so generic calls keep their confirmation boundary when Lark is absent.
var larkActions = []actionRule{
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/messages/delete`), "撤回消息", BoundaryDeletion},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /.*(?:/|\+|-)(?:delete|remove|trash|recall)(?:$|/|-)`), "删除", BoundaryDeletion},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /.*(?:comments|replies)/(?:create|reply)$`), "发表评论", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /mail/.*(?:send|reply|forward)$`), "发邮件", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /mail/\+.*(?:send|reply|forward)`), "发邮件", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/(?:messages/(?:create|reply|patch|update|send)|threads/forward)(?:/|$)`), "发消息", BoundaryOutbound},
	// lark-cli commands: "CLI /<domain>/<command>"
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/\+messages-send`), "发消息", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/\+messages-reply`), "回复消息", BoundaryOutbound},
	// Reaction create/add is an emit; `reactions/list` is a read and
	// `reactions/delete` matches the deletion rule above.
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/reactions/(?:create|add)(?:/|$)`), "表情回复", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/(messages/(forward|merge_forward)|threads/forward)`), "转发消息", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/messages/urgent`), "加急", BoundaryOutbound},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /im/`), "改群 / 会话", BoundaryOrdinary},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /(markdown|slides|whiteboard|mindnotes)`), "写文档", BoundaryOrdinary},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /task`), "改待办", BoundaryOrdinary},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /approval`), "处理审批", BoundaryOrdinary},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /calendar`), "建 / 改日程", BoundaryOrdinary},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /(docs|sheets|wiki|drive|base)`), "写文档", BoundaryOrdinary},
	// i18n-ignore: node-side gate card wording matched by original text
	{routePattern(`^CLI /mail`), "发 / 改邮件", BoundaryOrdinary},
}

var cliBoolFlags = map[string]bool{
	"--help": true, "-h": true, "--version": true, "-v": true, "--dry-run": true,
	"--reply-in-thread": true, "--quiet": true, "--raw": true,
}

// cliValueFlags are unambiguous lark-cli message/reply value flags (present in larkCLIKnownValueFlags
// and absent from larkCLIKnownBoolFlags) that always consume the next argv token, even when it starts
// with "-" (e.g., Markdown bullet lists, YAML frontmatter, or negative numbers).
var cliValueFlags = map[string]bool{
	"--as": true, "--audio": true, "--chat-id": true, "--content": true,
	"--file": true, "--format": true, "--idempotency-key": true, "--image": true,
	"--markdown": true, "--message-id": true, "--msg-type": true, "--receive-id": true,
	"--receive-id-type": true, "--text": true, "--user-id": true, "--uuid": true, "--video": true,
}

// CLIRead reports whether a lark-cli call only reads (its own read/missing risk level, or GET/HEAD via lark-cli api).
func (Classifier) CLIRead(method, risk string) bool {
	if method == "CLI" {
		return risk == "read" || risk == cliMissingRisk
	}
	return method == "GET" || method == "HEAD"
}

// ClassifyAction matches Feishu/Lark-specific action patterns for method and path.
func (Classifier) ClassifyAction(method, path string) (what string, boundary int, matched bool) {
	target := method + " " + path
	for _, a := range larkActions {
		if a.matches(target) {
			return a.what, a.boundary, true
		}
	}
	return "", BoundaryOrdinary, false
}

// CLIBotActor reports whether args explicitly select --as bot under pflag's last-value rules.
func (Classifier) CLIBotActor(args []string) bool {
	return flagValue(args, "--as") == "bot"
}

// ActorLabel is who a lark-cli write acts as on the phone card: the app's bot with --as bot, the user otherwise.
func (g Classifier) ActorLabel(args []string) string {
	if g.CLIBotActor(args) {
		return "以机器人身份" // i18n-ignore: node-side gate card wording matched by original text
	}
	return "以你的身份" // i18n-ignore: node-side gate card wording matched by original text
}

// CLISummary renders the phone card text for a lark-cli write.
func (g Classifier) CLISummary(method, _, risk string, args []string, what string) string {
	// i18n-ignore: node-side gate card wording matched by original text
	return g.ActorLabel(args) + "在飞书上" + what + riskNote(method, risk) + "\n" + prettyBody("lark-cli "+shellJoin(args))
}

// DefaultTitle is the default service title shown on lark-cli permission cards.
func (Classifier) DefaultTitle() string {
	return "飞书" // i18n-ignore: node-side gate card wording matched by original text
}

// riskNote marks the card when lark-cli calls a command high-risk, or could not say how risky it is.
func riskNote(method, risk string) string {
	switch {
	case method != "CLI":
		return ""
	case risk == "high-risk-write":
		return "（lark-cli 标为高风险）" // i18n-ignore: node-side gate card wording matched by original text
	case risk == "":
		return "（lark-cli 没给出风险等级）" // i18n-ignore: node-side gate card wording matched by original text
	}
	return ""
}

// shellJoin formats arguments as the user would type them on the phone card, quoting only where a shell needs it.
func shellJoin(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$`|&;<>()*?[]{}#~!") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

func prettyBody(body string) string {
	var v any
	if json.Unmarshal([]byte(body), &v) == nil {
		if b, err := json.MarshalIndent(v, "", "  "); err == nil {
			body = string(b)
		}
	}
	if r := []rune(body); len(r) > 2000 {
		body = string(r[:2000]) + "…"
	}
	return body
}

// flagValue follows pflag's last-value semantics, including --name=value. A value flag consumes
// its next argument even when that argument starts with a dash; -- ends flag parsing.
func flagValue(flags []string, name string) string {
	value := ""
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		if f == "--" {
			break
		}
		if !strings.HasPrefix(f, "-") {
			continue
		}
		key, val, inline := strings.Cut(f, "=")
		if !inline {
			if cliBoolFlags[key] {
				continue
			}
			if key != name {
				if i+1 >= len(flags) {
					// A trailing flag of unknown arity cannot change a --as value already parsed; keep it.
					break
				}
				// An unknown or ambiguous flag followed by another dash token may be a value flag consuming that
				// token as its value (so a later --as is not an option). Neither interpretation may retain an
				// earlier bot identity.
				if !cliValueFlags[key] && strings.HasPrefix(flags[i+1], "-") {
					return ""
				}
			}
			if i+1 >= len(flags) {
				if key == name {
					value = ""
				}
				break
			}
			i++
			val = flags[i]
		}
		if key == name {
			value = val
		}
	}
	return value
}
