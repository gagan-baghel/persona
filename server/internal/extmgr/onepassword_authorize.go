package extmgr

// Cross-repo contract for the 1Password extension's explicit desktop authorization (onepassword 0.4.11,
// nwverse/persona-extensions#1722). Everything the Hub must know about that release lives here: the five-state
// op.authorize answer, the user-initiated action deadline, the minimum Hub/package version and the structured
// secrets.store gate. Other extensions and ordinary UI/node calls keep their existing behavior.

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	onepasswordExtensionID   = "onepassword"
	onepasswordConnectionUI  = "connection"
	onepasswordCheckAgain    = "refresh"
	opAuthorizeMethod        = "op.authorize"
	opAuthorizeMinVersion    = "0.4.11"
	opAuthorizeCallBudget    = interactiveUIActionCallBudget
	opAuthorizeStoreCode     = "authorization_required"
	opAuthorizeStoreAction   = "op.authorize"
	opAuthorizeLegacyCode    = "locked"
	opAuthorizeReasonCold    = "process_cold"
	opAuthorizeReasonIdle    = "idle_window_elapsed"
	opAuthorizeReasonHard    = "hard_window_elapsed"
	opAuthorizeStateAbsent   = "absent"
	opAuthorizeStateCold     = "cold"
	opAuthorizeStateAwaiting = "awaiting_approval"
	opAuthorizeStateOK       = "authorized"
	opAuthorizeStateLocked   = "locked"
)

// errOnePasswordHubTooOld stops the pre-0.4.11 Connection page before its Check again action can silently take the
// old quiet metadata-refresh path. The registry version belongs to the exact Hub runtime handling the action.
var errOnePasswordHubTooOld = i18n.ErrEnglish("hub-extension_ui.onepassword_update_required", i18n.Args{"version": opAuthorizeMinVersion})

// opAuthorizeAnswer is the stable, non-secret result of the node method. Message is fixed guidance from the node;
// clients localize from State/Code rather than parsing it, and the Hub never logs it.
type opAuthorizeAnswer struct {
	State   string `json:"state"`
	Code    string `json:"code,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Prompt  bool   `json:"prompt"`
	Message string `json:"message,omitempty"`
}

var opAuthorizeStates = map[string]struct{}{
	opAuthorizeStateAbsent:   {},
	opAuthorizeStateCold:     {},
	opAuthorizeStateAwaiting: {},
	opAuthorizeStateOK:       {},
	opAuthorizeStateLocked:   {},
}

var errOpAuthorizeStateMissing = errors.New("op.authorize answer has no state")

// parseOpAuthorizeAnswer recognizes the explicit result without rejecting unknown fields (a newer package may add
// one). A missing state means an older program or a compatibility answer that does not implement the contract, so
// the caller reports update required rather than guessing "authorized" or falling back to a quiet read.
func parseOpAuthorizeAnswer(raw json.RawMessage) (opAuthorizeAnswer, error) {
	var a opAuthorizeAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, err
	}
	if strings.TrimSpace(a.State) == "" {
		return a, errOpAuthorizeStateMissing
	}
	return a, nil
}

// knownState says whether state is one of the five 0.4.11 values. An unknown nonempty state is passed through for
// forward compatibility; it is not mistaken for success.
func (a opAuthorizeAnswer) knownState() bool {
	_, ok := opAuthorizeStates[a.State]
	return ok
}

func isOpAuthorizeCall(extensionID, method string) bool {
	return extensionID == onepasswordExtensionID && method == opAuthorizeMethod
}

func isOnePasswordCheckAgain(extensionID, uiID, action string) bool {
	return extensionID == onepasswordExtensionID && uiID == onepasswordConnectionUI && action == onepasswordCheckAgain
}

func extensionVersionAtLeast(version, minimum string) bool {
	v, err := extension.ParseVersion(version)
	if err != nil {
		return false
	}
	m, err := extension.ParseVersion(minimum)
	if err != nil {
		return false
	}
	return v.Compare(m) >= 0
}

// onePasswordUIActionGate refuses the old Hub-side package before it can turn Check again into a quiet refresh.
// Newer packages own the explicit op.authorize call themselves.
func onePasswordUIActionGate(extensionID, uiID, action, hubVersion string) error {
	if !isOnePasswordCheckAgain(extensionID, uiID, action) {
		return nil
	}
	if extensionVersionAtLeast(hubVersion, opAuthorizeMinVersion) {
		return nil
	}
	return errOnePasswordHubTooOld
}

func opAuthorizeUpdateRequiredError() error {
	return &rpc.Error{
		Code:    proto.CodeExtensionUpdateRequired,
		Message: "extension update required: update 1Password to " + opAuthorizeMinVersion + " or later on this computer, then try again",
	}
}

func isUnknownNodeMethod(err error) bool {
	var re *rpc.Error
	if errors.As(err, &re) && re.Code == extension.CodeUnknownMethod {
		return true
	}
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	// Do not confuse an old Persona node that lacks plugin.node.call itself with an old op program that lacks
	// op.authorize: only the latter is an extension update.
	return strings.Contains(msg, "unknown method") && strings.Contains(msg, strings.ToLower(opAuthorizeMethod))
}

// authorizeNodeParams removes quiet from the explicit authorization call. The node also exempts authorize from its
// quiet gate, but enforcing it at the Hub boundary keeps an older/buggy caller from accidentally requesting the
// non-prompting path. Other parameters, including within_ms, pass through byte-for-byte as raw JSON values.
func authorizeNodeParams(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	delete(fields, "quiet")
	return json.Marshal(fields)
}

// storeAuthorizationRequired is the non-secret data of secrets.store's authorization_required error. It is kept for
// callers and tests; user-facing copy is fixed and never interpolates provider text.
type storeAuthorizationRequired struct {
	State      string `json:"state"`
	Reason     string `json:"reason"`
	LegacyCode string `json:"legacy_code"`
	Action     string `json:"action"`
}

func parseStoreAuthorizationRequired(raw json.RawMessage) *storeAuthorizationRequired {
	if len(raw) == 0 {
		return nil
	}
	var d storeAuthorizationRequired
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil
	}
	d.State = clip(d.State, 40)
	d.Reason = clip(d.Reason, 60)
	d.LegacyCode = clip(d.LegacyCode, 40)
	d.Action = clip(d.Action, 60)
	return &d
}
