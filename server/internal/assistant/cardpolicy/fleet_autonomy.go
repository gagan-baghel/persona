package cardpolicy

import (
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// InternalFleetAutonomyKey is the manager.json-only administrator switch enabling audited cardless execution
	// for strictly internal, reversible operations across the owner's confirmed paired computers.
	InternalFleetAutonomyKey = "assistant.internal_fleet_autonomy"

	// FleetAutonomyPlanReason explains a verified, audited internal dispatch.
	FleetAutonomyPlanReason = "audited internal dispatch"

	// FleetAutonomyMinScheduleMinutes is the minimum recurring cadence (in minutes) eligible for cardless internal
	// schedules without an explicit until bound.
	FleetAutonomyMinScheduleMinutes = 15
)

// FleetCallerInput captures the server-verified caller context for assistant.internal_fleet_autonomy.
// Every ambiguity fails closed.
type FleetCallerInput struct {
	enabled         bool
	machineID       string
	sessionID       string
	machineTrustErr error
	unattended      bool
	guest           bool
	inbox           bool
	aside           bool
	meeting         bool
	space           string
}

// NewFleetCallerInput constructs a fail-closed FleetCallerInput from server-verified caller state.
func NewFleetCallerInput(enabled bool, machineID, sessionID string, machineTrustErr error, unattended, guest, inbox, aside, meeting bool, space string) FleetCallerInput {
	return FleetCallerInput{
		enabled: enabled, machineID: machineID, sessionID: sessionID, machineTrustErr: machineTrustErr,
		unattended: unattended, guest: guest, inbox: inbox, aside: aside, meeting: meeting, space: space,
	}
}

// FleetCallerEligible reports whether an interactive owner-domain call may use assistant.internal_fleet_autonomy.
// Unattended, guest, inbox, side-chat, meeting, space, and unconfirmed-machine calls always fail closed.
func FleetCallerEligible(in FleetCallerInput) bool {
	if !in.enabled || strings.TrimSpace(in.machineID) == "" || strings.TrimSpace(in.sessionID) == "" {
		return false
	}
	if in.machineTrustErr != nil || in.unattended || in.guest || in.inbox || in.aside || in.meeting {
		return false
	}
	return strings.TrimSpace(in.space) == ""
}

var (
	// fleetBlockedRoots are top-level POSIX system roots never eligible for automatic task_plan dispatch.
	fleetBlockedRoots = []string{
		"/etc", "/proc", "/sys", "/dev", "/root", "/boot",
		"/usr", "/bin", "/sbin", "/lib", "/lib64", "/System", "/Library",
	}
	// fleetBlockedHomeDirs are credential and configuration directories under a user's home directory.
	fleetBlockedHomeDirs = []string{
		".ssh", ".persona", ".lark-cli", ".config", ".gnupg", ".aws", ".kube",
	}
	// fleetBlockedAnywhereSegments are credential directories refused anywhere in a target path.
	fleetBlockedAnywhereSegments = []string{
		".ssh", ".persona", ".lark-cli",
	}
)

// ValidFleetTaskDir reports whether dir is a safe working directory for confirmed-fleet task_plan auto-start.
// It rejects relative paths, filesystem roots, system directories, and credential/config directories
// (~/.ssh, ~/.persona, ~/.lark-cli, ~/.config, ~/.gnupg, ~/.aws, ~/.kube).
func ValidFleetTaskDir(dir, home, homeReal string) bool {
	raw := strings.TrimSpace(dir)
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return false
	}
	if isRawTildeSensitive(raw) {
		return false
	}
	expanded := proto.ExpandHome(raw, home)
	if isWindowsAbsPath(expanded) {
		return validWindowsFleetTaskDir(expanded, home, homeReal)
	}
	if !strings.HasPrefix(expanded, "/") || strings.Contains(expanded, "\\") {
		return false
	}
	cleaned := path.Clean(expanded)
	if cleaned == "/" || cleaned == "." || cleaned == "" {
		return false
	}
	for _, root := range fleetBlockedRoots {
		if pathUnderPOSIX(cleaned, root) {
			return false
		}
	}
	for _, seg := range strings.Split(strings.TrimPrefix(cleaned, "/"), "/") {
		for _, blocked := range fleetBlockedAnywhereSegments {
			if seg == blocked {
				return false
			}
		}
	}
	for _, h := range []string{home, homeReal} {
		h = strings.TrimSpace(h)
		if h == "" || !strings.HasPrefix(h, "/") {
			continue
		}
		h = path.Clean(h)
		for _, sub := range fleetBlockedHomeDirs {
			if pathUnderPOSIX(cleaned, path.Join(h, sub)) {
				return false
			}
		}
	}
	// Even when the machine has not reported its home yet, block standard /home/<user>/.<cred> and /Users/<user>/.<cred>.
	parts := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	if len(parts) >= 3 && (parts[0] == "home" || parts[0] == "Users") {
		for _, sub := range fleetBlockedHomeDirs {
			if parts[2] == sub {
				return false
			}
		}
	}
	return true
}

func isRawTildeSensitive(raw string) bool {
	norm := strings.ReplaceAll(raw, "\\", "/")
	rest, ok := strings.CutPrefix(norm, "~/")
	if !ok {
		return norm == "~"
	}
	cleaned := path.Clean(rest)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return true
	}
	first := strings.SplitN(cleaned, "/", 2)[0]
	for _, sub := range fleetBlockedHomeDirs {
		if strings.EqualFold(first, sub) {
			return true
		}
	}
	return false
}

func pathUnderPOSIX(target, prefix string) bool {
	return target == prefix || strings.HasPrefix(target, prefix+"/")
}

func isWindowsAbsPath(p string) bool {
	if len(p) < 3 {
		return false
	}
	c := p[0]
	return ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func validWindowsFleetTaskDir(expanded, home, homeReal string) bool {
	norm := strings.ReplaceAll(expanded, "\\", "/")
	drive := strings.ToUpper(norm[:2])
	rest := path.Clean("/" + norm[2:])
	if rest == "/" || rest == "." {
		return false
	}
	lowerRest := strings.ToLower(rest)
	for _, sys := range []string{"/windows", "/programdata"} {
		if pathUnderPOSIX(lowerRest, sys) {
			return false
		}
	}
	parts := strings.Split(strings.TrimPrefix(lowerRest, "/"), "/")
	for _, seg := range parts {
		for _, blocked := range fleetBlockedAnywhereSegments {
			if seg == blocked {
				return false
			}
		}
	}
	for _, h := range []string{home, homeReal} {
		h = strings.TrimSpace(h)
		if !isWindowsAbsPath(h) {
			continue
		}
		hNorm := strings.ReplaceAll(h, "\\", "/")
		if !strings.EqualFold(hNorm[:2], drive) {
			continue
		}
		hRest := strings.ToLower(path.Clean("/" + hNorm[2:]))
		for _, sub := range fleetBlockedHomeDirs {
			if pathUnderPOSIX(lowerRest, path.Join(hRest, sub)) {
				return false
			}
		}
	}
	if len(parts) >= 3 && parts[0] == "users" {
		for _, sub := range fleetBlockedHomeDirs {
			if parts[2] == sub {
				return false
			}
		}
	}
	return true
}

// InternalScheduleInput captures the deterministic guard inputs for cardless internal recurring schedules.
type InternalScheduleInput struct {
	callerOK               bool
	targetMachineConfirmed bool
	hasNewOrModifiedRunIf  bool
	hasPromptSelections    bool
	callerSpace            string
	taskSpace              string
	prevSpace              string
	push                   string // "asked" is required; ""/"every"/"always" are rejected
	inbox                  string // "" or "off" is required; "always"/"every"/"worthy" are rejected
	usesAPIProvider        bool
	repeat                 string // "daily", "interval", "cron"
	everyMinutes           int
	cronMinGapMinutes      int
	hasUntil               bool
}

// NewInternalScheduleInput constructs an InternalScheduleInput for InternalScheduleEligible.
func NewInternalScheduleInput(
	callerOK, targetMachineConfirmed, hasNewOrModifiedRunIf, hasPromptSelections bool,
	callerSpace, taskSpace, prevSpace, push, inbox string,
	usesAPIProvider bool, repeat string, everyMinutes, cronMinGapMinutes int, hasUntil bool,
) InternalScheduleInput {
	return InternalScheduleInput{
		callerOK: callerOK, targetMachineConfirmed: targetMachineConfirmed,
		hasNewOrModifiedRunIf: hasNewOrModifiedRunIf, hasPromptSelections: hasPromptSelections,
		callerSpace: callerSpace, taskSpace: taskSpace, prevSpace: prevSpace,
		push: push, inbox: inbox, usesAPIProvider: usesAPIProvider,
		repeat: repeat, everyMinutes: everyMinutes, cronMinGapMinutes: cronMinGapMinutes, hasUntil: hasUntil,
	}
}

// InternalScheduleEligible reports whether a recurring schedule creation or edit is strictly internal and safe
// for audited execution by a verified internal caller.
func InternalScheduleEligible(in InternalScheduleInput) bool {
	if !in.callerOK || !in.targetMachineConfirmed {
		return false
	}
	if in.hasNewOrModifiedRunIf || in.hasPromptSelections || in.usesAPIProvider {
		return false
	}
	if strings.TrimSpace(in.callerSpace) != "" || strings.TrimSpace(in.taskSpace) != "" || strings.TrimSpace(in.prevSpace) != "" {
		return false
	}
	if strings.TrimSpace(in.push) != "asked" {
		return false
	}
	switch strings.TrimSpace(in.inbox) {
	case "", "off":
	default:
		return false
	}
	switch in.repeat {
	case "daily":
		return true
	case "interval":
		return in.everyMinutes >= FleetAutonomyMinScheduleMinutes || in.hasUntil
	case "cron":
		return in.cronMinGapMinutes >= FleetAutonomyMinScheduleMinutes || in.hasUntil
	default:
		return false
	}
}

// InternalWatchEligible reports whether creating or resuming a read-only external watch rule is eligible for
// audited cardless execution under assistant.internal_fleet_autonomy.
func InternalWatchEligible(callerOK bool, callerSpace, watchSpace, onMatch string) bool {
	if !callerOK || strings.TrimSpace(callerSpace) != "" || strings.TrimSpace(watchSpace) != "" {
		return false
	}
	return onMatch == "notify" || onMatch == "wake"
}

// ConfirmedFleetMachine reports whether machine is one of the owner's confirmed paired computers: trusted, and either
// a registered device or listed in the hub's machine set.
func ConfirmedFleetMachine(machine string, trusted, hasDevice bool, machines []string) bool {
	machine = strings.TrimSpace(machine)
	if machine == "" || !trusted {
		return false
	}
	return hasDevice || slices.Contains(machines, machine)
}

// TaintedFallback identifies a server-recorded downgrade for the decision ledger only.
func TaintedFallback(input json.RawMessage) bool {
	var meta struct {
		Fallback bool `json:"tier1_fallback_tainted"`
	}
	return json.Unmarshal(input, &meta) == nil && meta.Fallback
}
