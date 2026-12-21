package parkwatch

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// Admission is the evidence half of a supervisor's park gate (#29639): someone outside takes the next step
// (next_actor external) and the park names an observable object (ExternalObject). A linked owner card that the owner
// has and nobody has answered yet (#29829, ownerHasCard) is the wait itself and needs neither; the caller verifies it.
func Admission(nextActor string, externalObject, ownerHasCard bool) error {
	switch {
	case ownerHasCard:
		return nil
	case !strings.EqualFold(nextActor, "external"):
		return errors.New("parked is refused: evidence.next_actor must be external; use needs_user for owner action or rework for internal work")
	case !externalObject:
		return errors.New("parked is refused: no observable external object; name a source URL, sent contact, PR/deploy/event binding or runnable watch, not only a target label and clock")
	}
	return nil
}

// ExternalObject reports whether a structurally validated park names something observable beyond its own target and
// clock. Other kinds have their required contact/URL/watch checked by the root's evidence validator.
func ExternalObject(kind, sourceURL string, otherBinding bool) bool {
	if kind != "date" {
		switch kind {
		case "external_event", "person_reply", "merge_review", "watch":
			return true
		default:
			return false
		}
	}
	return strings.TrimSpace(sourceURL) != "" || otherBinding
}

// StallBoundMax is the largest accepted per-watch stall bound (30 days), matching the park until ceiling.
const StallBoundMax = 30 * 24 * 60 * 60

// ValidateStallTiming checks the optional max_wait_s / stall_after_s bounds. Zero means "use the
// setting default" and -1 disables that detector for this watch; positive values are seconds.
func ValidateStallTiming(maxWaitS, stallAfterS int) error {
	for name, v := range map[string]int{"max_wait_s": maxWaitS, "stall_after_s": stallAfterS} {
		if v == 0 || v == -1 {
			continue
		}
		if v < 60 || v > StallBoundMax {
			return fmt.Errorf("watch %s must be -1 (off), 0 (default), or between 60 and %d seconds", name, StallBoundMax)
		}
	}
	return nil
}

// Validate applies wire limits and trigger semantics to a stored watch condition. Stored matches stay literal:
// rejecting or migrating them during polling would change existing parks. New admission uses ValidateNewMatch.
// It returns the risk and normalized timing values even when a later check fails, so the caller can retain a
// bounded retry interval.
func Validate(machine, command, trigger, match string, matchAny []string, matchRegex string, exitCode, interval, timeout int) (risk string, normalizedInterval, normalizedTimeout int, err error) {
	return validate(machine, command, trigger, match, matchAny, matchRegex, exitCode, interval, timeout, false)
}

// ValidateNewMatch catches the common mistake of supplying alternatives in a literal match. Other punctuation
// is accepted literally; expressions and literal alternatives have their own explicit triggers.
func ValidateNewMatch(machine, command, trigger, match string, matchAny []string, matchRegex string, exitCode, interval, timeout int) (risk string, normalizedInterval, normalizedTimeout int, err error) {
	return validate(machine, command, trigger, match, matchAny, matchRegex, exitCode, interval, timeout, true)
}

func validate(machine, command, trigger, match string, matchAny []string, matchRegex string, exitCode, interval, timeout int, strictMatch bool) (risk string, normalizedInterval, normalizedTimeout int, err error) {
	if interval == 0 {
		interval = 300
	}
	if timeout == 0 {
		timeout = 30
	}
	normalizedInterval, normalizedTimeout = interval, timeout
	if strings.TrimSpace(machine) == "" || strings.TrimSpace(command) == "" || len(command) > 4096 || strings.ContainsRune(command, 0) {
		return "", interval, timeout, errors.New("watch requires a computer and a command of at most 4096 bytes")
	}
	if interval < 60 || interval > 30*24*60*60 || timeout < 1 || timeout > 120 {
		return "", interval, timeout, errors.New("watch interval must be at least 60 seconds and timeout between 1 and 120 seconds")
	}
	if _, err := proto.ValidateWatchPatterns(match, matchAny, matchRegex); err != nil {
		return "", interval, timeout, err
	}
	if (len(matchAny) != 0 && trigger != "match_any") || (matchRegex != "" && trigger != "match_regex") {
		return "", interval, timeout, errors.New("watch pattern must match its trigger")
	}
	switch trigger {
	case "exit_code":
		if exitCode < 0 || exitCode > 1 {
			return "", interval, timeout, errors.New("watch exit_code must be 0 or 1; other statuses are execution failures")
		}
	case "changed":
	case "match":
		if match == "" || len(match) > 2048 {
			return "", interval, timeout, errors.New("watch match requires a literal of at most 2048 bytes")
		}
		if strictMatch && strings.Contains(match, "|") {
			return "", interval, timeout, fmt.Errorf("watch match %q is a literal substring, not a regex; use match_any for literal alternatives or match_regex for RE2 syntax", match)
		}
	case "match_any":
		if len(matchAny) == 0 || match != "" {
			return "", interval, timeout, errors.New("watch match_any requires a nonempty list of literals")
		}
	case "match_regex":
		if matchRegex == "" || match != "" {
			return "", interval, timeout, errors.New("watch match_regex requires a nonempty RE2 pattern")
		}
	default:
		return "", interval, timeout, errors.New("watch trigger must be exit_code, changed, match, match_any or match_regex")
	}
	var reason string
	risk, reason = ClassifyCommand(command)
	if risk == "forbidden" {
		return risk, interval, timeout, errors.New("watch command refused: forbidden: " + reason)
	}
	return risk, interval, timeout, nil
}
