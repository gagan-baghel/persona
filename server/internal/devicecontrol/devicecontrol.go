// Package devicecontrol classifies device-control approval cards (computer, browser, and iPhone
// tools) against the owner's six decision classes and enforces the execution gate for
// supervisor-routed approvals. Ordinary device control is execution, not one of the owner's six
// classes, so it climbs the escalation chain rather than pushing to the owner's phone; only
// operations touching password managers, keychain or system password prompts, secret fills, outward
// sends, money, or deletion stay with the owner.
//
//persona:layer library
package devicecontrol

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/protectedapps"
	"github.com/nwverse/persona/server/internal/proto"
)

// passwordSecretBundleIDs identifies password managers, Keychain Access, and macOS password/Touch ID authorization
// prompts that expose or collect owner credentials. Notification banners (UserNotificationCenter) are excluded here:
// operating them is already refused by protectedapps, while read-only computer_state stays non-owner execution.
var passwordSecretBundleIDs = map[string]bool{
	"com.apple.keychainaccess":              true,
	"com.apple.passwords":                   true,
	"com.1password.1password":               true,
	"com.agilebits.onepassword7":            true,
	"com.bitwarden.desktop":                 true,
	"com.lastpass.lastpass":                 true,
	"com.dashlane.dashlane":                 true,
	"org.keepassxc.keepassxc":               true,
	"in.sinew.enpass-desktop":               true,
	"com.apple.securityagent":               true,
	"com.apple.localauthentication.uiagent": true,
}

var passwordSecretAppNames = []string{
	"keychain access", "passwords", "1password", "bitwarden", "lastpass",
	"dashlane", "keepassxc", "enpass", "securityagent", "coreautha",
	// i18n-ignore: macOS localized app names matched against target app metadata
	"钥匙串访问", "密码",
}

// passwordScriptMarkers identify browser or computer scripts that reference secret hand-off tokens, password managers,
// or HTML/accessibility password input fields.
var passwordScriptMarkers = []string{
	"op://",
	"1password",
	"keychain",
	"bitwarden",
	"lastpass",
	"keepassxc",
	"dashlane",
	"enpass",
	`type="password"`,
	`type='password'`,
	"type=password",
	"current-password",
	"new-password",
	"one-time-code",
	"secure_text_field",
	"axsecuretextfield",
}

// passwordTypeAttrRe matches CSS attribute selectors, JS comparisons, and object/attribute assignments that specify
// type=password with optional whitespace or comparison/attribute-match operators.
var passwordTypeAttrRe = lazyre.New(`\btype\s*(?:===?|==|[~|^$*]?=|:)\s*['"]?password\b`)

// IsTool reports whether tool is one of Persona's built-in device-control approval tools.
func IsTool(tool string) bool {
	switch tool {
	case "computer_state", "computer_run", "browser_run", "browser_fetch_download", "iphone_do":
		return true
	default:
		return false
	}
}

// IsReadOnlyTool reports whether tool is a strictly read-only device inspection tool (computer_state).
func IsReadOnlyTool(tool string) bool {
	return tool == "computer_state"
}

// IsPasswordOrSecretApp reports whether bundleID or name identifies a password manager, Keychain Access, or a system
// password/Touch ID authorization prompt.
func IsPasswordOrSecretApp(bundleID, name string) bool {
	return isPasswordOrSecretToken(bundleID) || isPasswordOrSecretToken(name)
}

func isPasswordOrSecretToken(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return false
	}
	if passwordSecretBundleIDs[s] {
		return true
	}
	if after, ok := strings.CutPrefix(s, "name:"); ok {
		s = strings.TrimSpace(after)
		if s == "" {
			return false
		}
		if passwordSecretBundleIDs[s] {
			return true
		}
	}
	s = strings.TrimSpace(strings.TrimSuffix(s, ".app"))
	return slices.Contains(passwordSecretAppNames, s) || strings.HasPrefix(s, "1password ")
}

// ComputerDecisionClass returns the owner DecisionClass for a computer_state or computer_run call when it touches a
// password manager, Keychain Access, a system password prompt, or password/secret fields; empty string otherwise.
func ComputerDecisionClass(tool string, bundleIDs, appNames []string, args json.RawMessage) proto.DecisionClass {
	for i := 0; i < len(bundleIDs) || i < len(appNames); i++ {
		var id, name string
		if i < len(bundleIDs) {
			id = bundleIDs[i]
		}
		if i < len(appNames) {
			name = appNames[i]
		}
		if IsPasswordOrSecretApp(id, name) {
			return proto.DecisionInPerson
		}
	}
	if m := rawJSONObject(args); m != nil {
		app := rawStringField(m, "app")
		if app != "" && IsPasswordOrSecretApp(app, app) {
			return proto.DecisionInPerson
		}
		if tool == "computer_run" {
			if script := rawStringField(m, "script"); script != "" {
				apps, _ := protectedapps.ScriptApps(script)
				for _, a := range apps {
					if IsPasswordOrSecretApp(a, a) {
						return proto.DecisionInPerson
					}
				}
				if scriptTouchesPasswordOrSecret(script) {
					return proto.DecisionInPerson
				}
			}
			if steps := m["steps"]; len(steps) > 0 {
				apps, _ := protectedapps.StepsApps(app, steps)
				for _, a := range apps {
					if IsPasswordOrSecretApp(a, a) {
						return proto.DecisionInPerson
					}
				}
				if jsonTouchesPasswordOrSecret(steps) {
					return proto.DecisionInPerson
				}
			}
		}
	}
	return ""
}

// BrowserScriptDecisionClass returns DecisionInPerson when a browser_run script touches secret references, password
// managers, or password input fields; empty string otherwise.
func BrowserScriptDecisionClass(script string) proto.DecisionClass {
	if scriptTouchesPasswordOrSecret(script) {
		return proto.DecisionInPerson
	}
	return ""
}

// IPhoneApprovalDecisionClass maps structured iPhone approval metadata to its highest-priority owner DecisionClass.
// Ordinary confirm/unchecked steps outside password managers return "" so they route through the escalation chain.
func IPhoneApprovalDecisionClass(a *proto.IPhoneApproval) proto.DecisionClass {
	if a == nil {
		return ""
	}
	var class proto.DecisionClass
	if IsPasswordOrSecretApp(a.App.BundleID, a.App.Name) {
		class = proto.HigherDecisionClass(class, proto.DecisionInPerson)
	}
	if a.Target != nil && strings.EqualFold(strings.TrimSpace(a.Target.Role), "secure_text_field") {
		class = proto.HigherDecisionClass(class, proto.DecisionInPerson)
	}
	for _, need := range a.Needs {
		switch need {
		case "password":
			class = proto.HigherDecisionClass(class, proto.DecisionInPerson)
		case "delete":
			class = proto.HigherDecisionClass(class, proto.DecisionIrreversible)
		case "payment":
			class = proto.HigherDecisionClass(class, proto.DecisionMoney)
		case "send_message":
			class = proto.HigherDecisionClass(class, proto.DecisionOutward)
		}
	}
	return class
}

// OwnerDecisionClass derives the structural owner DecisionClass of device-control interaction ix, or "" when it is
// ordinary non-owner device execution.
func OwnerDecisionClass(ix proto.Interaction) proto.DecisionClass {
	if ix.DecisionClass.Valid() {
		return ix.DecisionClass
	}
	if ix.Secret || len(ix.Fields) > 0 || ix.Kind == proto.IxElicitation {
		return proto.DecisionInPerson
	}
	if ix.OutwardWrite {
		return proto.DecisionOutward
	}
	switch ix.ToolName {
	case "computer_state", "computer_run":
		return ComputerDecisionClass(ix.ToolName, nil, nil, ix.ToolInput)
	case "browser_run":
		if m := rawJSONObject(ix.ToolInput); m != nil {
			if script := rawStringField(m, "script"); script != "" {
				return BrowserScriptDecisionClass(script)
			}
		}
	case "iphone_do":
		if m := rawJSONObject(ix.ToolInput); m != nil {
			var a proto.IPhoneApproval
			if appObj := rawJSONObject(m["app"]); appObj != nil {
				a.App.BundleID = rawStringField(appObj, "bundle_id")
				a.App.Name = rawStringField(appObj, "name")
			}
			if targetObj := rawJSONObject(m["target"]); targetObj != nil {
				a.Target = &proto.IPhoneElementRef{
					Role: rawStringField(targetObj, "role"),
				}
			}
			a.Needs = rawStringSliceField(m, "needs")
			return IPhoneApprovalDecisionClass(&a)
		}
	}
	return ""
}

// EligibleForSupervisor reports whether ix is a non-owner device-control approval card that may be decided along the
// supervision escalation chain instead of being pushed to the owner's phone.
func EligibleForSupervisor(ix proto.Interaction) bool {
	return ix.Kind == proto.IxPermission &&
		IsTool(ix.ToolName) &&
		!ix.Secret && !ix.Private && len(ix.Fields) == 0 && ix.Elicitation == nil &&
		!ix.OutwardWrite && !ix.DecisionClass.Valid() && !ix.OwnerProposal && ix.ApprovalBatchID == "" &&
		!OwnerDecisionClass(ix).Valid()
}

// SupervisorAllowed accepts a fresh, explicit supervisor Allow resolution for an eligible non-owner device-control
// approval card. Expiry, cancellation, dismissal, late answers, remembered grants, and owner-six-class cards are
// always rejected.
func SupervisorAllowed(ix proto.Interaction, r proto.Resolution, now time.Time) bool {
	return EligibleForSupervisor(ix) &&
		now.Before(ix.ExpiresAt) &&
		r.AnsweredBy == proto.AnsweredByAssistant &&
		r.Allow != nil && *r.Allow &&
		!r.Cancel && !r.Dismiss && !r.Late && !r.Remembered
}

// SupervisorDenied reports whether r is a fresh explicit denial by a supervisor on the escalation chain.
func SupervisorDenied(r proto.Resolution) bool {
	return r.AnsweredBy == proto.AnsweredByAssistant &&
		r.Allow != nil && !*r.Allow &&
		!r.Cancel && !r.Dismiss && !r.Late
}

// OwnerRefusalRequired returns the reason why device-control interaction ix must be allowed only by the owner, or ""
// when a supervisor on the escalation chain may allow it. For read-only computer_state, generic risk-word heuristics
// on UI query arguments do not override the structural password/secret boundary; mutating device-control tools keep
// both structural checks and userApprovalReason.
func OwnerRefusalRequired(ix proto.Interaction, userApprovalReason string) string {
	if !IsTool(ix.ToolName) {
		return userApprovalReason
	}
	if class := OwnerDecisionClass(ix); class.Valid() {
		return "requires the owner's own confirmation (" + string(class) + ")"
	}
	if ix.OwnerProposal || ix.ApprovalBatchID != "" {
		return "is an owner action"
	}
	if IsReadOnlyTool(ix.ToolName) {
		return ""
	}
	return userApprovalReason
}

func scriptTouchesPasswordOrSecret(s string) bool {
	lower := strings.ToLower(s)
	for _, marker := range passwordScriptMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return passwordTypeAttrRe.MatchString(lower)
}

func jsonTouchesPasswordOrSecret(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return scriptTouchesPasswordOrSecret(string(raw))
	}
	return anyTouchesPasswordOrSecret(v)
}

func anyTouchesPasswordOrSecret(v any) bool {
	switch x := v.(type) {
	case string:
		return scriptTouchesPasswordOrSecret(x)
	case []any:
		for _, elem := range x {
			if anyTouchesPasswordOrSecret(elem) {
				return true
			}
		}
	case map[string]any:
		for k, val := range x {
			if scriptTouchesPasswordOrSecret(k) || anyTouchesPasswordOrSecret(val) {
				return true
			}
		}
	}
	return false
}

func rawJSONObject(raw json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

func rawStringField(m map[string]json.RawMessage, key string) string {
	var s string
	if raw, ok := m[key]; ok && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func rawStringSliceField(m map[string]json.RawMessage, key string) []string {
	raw, ok := m[key]
	if !ok {
		return nil
	}
	var elems []json.RawMessage
	if json.Unmarshal(raw, &elems) != nil {
		return nil
	}
	out := make([]string, 0, len(elems))
	for _, elem := range elems {
		var s string
		if json.Unmarshal(elem, &s) == nil {
			out = append(out, s)
		}
	}
	return out
}
