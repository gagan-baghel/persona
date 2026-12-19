package codexask

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// RemoteAsk planning and claim rules for the Codex app-server observer
// (#33387 W9-A5b). The node owns the codexRemote maps, locks, peer call and
// wire reply (and the forbidden codex_remote.go keeps those fields); this core
// owns the method classification, card projection, typed response builders and
// the claim/delivery predicates so the remote-ask state machine is testable.

// RemoteAskPorts are the node-owned text helpers the planner needs.
type RemoteAskPorts struct {
	shellQuote  func(string) string
	unwrapShell func(string) string
	lang        i18n.Lang
}

// NewRemoteAskPorts builds the text-helper port.
func NewRemoteAskPorts(shellQuote, unwrapShell func(string) string, lang i18n.Lang) RemoteAskPorts {
	return RemoteAskPorts{shellQuote: shellQuote, unwrapShell: unwrapShell, lang: lang}
}

// RemoteAskInput is everything PlanRemoteAsk needs from one incoming request.
type RemoteAskInput struct {
	method    string
	req       RemoteRequest
	base      proto.Interaction // id/session/cwd/title/timestamps/tool id/reason already set
	basePaths []string          // t.files[itemID]
	home      string            // c.spec.Home
	ports     RemoteAskPorts
}

// NewRemoteAskInput builds one planner input.
func NewRemoteAskInput(method string, req RemoteRequest, base proto.Interaction, basePaths []string, home string, ports RemoteAskPorts) RemoteAskInput {
	return RemoteAskInput{method: method, req: req, base: base, basePaths: basePaths, home: home, ports: ports}
}

// RemoteAskPlan is the projected card and its response builder.
type RemoteAskPlan struct {
	interaction           proto.Interaction
	respond               func(proto.Resolution) (any, bool)
	commandOrFileApproval bool
	legacy                bool
}

// Interaction is the projected card.
func (p RemoteAskPlan) Interaction() proto.Interaction { return p.interaction }

// Respond builds the wire response for a hub resolution.
func (p RemoteAskPlan) Respond() func(proto.Resolution) (any, bool) { return p.respond }

// CommandOrFileApproval reports a command/file approval card.
func (p RemoteAskPlan) CommandOrFileApproval() bool { return p.commandOrFileApproval }

// Legacy reports a legacy approval method.
func (p RemoteAskPlan) Legacy() bool { return p.legacy }

// PlanRemoteAsk classifies an app-server request and builds its interaction and
// wire response. ok is false when the request must be dropped without a card
// (unsupported method, unparsable command, unrepresentable input).
func PlanRemoteAsk(in RemoteAskInput) (RemoteAskPlan, bool) {
	r := in.req
	ix := in.base
	paths := append([]string(nil), in.basePaths...)
	commandOrFileApproval := false
	switch in.method {
	case "item/commandExecution/requestApproval", "execCommandApproval", "item/fileChange/requestApproval", "applyPatchApproval":
		ix.Kind = proto.IxPermission
		commandOrFileApproval = true
		legacy := in.method == "execCommandApproval" || in.method == "applyPatchApproval"
		var amendments ApprovalAmendments
		if in.method == "item/commandExecution/requestApproval" || in.method == "execCommandApproval" {
			var command string
			if json.Unmarshal(r.Command, &command) != nil && len(r.Command) > 0 {
				var argv []string
				if json.Unmarshal(r.Command, &argv) != nil {
					return RemoteAskPlan{}, false
				}
				for i, arg := range argv {
					argv[i] = in.ports.shellQuote(arg)
				}
				command = strings.Join(argv, " ")
			}
			ix.ToolName, ix.Summary = "Bash", in.ports.unwrapShell(command)
			if r.OffersDecision("acceptForSession") {
				ix.AlwaysLabel = "本会话不再问这个命令"
			}
			amendments = r.ApprovalAmendments(&ix, in.home, in.ports.lang)
			ix.ToolInput, _ = json.Marshal(commandToolInput{Command: ix.Summary})
		} else {
			paths = append(paths, slices.Sorted(maps.Keys(r.FileChanges))...)
			if r.GrantRoot != "" {
				paths = append(paths, r.GrantRoot)
			}
			ix.ToolName, ix.AlwaysLabel = "Edit", "本会话不再问这些文件"
			ix.Summary = firstNonEmpty(strings.Join(paths, "\n"), "修改文件")
			ix.ToolInput, _ = json.Marshal(filePathToolInput{FilePath: firstNonEmpty(paths...)})
		}
		response := func(res proto.Resolution) (any, bool) {
			decision := amendments.Approval(res, legacy)
			return approvalDecisionWire{Decision: decision}, decision != nil && r.OffersDecision(decision)
		}
		return RemoteAskPlan{interaction: ix, respond: response, commandOrFileApproval: commandOrFileApproval, legacy: legacy}, true
	case "item/permissions/requestApproval":
		ix.Kind, ix.ToolName, ix.Summary, ix.ToolInput = proto.IxPermission, "权限", "Codex 要更多权限："+CompactJSON(r.Permissions), r.Permissions
		ix.AlwaysLabel = "本会话都给这些权限"
		return RemoteAskPlan{interaction: ix, respond: func(res proto.Resolution) (any, bool) {
			return PermissionsDecision(r.Permissions, res)
		}}, true
	case "item/tool/requestUserInput":
		if !r.UserInputCard(&ix) {
			return RemoteAskPlan{}, false
		}
		return RemoteAskPlan{interaction: ix, respond: func(res proto.Resolution) (any, bool) {
			return UserInputDecision(&r, ix.Kind, res)
		}}, true
	case "mcpServer/elicitation/request":
		if r.Meta.Kind == "mcp_tool_call" {
			ix.Kind, ix.ToolName, ix.Summary = proto.IxPermission, "mcp__"+r.ServerName, r.Message
			ix.ToolInput, _ = json.Marshal(r.Meta.ToolParams)
		} else {
			switch r.Mode {
			case "form", "openai/form", "openaiForm":
				if !ElicitationObject(r.RequestedSchema) {
					return RemoteAskPlan{}, false
				}
				r.Mode = "form"
			case "url":
			default:
				return RemoteAskPlan{}, false
			}
			ix.Kind, ix.MCPServerName, ix.CanCancel = proto.IxElicitation, r.ServerName, true
			ix.Elicitation = &proto.Elicitation{Mode: r.Mode, Message: firstNonEmpty(r.Message, r.Description, r.Title),
				RequestedSchema: r.RequestedSchema, URL: r.URL, ID: r.ElicitationID}
		}
		return RemoteAskPlan{interaction: ix, respond: func(res proto.Resolution) (any, bool) {
			return ElicitationDecision(res)
		}}, true
	default:
		return RemoteAskPlan{}, false
	}
}

type commandToolInput struct {
	Command string `json:"command"`
}

type filePathToolInput struct {
	FilePath string `json:"file_path"`
}

type approvalDecisionWire struct {
	Decision any `json:"decision"`
}

// CanStartClaim is the first readiness guard before an ask is built: the
// connection is ready, the thread exists and is joined, and the key is not
// finished or already tracked.
func CanStartClaim(ready, threadExists, joined, finished, existing bool) bool {
	return ready && threadExists && joined && !finished && !existing
}

// CanRegisterClaim is the second guard under the claim lock: nothing finished
// or tracked the key in the meantime.
func CanRegisterClaim(ready, finished, existing bool) bool {
	return ready && !finished && !existing
}

// CanDeliver is the post-answer guard: this goroutine still owns the claim, the
// ask is not finished, the connection and joined thread are current and not
// provisional, and the request context is alive.
func CanDeliver(claimCurrent, finished, ready, joined, provisional, ctxDone bool) bool {
	return claimCurrent && !finished && ready && joined && !provisional && !ctxDone
}

// ValidRemoteResolution is the acceptance predicate for a hub answer. The
// request must succeed with a live context; dismiss/remembered/late answers are
// rejected; a supervisor decision is accepted only for a permission on a
// parent session answered by the assistant; cancellations must match the card's
// cancel policy.
func ValidRemoteResolution(reqErr, ctxErr error, res proto.Resolution, fromSupervisor bool, ix proto.Interaction) bool {
	validCancel := ix.Kind != proto.IxQuestion || (ix.CanCancel && res.IsQuestionCancel())
	return reqErr == nil && ctxErr == nil && !res.Dismiss && !res.Remembered &&
		(res.AnsweredBy == "" || fromSupervisor) &&
		!res.Late && (!res.Cancel || validCancel)
}

// RefusedFollowUp reports whether a non-legacy permission denial with feedback
// should be rendered back into the Codex thread as the next message.
func RefusedFollowUp(method string, ix proto.Interaction, res proto.Resolution) bool {
	return method != "execCommandApproval" && method != "applyPatchApproval" &&
		method != "item/tool/requestUserInput" &&
		ix.Kind == proto.IxPermission && res.Allow != nil && !*res.Allow &&
		strings.TrimSpace(res.Message) != "" && !res.Cancel && res.Action != "cancel"
}
