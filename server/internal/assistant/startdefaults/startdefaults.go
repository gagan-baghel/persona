package startdefaults

import (
	"bytes"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/agentprompt"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/proto"
)

// Policy bounds and shared wire constants.
const (
	MaxRules          = 16
	MaxPresets        = 16
	MaxDirections     = 16
	MaxProjects       = 16
	MaxMatcherIDBytes = 128
	MaxWeight         = 1000
	MaxPriority       = 1000
	MaxExpiry         = time.Hour
	// BodyLimit bounds a policy write and a preview. Reads answer both the current and the legacy field
	// names, so a round-tripped body can hold every rule, matcher and candidate twice: the worst case (16 rules x
	// (16 candidates of 64 HTML-escaped runes + 16 directions + 16 projects of 128 UTF-8 bytes each)) stays comfortably
	// under 384 KiB, while a single-name body of the same policy is roughly half that.
	BodyLimit = 384 << 10

	GoalFromDoneWhen = "done_when"
	GoalOff          = "off"

	AgyModeIgnoredInvalid      = "invalid_agy_mode"
	AgyModeIgnoredNonAgy       = "non_agy_agent"
	AgyModeIgnoredOriginInbox  = "origin_inbox_forbidden"
	AgyModeIgnoredGuestSession = "guest_session_forbidden"
	AgyModeIgnoredReadonly     = "teamwork_readonly_forbidden"
	AgyModeIgnoredLightweight  = "teamwork_lightweight_forbidden"
)

// DistinctStrings returns values with duplicates dropped, keeping first-seen order.
func DistinctStrings(in []string) []string {
	if len(in) == 0 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// RawJSONNull distinguishes an explicit JSON null from every non-null value before decoded equality is considered.
func RawJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// StrictJSON decodes data into out refusing unknown fields, for custom unmarshalers where an outer
// decoder's DisallowUnknownFields stops at the UnmarshalJSON boundary.
func StrictJSON(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

// ValidMatcherID accepts bounded ASCII or Unicode direction IDs and KB project slugs while rejecting
// empty strings, whitespace, control characters, path separators and HTML-escaped bytes.
func ValidMatcherID(s string) bool {
	if len(s) == 0 || len(s) > MaxMatcherIDBytes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsNumber(r) || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}

// ValidateMatcherIDs validates a slice of direction or project matcher identifiers without touching any store.
func ValidateMatcherIDs(field string, values []string, maxItems int) error {
	if len(values) > maxItems {
		return fmt.Errorf("%s has %d entries; at most %d", field, len(values), maxItems)
	}
	seen := make(map[string]bool, len(values))
	for j, v := range values {
		if !ValidMatcherID(v) {
			return fmt.Errorf("%s[%d] must be 1 to %d valid identifier characters", field, j, MaxMatcherIDBytes)
		}
		if seen[v] {
			return fmt.Errorf("%s has duplicate entry %q", field, v)
		}
		seen[v] = true
	}
	return nil
}

// ValidateRuleFields validates a single policy rule's matchers and top-level then fields.
func ValidateRuleFields(
	at string,
	hasThen bool,
	supervisor, allowedSupervisors []string,
	role string,
	allowedRoles []string,
	directions, projects []string,
	effort, agyMode, goal string,
	presetCount int,
) error {
	if !hasThen {
		return fmt.Errorf("%s.then must name at least one of candidates, effort, ultracode, agy_mode, goal or plan_first", at)
	}
	if len(supervisor) > len(allowedSupervisors) {
		return fmt.Errorf("%s.applies_when.supervisor has %d entries; at most the %d distinct classes", at, len(supervisor), len(allowedSupervisors))
	}
	for _, c := range supervisor {
		if !slices.Contains(allowedSupervisors, c) {
			return fmt.Errorf("%s.applies_when.supervisor has %q; allowed: %v", at, c, allowedSupervisors)
		}
	}
	if role != "" && !slices.Contains(allowedRoles, role) {
		return fmt.Errorf("%s.applies_when.role must be one of %v", at, allowedRoles)
	}
	if err := ValidateMatcherIDs(at+".applies_when.directions", directions, MaxDirections); err != nil {
		return err
	}
	if err := ValidateMatcherIDs(at+".applies_when.projects", projects, MaxProjects); err != nil {
		return err
	}
	if effort != "" && !slices.Contains(proto.EffortLevels, effort) {
		return fmt.Errorf("%s.then.effort must be one of %v", at, proto.EffortLevels)
	}
	if agyMode != "" && !agentprompt.ValidAgyMode(agyMode) {
		return fmt.Errorf("%s.then.agy_mode must be one of %v", at, agentprompt.AgyModes)
	}
	if goal != "" && goal != GoalFromDoneWhen && goal != GoalOff {
		return fmt.Errorf("%s.then.goal must be %q or %q", at, GoalFromDoneWhen, GoalOff)
	}
	if presetCount > MaxPresets {
		return fmt.Errorf("%s.then.candidates has %d entries; at most %d", at, presetCount, MaxPresets)
	}
	return nil
}

// ValidatePreset validates one candidate entry inside a policy rule.
func ValidatePreset(at string, index int, name string, weight, priority int) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(name)); n == 0 || n > 64 || strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("%s.then.candidates[%d].name must be 1 to 64 characters", at, index)
	}
	if weight < 0 || weight > MaxWeight {
		return fmt.Errorf("%s.then.candidates[%d].weight must be 0 to %d", at, index, MaxWeight)
	}
	if priority < 0 || priority > MaxPriority {
		return fmt.Errorf("%s.then.candidates[%d].priority must be 0 to %d", at, index, MaxPriority)
	}
	return nil
}

// ValidateExpiry validates a policy's optional expiration timestamp against owner vs extension rules.
func ValidateExpiry(expiresAt *time.Time, allowNoExpiry bool, now time.Time) error {
	if expiresAt == nil {
		if !allowNoExpiry {
			return errors.New("start_defaults.expires_at is required on this route")
		}
		return nil
	}
	if !expiresAt.After(now) {
		return errors.New("start_defaults.expires_at must be in the future")
	}
	if !allowNoExpiry {
		if limit := now.Add(MaxExpiry); expiresAt.After(limit) {
			return fmt.Errorf("start_defaults.expires_at must be at most %s ahead", MaxExpiry)
		}
	}
	return nil
}

// Matches reports whether a rule's matchers all fit a task's immutable facts; empty matchers match anything.
func Matches(
	ruleSupervisor []string,
	ruleRole string,
	ruleReadonly *bool,
	ruleDirections, ruleProjects []string,
	factSupervisor, factRole string,
	factReadonly bool,
	factDirection, factProject string,
) bool {
	if len(ruleSupervisor) > 0 && !slices.Contains(ruleSupervisor, factSupervisor) {
		return false
	}
	if ruleRole != "" && ruleRole != factRole {
		return false
	}
	if ruleReadonly != nil && *ruleReadonly != factReadonly {
		return false
	}
	if len(ruleDirections) > 0 && !slices.Contains(ruleDirections, factDirection) {
		return false
	}
	if len(ruleProjects) > 0 && !slices.Contains(ruleProjects, factProject) {
		return false
	}
	return true
}

// ResolveDirectionAndProject resolves the authoritative direction ID and project slug for a task,
// never inferring either from free-text titles or working directories. Direction comes from active
// supervision (respecting transfers away from a direction and ended directions); project prefers
// explicit taskProject, then any explicit todo project along todoIDs, then the resolved direction's
// bound project.
func ResolveDirectionAndProject(
	taskProject string,
	todoIDs []string,
	lookupTodo func(id string) (todoProject, supervisor, todoDirectionID string, ok bool),
	directionForTodo func(id string) (dirID, boundProject string, ok bool),
	agentSupervised func(id string) bool,
	isLeader func(id string) bool,
	directionState func(id string) (exists, ended bool, boundProject string),
	fallbackDirection func() string,
) (dirID, project string) {
	project = strings.TrimSpace(taskProject)
	dirBoundProject := ""
	hasExplicitSupervisor := false

	for _, todoID := range todoIDs {
		if todoID == "" {
			continue
		}
		todoProject, supervisor, todoDirectionID, ok := lookupTodo(todoID)
		if !ok {
			continue
		}
		if project == "" && strings.TrimSpace(todoProject) != "" {
			project = strings.TrimSpace(todoProject)
		}
		if dirID != "" {
			continue
		}
		if lead := strings.TrimSpace(supervisor); lead != "" {
			hasExplicitSupervisor = true
			if id, bound, found := directionForTodo(todoID); found {
				dirID, dirBoundProject = id, bound
			} else if !agentSupervised(todoID) && isLeader(lead) {
				if exists, _, _ := directionState(lead); !exists {
					dirID = lead
				}
			}
			continue
		}
		if dID := strings.TrimSpace(todoDirectionID); dID != "" && isLeader(dID) {
			if exists, ended, bound := directionState(dID); !exists || !ended {
				dirID, dirBoundProject = dID, bound
			}
		}
	}

	if dirID == "" && !hasExplicitSupervisor {
		if cand := strings.TrimSpace(fallbackDirection()); cand != "" && isLeader(cand) {
			if exists, ended, bound := directionState(cand); !exists || !ended {
				dirID, dirBoundProject = cand, bound
			}
		}
	}

	if project == "" && dirBoundProject != "" {
		project = strings.TrimSpace(dirBoundProject)
	}
	return dirID, project
}

// ResolveAgyMode returns the effective agy_mode from a matched start-defaults rule for the resolved
// agent and task facts, or ("", reason) when blocked by engine isolation or fail-closed safety guardrails.
func ResolveAgyMode(mode string, guest bool, origin, originInbox, agent string, readonly bool, permission, workMode, workload string) (effective, ignoredReason string) {
	if mode == "" {
		return "", ""
	}
	if !agentprompt.ValidAgyMode(mode) {
		return "", AgyModeIgnoredInvalid
	}
	if guest {
		return "", AgyModeIgnoredGuestSession
	}
	if origin == originInbox {
		return "", AgyModeIgnoredOriginInbox
	}
	if agent != agentprompt.Antigravity {
		return "", AgyModeIgnoredNonAgy
	}
	if mode == agentprompt.AgyModeTeamwork {
		if readonly || strings.TrimSpace(permission) == "plan" || strings.TrimSpace(workMode) == "research" {
			return "", AgyModeIgnoredReadonly
		}
		if strings.EqualFold(strings.TrimSpace(workload), "light") {
			return "", AgyModeIgnoredLightweight
		}
	}
	return mode, ""
}

// GoalSource says whether a task start takes a goal from its done_when, and whether that goal is the
// built-in Codex default rather than a policy rule's.
func GoalSource(ruleGoal string, ruled bool, agent string, resume bool, doneWhen int) (goal, byDefault bool) {
	if resume || doneWhen == 0 || agent != "claude" && agent != "codex" {
		return false, false
	}
	rule := ""
	if ruled {
		rule = ruleGoal
	}
	switch {
	case rule == GoalFromDoneWhen:
		return true, false
	case rule == GoalOff:
		return false, false
	case agent == "codex":
		return true, true
	}
	return false, false
}

// DefaultGoalRefusedSource reports whether an agent launcher source is known to refuse /goal starts.
func DefaultGoalRefusedSource(agentSource string) bool {
	switch source := compat.Source(agentSource); {
	case source == "codex_app", source == "claude_desktop", proto.RuntimeEngine(source):
		return true
	}
	return false
}

// RollWeight rolls a uniform integer in [0, n) from a trusted entropy source, panicking on entropy failure.
func RollWeight(entropy io.Reader, n int) int {
	v, err := crand.Int(entropy, big.NewInt(int64(n)))
	if err != nil {
		panic(fmt.Sprintf("assistant: cannot roll a start preset's weight: %v", err))
	}
	return int(v.Int64())
}

// TopPriorityIndices returns the indices in priorities that share the maximum priority value.
func TopPriorityIndices(priorities []int) []int {
	if len(priorities) == 0 {
		return nil
	}
	top := priorities[0]
	for _, p := range priorities[1:] {
		top = max(top, p)
	}
	out := make([]int, 0, len(priorities))
	for i, p := range priorities {
		if p == top {
			out = append(out, i)
		}
	}
	return out
}

// PickWeightedIndex selects one index from the highest-priority group: the first when all weights in
// the group are equal, otherwise a weighted roll via roll. Returns -1 when priorities is empty.
func PickWeightedIndex(roll func(int) int, priorities, weights []int) int {
	group := TopPriorityIndices(priorities)
	if len(group) == 0 {
		return -1
	}
	firstWeight := weights[group[0]]
	if len(group) > 1 && slices.ContainsFunc(group, func(idx int) bool { return weights[idx] != firstWeight }) {
		total := 0
		for _, idx := range group {
			total += weights[idx]
		}
		left := roll(total)
		for _, idx := range group {
			if left < weights[idx] {
				return idx
			}
			left -= weights[idx]
		}
		return group[len(group)-1]
	}
	return group[0]
}
