package larkgateport

import "github.com/nwverse/persona/server/internal/proto"

type Access struct {
	mode       string
	assistant  bool
	restricted bool
	inbox      bool
}

func AccessFor(mode string, assistant, confirmWrites, inbox bool) Access {
	return Access{mode: mode, assistant: assistant, restricted: confirmWrites, inbox: inbox}
}

func (access Access) LocalNonInbox() bool {
	return !access.restricted && !access.inbox
}

func (access Access) InboxReadOnly() bool {
	return access.inbox && !access.restricted && access.mode == proto.ModeDefault
}

func (access Access) Bypass() bool {
	return access.assistant && !access.restricted && access.mode == proto.ModeBypass
}

func (access Access) FullAccess() bool {
	return access.Bypass() && !access.inbox
}

func (access Access) Mixed(classifiedSafe, needsApproval, ownerSend, suspectedOutbound bool) (action proto.CommandGateAction, grant bool) {
	if classifiedSafe && access.Bypass() {
		return proto.CommandGateActionAllow, false
	}
	if !needsApproval && !suspectedOutbound {
		return "", false
	}
	if access.FullAccess() && !ownerSend && !suspectedOutbound {
		return proto.CommandGateActionAllow, true
	}
	return proto.CommandGateActionConfirm, false
}

func (access Access) BypassConfirmation(classifiedShortcut, safe, ownerSend bool) bool {
	if ownerSend {
		return false
	}
	if classifiedShortcut && access.mode == proto.ModeBypass && access.LocalNonInbox() && safe {
		return true
	}
	return access.Bypass() && (safe || access.FullAccess())
}
