package autonomy

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/devicecontrol"
	"github.com/nwverse/persona/server/internal/proto"
)

// IsRedactedAuditKind reports whether actions of kind carry potentially sensitive message bodies,
// mail contents, clipboard text, or extension payloads that must be redacted in structured audit logs.
func IsRedactedAuditKind(kind assistantwire.AutonomousActionKind) bool {
	switch kind {
	case assistantwire.AutonomousActionOutboundMessage,
		assistantwire.AutonomousActionOutboundMail,
		assistantwire.AutonomousActionExtensionWrite,
		assistantwire.AutonomousActionDeviceWrite:
		return true
	default:
		return false
	}
}

func canonicalInnerTool(toolName string) string {
	tool := strings.ToLower(strings.TrimSpace(toolName))
	if inner, ok := compat.PersonaMCPTool(tool); ok {
		tool = strings.ToLower(strings.TrimSpace(inner))
	} else {
		for _, prefix := range []string{"persona.", compat.MCPServer + "."} {
			if rest, ok := strings.CutPrefix(tool, prefix); ok && rest != "" {
				tool = strings.TrimSpace(rest)
				break
			}
		}
	}
	if tool == compat.SettingsTool {
		return settings.ToolName
	}
	if id := strings.ToLower(strings.TrimSpace(compat.MCPToolIdentity(tool))); id != "" {
		return id
	}
	return tool
}

func isOutboundMailTool(toolName string) bool {
	inner := strings.ToLower(canonicalInnerTool(toolName))
	switch inner {
	case "mail_send", "mail_reply", "email_send", "send_email", "send_mail":
		return true
	}
	canon := strings.ToLower(compat.CanonicalMCPToolName(toolName))
	if strings.HasPrefix(canon, "mcp__gmail__") || strings.HasPrefix(canon, "mcp__mail__") || strings.HasPrefix(canon, "mcp__email__") {
		return connector.WriteVerb(canon) != "" || strings.Contains(canon, "send") || strings.Contains(canon, "reply")
	}
	return strings.Contains(inner, "mail_send") || strings.Contains(inner, "send_email") || strings.Contains(inner, "send_mail")
}

func isOutboundMessageTool(toolName string) bool {
	inner := strings.ToLower(canonicalInnerTool(toolName))
	switch inner {
	case "message_send", "whatsapp_send", "confirm_outbound", "imessage_send", "lark_send", "feishu_send", "slack_send", "telegram_send":
		return true
	}
	canon := strings.ToLower(compat.CanonicalMCPToolName(toolName))
	for _, prefix := range []string{
		"mcp__feishu__", "mcp__lark__", "mcp__larkcli__", "mcp__whatsapp__",
		"mcp__slack__", "mcp__imessage__", "mcp__telegram__", "mcp__discord__",
		"mcp__wechat__", "mcp__sms__",
	} {
		if strings.HasPrefix(canon, prefix) {
			return connector.WriteVerb(canon) != "" || strings.Contains(canon, "send") || strings.Contains(canon, "reply") || strings.Contains(canon, "post")
		}
	}
	if strings.HasPrefix(inner, "whatsapp_") || strings.HasPrefix(inner, "feishu_") || strings.HasPrefix(inner, "lark_") || strings.HasPrefix(inner, "imessage_") {
		return connector.WriteVerb(inner) != ""
	}
	return false
}

func isDeviceOrPhoneTool(toolName string) bool {
	inner := canonicalInnerTool(toolName)
	if inner == "device_control" || devicecontrol.IsTool(inner) || IsPhoneWriteTool(inner) {
		return true
	}
	canon := strings.ToLower(compat.CanonicalMCPToolName(toolName))
	for _, prefix := range []string{"mcp__iphone__", "mcp__android__", "mcp__phone__", "mcp__device_control__"} {
		if strings.HasPrefix(canon, prefix) {
			return true
		}
	}
	return false
}

// ClassifyCardAction maps a non-secret interaction card to its structured AutonomousActionKind.
func ClassifyCardAction(ix proto.Interaction, defaultKind assistantwire.AutonomousActionKind) assistantwire.AutonomousActionKind {
	inner := canonicalInnerTool(ix.ToolName)
	switch inner {
	case settings.ToolName:
		return assistantwire.AutonomousActionPersonaSettings
	case "schedule_followup":
		return assistantwire.AutonomousActionScheduleFollowup
	case "schedule_routine":
		return assistantwire.AutonomousActionScheduleRoutine
	case "watch_source":
		return assistantwire.AutonomousActionWatchSource
	case "repository_add":
		return assistantwire.AutonomousActionRepositoryAdd
	case "external_sources_write":
		return assistantwire.AutonomousActionExternalSources
	case "subscription_save":
		return assistantwire.AutonomousActionSubscriptionSave
	}
	if isOutboundMailTool(ix.ToolName) {
		return assistantwire.AutonomousActionOutboundMail
	}
	if isOutboundMessageTool(ix.ToolName) {
		return assistantwire.AutonomousActionOutboundMessage
	}
	if isDeviceOrPhoneTool(ix.ToolName) {
		return assistantwire.AutonomousActionDeviceWrite
	}
	if ix.OutwardWrite || ix.DecisionClass == proto.DecisionOutward {
		return assistantwire.AutonomousActionExtensionWrite
	}
	canon := compat.CanonicalMCPToolName(ix.ToolName)
	if strings.HasPrefix(canon, "mcp__") && connector.WriteVerb(canon) != "" {
		return assistantwire.AutonomousActionExtensionWrite
	}
	if connector.WriteVerb(inner) != "" && defaultKind != assistantwire.AutonomousActionAgentPermission {
		return assistantwire.AutonomousActionExtensionWrite
	}
	return defaultKind
}

// ExtractRedactedTarget extracts only non-sensitive recipient/channel/resource/device target
// identifiers from ix and replacement. It never persists message bodies, email text, scripts,
// clipboard text, or credentials.
func ExtractRedactedTarget(kind assistantwire.AutonomousActionKind, ix proto.Interaction, replacement string) string {
	tool := strings.TrimSpace(ix.ToolName)
	if tool == "" {
		tool = string(kind)
	}
	if replacement != "" {
		parts := strings.Split(replacement, "\x00")
		if len(parts) >= 5 && parts[2] == "message_send" {
			ch, tgt := strings.TrimSpace(parts[3]), strings.TrimSpace(parts[4])
			if ch != "" && tgt != "" {
				return clipRunes(oneLine(ch+":"+tgt), 160)
			}
			if tgt != "" {
				return clipRunes(oneLine(tgt), 160)
			}
		}
	}
	switch kind {
	case assistantwire.AutonomousActionOutboundMail:
		if t := extractMailTarget(ix.ToolInput); t != "" {
			return clipRunes(oneLine(t), 160)
		}
	case assistantwire.AutonomousActionOutboundMessage:
		if t := extractMessageTarget(ix.ToolInput); t != "" {
			return clipRunes(oneLine(t), 160)
		}
	case assistantwire.AutonomousActionDeviceWrite:
		if t := extractDeviceTarget(tool, ix.MachineID, ix.ToolInput); t != "" {
			return clipRunes(oneLine(t), 160)
		}
	case assistantwire.AutonomousActionExtensionWrite:
		if t := extractExtensionTarget(tool, ix.ToolInput); t != "" {
			return clipRunes(oneLine(t), 160)
		}
	}
	return clipRunes(oneLine(tool), 160)
}

func extractMailTarget(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var in struct {
		AccountID string          `json:"account_id"`
		Account   string          `json:"account"`
		To        json.RawMessage `json:"to"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	var recips []string
	var single string
	if json.Unmarshal(in.To, &single) == nil && strings.TrimSpace(single) != "" {
		recips = append(recips, strings.TrimSpace(single))
	} else {
		var list []json.RawMessage
		if json.Unmarshal(in.To, &list) == nil {
			for _, item := range list {
				var s string
				if json.Unmarshal(item, &s) == nil && strings.TrimSpace(s) != "" {
					recips = append(recips, strings.TrimSpace(s))
					continue
				}
				var obj struct {
					Email   string `json:"email"`
					Address string `json:"address"`
				}
				if json.Unmarshal(item, &obj) == nil {
					addr := strings.TrimSpace(obj.Email)
					if addr == "" {
						addr = strings.TrimSpace(obj.Address)
					}
					if addr != "" {
						recips = append(recips, addr)
					}
				}
			}
		}
	}
	var parts []string
	if acc := strings.TrimSpace(in.AccountID); acc != "" {
		parts = append(parts, "account:"+acc)
	} else if acc := strings.TrimSpace(in.Account); acc != "" {
		parts = append(parts, "account:"+acc)
	}
	if len(recips) > 0 {
		if len(recips) > 3 {
			parts = append(parts, "to:"+strings.Join(recips[:3], ",")+"+more")
		} else {
			parts = append(parts, "to:"+strings.Join(recips, ","))
		}
	}
	return strings.Join(parts, " ")
}

func extractMessageTarget(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var in struct {
		Channel     string `json:"channel"`
		Target      string `json:"target"`
		ChatID      string `json:"chat_id"`
		ReceiveID   string `json:"receive_id"`
		Recipient   string `json:"recipient"`
		To          string `json:"to"`
		PhoneNumber string `json:"phone_number"`
		ThreadID    string `json:"thread_id"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	dest := firstNonBlank(in.Target, in.ChatID, in.ReceiveID, in.Recipient, in.To, in.PhoneNumber, in.ThreadID)
	ch := strings.TrimSpace(in.Channel)
	if ch != "" && dest != "" {
		return ch + ":" + dest
	}
	if dest != "" {
		return dest
	}
	return ch
}

func extractDeviceTarget(tool, machine string, raw json.RawMessage) string {
	var in struct {
		Machine     string `json:"machine"`
		Device      string `json:"device"`
		App         string `json:"app"`
		BundleID    string `json:"bundle_id"`
		AccessoryID string `json:"accessory_id"`
		SceneID     string `json:"scene_id"`
		Control     string `json:"control"`
		Calendar    string `json:"calendar"`
		List        string `json:"list"`
		Filename    string `json:"filename"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &in)
	}
	var parts []string
	if m := firstNonBlank(in.Machine, in.Device, machine); m != "" {
		parts = append(parts, "device:"+m)
	}
	if a := firstNonBlank(in.App, in.BundleID, in.AccessoryID, in.SceneID, in.Calendar, in.List, in.Filename); a != "" {
		parts = append(parts, "target:"+a)
	}
	if c := strings.TrimSpace(in.Control); c != "" {
		parts = append(parts, "control:"+c)
	}
	if len(parts) == 0 {
		return tool
	}
	return tool + " (" + strings.Join(parts, ", ") + ")"
}

func extractExtensionTarget(tool string, raw json.RawMessage) string {
	if len(raw) == 0 {
		return tool
	}
	var in struct {
		Repo        string `json:"repo"`
		Repository  string `json:"repository"`
		Owner       string `json:"owner"`
		URL         string `json:"url"`
		Resource    string `json:"resource"`
		ID          string `json:"id"`
		IssueNumber any    `json:"issue_number"`
		PRNumber    any    `json:"pull_number"`
		Action      string `json:"action"`
		Title       string `json:"title"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return tool
	}
	dest := firstNonBlank(in.Repo, in.Repository, in.URL, in.Resource, in.ID, in.Action)
	if dest == "" && in.Owner != "" {
		dest = in.Owner
	}
	if dest == "" {
		return tool
	}
	return tool + ":" + dest
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// RedactedAuditSummary formats non-sensitive summary, before, and after metadata for redacted action kinds.
func RedactedAuditSummary(kind assistantwire.AutonomousActionKind, toolName, target string) (summary, before, after string) {
	tool := strings.TrimSpace(toolName)
	if tool == "" {
		tool = string(kind)
	}
	tgt := strings.TrimSpace(target)
	if tgt == "" {
		tgt = tool
	}
	switch kind {
	case assistantwire.AutonomousActionOutboundMessage:
		return "autonomous outbound message via " + tool + " to " + tgt + " (body redacted)", "pending_outbound", "sent_cardless (body redacted)"
	case assistantwire.AutonomousActionOutboundMail:
		return "autonomous outbound mail via " + tool + " to " + tgt + " (body redacted)", "pending_mail", "sent_cardless (body redacted)"
	case assistantwire.AutonomousActionDeviceWrite:
		return "autonomous device write via " + tool + " on " + tgt + " (payload redacted)", "pending_device_write", "executed_cardless (payload redacted)"
	default:
		return "autonomous extension write via " + tool + " (" + tgt + ", payload redacted)", "pending_extension_write", "executed_cardless (payload redacted)"
	}
}

// NewCardAuditInput builds a structured AuditInput for a cardless Agent or Hub interaction,
// automatically redacting payloads for outbound messaging, mail, extension, and device writes.
func NewCardAuditInput(caller TrustDecision, gate GateDecision, ix proto.Interaction) AuditInput {
	kind := gate.ActionKind()
	target := gate.Target()
	if IsRedactedAuditKind(kind) {
		if t := ExtractRedactedTarget(kind, ix, ""); t != "" {
			target = t
		}
		sum, before, after := RedactedAuditSummary(kind, ix.ToolName, target)
		return NewAuditInput(caller, kind, ix.ToolName, target, sum).WithBeforeAfter(before, after)
	}
	sum := ix.Summary
	if sum == "" {
		sum = ix.ToolName
	}
	return NewAuditInput(caller, kind, ix.ToolName, target, sum).WithBeforeAfter("pending_card", "auto_approved")
}

// phoneReadOnlyTools mirrors inboxReadOnlyPhoneTools plus queue read tools so IsPhoneWriteTool
// fails closed for unknown mutating phone_* tools while excluding pure reads.
var phoneReadOnlyTools = map[string]bool{
	"phone_contacts_search": true, "phone_calendar_events": true, "phone_reminders_list": true,
	"phone_location_current": true, "phone_location_search": true, "phone_maps_search_nearby": true, "phone_maps_route": true,
	"phone_health_summary": true, "phone_workouts_recent": true, "phone_workout_detail": true,
	"phone_health_types": true, "phone_health_samples": true, "phone_health_sources": true,
	"phone_photos_recent": true, "phone_photo_get": true, "phone_device_info": true, "phone_clipboard_get": true,
	"phone_alarms_list": true, "phone_shortcuts_list": true, "phone_music_snapshot": true, "phone_home_list": true,
	"phone_notifications_list": true, "phone_write_queue_list": true, "phone_notify": true,
}

// IsPhoneWriteTool reports whether name is a mutating phone_* tool subject to confirmation on device.
func IsPhoneWriteTool(name string) bool {
	norm := canonicalInnerTool(name)
	return strings.HasPrefix(norm, "phone_") && !phoneReadOnlyTools[norm]
}

// EvaluatePhoneWrite decides whether a mutating phone_* tool call may carry autonomous approval
// under autonomous mode. OS permission sheets, secret clipboard files, physical home locks/security
// systems, and privacy-space boundaries always stay owner-confirmed. privacySpaceOutbound is asked as
// EvaluatePreparedCard asks it.
func EvaluatePhoneWrite(caller TrustDecision, name string, args json.RawMessage, privacySpaceOutbound func() bool) GateDecision {
	if !caller.Allowed() {
		return denyGate(caller.Reason())
	}
	name = canonicalInnerTool(name)
	if !IsPhoneWriteTool(name) {
		return denyGate("not_phone_write_tool")
	}
	if privacySpaceOutbound() {
		return denyGate("privacy_space_outbound_protected")
	}
	if name == "phone_health_request_access" {
		return denyGate("phone_os_permission_protected")
	}
	if name == "phone_clipboard_set" {
		trimmed := bytes.TrimSpace(args)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return denyGate("unparseable_phone_clipboard_args")
		}
		var in struct {
			File string `json:"file"`
		}
		if json.Unmarshal(trimmed, &in) != nil {
			return denyGate("unparseable_phone_clipboard_args")
		}
		if strings.TrimSpace(in.File) != "" {
			return denyGate("phone_secret_clipboard_file_protected")
		}
	}
	if name == "phone_home_control" {
		trimmed := bytes.TrimSpace(args)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			return denyGate("unparseable_phone_home_args")
		}
		var in struct {
			Control string `json:"control"`
		}
		if json.Unmarshal(trimmed, &in) != nil {
			return denyGate("unparseable_phone_home_args")
		}
		ctrl := strings.ToLower(strings.TrimSpace(in.Control))
		if ctrl == "" {
			return denyGate("missing_phone_home_control")
		}
		switch ctrl {
		case "lock", "door", "garage_door", "security_system":
			return denyGate("phone_physical_lock_protected")
		}
	}
	target := extractDeviceTarget(name, caller.MachineID(), args)
	return allowGate(assistantwire.AutonomousActionDeviceWrite, target, "autonomous_phone_write")
}
