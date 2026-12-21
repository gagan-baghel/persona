// Package supervisepure recognizes recommendations and progress in supervisor inputs.
//
//persona:layer library
package supervisepure

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Recognize explicit recommendation labels. Prose is advisory evidence and never blocks acceptance.
var nextStepLine = lazyre.New(`(?i)^(?:suggested next steps?|recommended next steps?|next steps?|recommendations?|next|建议(?:的)?下一步|下一步(?:建议)?|建议|次のステップ|提案)(?:[[:space:]]*[:：][[:space:]]*(.*))?$`) // i18n-ignore: labels found in agent reports
var recommendationLine = lazyre.New(`(?i)(?:^|[。！？][[:space:]]*|[.!?][[:space:]]+)(?:I recommend[[:space:]]+|建议[[:space:]]*)([^。！？]+)`)                                                             // i18n-ignore: recommendation wording in agent reports
var recommendationBullet = lazyre.New(`^(?:[-*]|[0-9]+[.)])[[:space:]]+(.+)$`)

func ReviewRecommendations(texts []string) []string {
	var actions []string
	for _, text := range texts {
		inSection := false
		for _, raw := range strings.Split(text, "\n") {
			line := strings.TrimSpace(raw)
			bullet := recommendationBullet.FindStringSubmatch(line)
			if len(bullet) != 0 {
				line = bullet[1]
			}
			line = strings.TrimLeft(strings.ReplaceAll(line, "**", ""), "# ")
			action := ""
			label, prose := nextStepLine.FindStringSubmatch(line), recommendationLine.FindStringSubmatch(line)
			switch {
			case len(label) != 0:
				action = label[1]
				inSection = strings.TrimSpace(action) == ""
			case len(prose) != 0:
				action = prose[1]
			case line == "":
				continue
			case inSection && len(bullet) != 0:
				action = line
			default:
				inSection = false
			}
			action = strings.Trim(action, " \t*。.") // i18n-ignore: punctuation in source recommendations
			if action != "" && !slices.Contains(actions, action) {
				actions = append(actions, action)
			}
		}
	}
	return actions
}

// MissingNextStepAdvisory returns the follow-up advisory for any suggested next step not explicitly
// declined in note/reason and not already covered by an open linked follow-up to-do text.
func MissingNextStepAdvisory(recommendations []string, note, reason string, openFollowUpTexts []string) string {
	if len(recommendations) == 0 {
		return ""
	}
	dispositions := strings.Split(strings.ToLower(note+"\n"+reason), "\n")
	var missing []string
	for _, recommendation := range recommendations {
		action := strings.ToLower(textfmt.OneLine(recommendation))
		if slices.ContainsFunc(dispositions, func(line string) bool {
			line = strings.TrimLeft(strings.TrimSpace(line), "-* ")
			return (strings.HasPrefix(line, "no follow-up:") || strings.HasPrefix(line, "不做：") || strings.HasPrefix(line, "不做:")) && strings.Contains(textfmt.OneLine(line), action) // i18n-ignore: explicit supervisor dispositions
		}) {
			continue
		}
		if !slices.ContainsFunc(openFollowUpTexts, func(covered string) bool {
			return strings.Contains(strings.ToLower(textfmt.OneLine(covered)), action)
		}) {
			missing = append(missing, textfmt.Clip(recommendation, 160))
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return " Follow-up needed for suggested next steps: " + textfmt.Clip(strings.Join(missing, "; "), 600) +
		". Link each open to-do via part_of or after and record deferred_scope with follow_up_todo_id, or explicitly record No follow-up: <action>."
}

// ValidateReviewDeadline validates a parsed task_review deadline against decision and reversibility rules.
func ValidateReviewDeadline(deadline time.Time, parseErr error, decided bool, reversible *bool, neverDefault, hasFollowUp bool, whyOwner string) error {
	switch {
	case parseErr != nil:
		return parseErr
	case deadline.IsZero():
		return nil
	case !decided:
		return fmt.Errorf("deadline applies to needs_user only")
	case reversible == nil:
		return fmt.Errorf("deadline: say whether the recommendation can be undone (reversible); deleting, sending to other people, spending money and production changes cannot")
	case *reversible && neverDefault:
		return fmt.Errorf("deadline: a decision whose why_owner is %s is never taken by default: reversible must be false (the user is only reminded at the deadline)", whyOwner)
	case *reversible && hasFollowUp:
		return fmt.Errorf("deadline: a decision option with follow_up_message is never taken by default: reversible must be false")
	default:
		return nil
	}
}

// ValidateReviewPreDecision checks verdict-scoped task_review arguments before decision parsing.
func ValidateReviewPreDecision(verdict, outcome, coveredBy string, coverEnabled, hasNote, reworkHasUnmet bool) error {
	if coverEnabled && coveredBy != "" && verdict != "accepted" && verdict != "parked" {
		return fmt.Errorf("covered_by_todo_id applies to accepted or parked only")
	}
	switch outcome {
	case "", "done", "cannot":
	default:
		return fmt.Errorf("outcome must be done or cannot")
	}
	if verdict == "rework" && !hasNote && !reworkHasUnmet {
		return fmt.Errorf("rework: say what is missing (a check that is not met, or note)")
	}
	return nil
}

// ValidateReviewPostDecision checks decision- and park-only fields after decision parsing.
func ValidateReviewPostDecision(verdict string, decided, hasVisual, canWait, hasRecheckURL, hasParkFields bool) error {
	if hasVisual && !decided {
		return fmt.Errorf("visual_evidence applies to needs_user only")
	}
	if canWait && !decided {
		return fmt.Errorf("can_wait applies to needs_user only")
	}
	if verdict != "parked" {
		if hasRecheckURL {
			return fmt.Errorf("recheck_url_if_approval_required applies to parked only")
		}
		if hasParkFields {
			return fmt.Errorf("until, waiting_on and evidence apply to parked only")
		}
	}
	return nil
}

// NeedsUserReviewReply formats the tool_result text returned after task_review(verdict="needs_user").
func NeedsUserReviewReply(
	todoID, deadlineStr, whyOwner, notHeld, waitBacklogHint, visualNotice string,
	reversible, over, overSafetyCap, held, briefingOn, heldMainTold, phone, carded, hasRecommend, background bool,
	overCount, reworkCap, maxTotalReworkRounds int,
) string {
	pushed := ""
	switch {
	case deadlineStr == "":
		pushed = " It is never taken by default (" + whyOwner + "): the hub raises it to the user again once a day, and hands it " +
			"back to you after a day to confirm its facts still hold."
	case reversible:
		pushed = fmt.Sprintf(" If the user has not answered by %s, the hub takes the recommendation by default (it goes to the agent and is "+
			"recorded on the to-do as taken at the deadline). Their answer on the card, the push or the to-do ends that; if they answer you "+
			"anywhere else (in this chat), review the task with their decision (task_review) before then, or the recommendation is still taken.",
			deadlineStr)
	default:
		pushed = fmt.Sprintf(" It cannot be undone: at the deadline (%s) the user is only reminded again, nothing is taken.", deadlineStr)
	}
	overLabel := func() string {
		n := cmp.Or(overCount, reworkCap)
		if overSafetyCap {
			return fmt.Sprintf(" was sent back %d times already (overall rework safety cap %d): it now", n, maxTotalReworkRounds)
		}
		return fmt.Sprintf(" was sent back %d times already: it now", n)
	}
	heldMainNote := ""
	if heldMainTold {
		heldMainNote = " This was the direction's only active work, so the main conversation was told (no push)."
	}
	if held {
		was := ""
		if over {
			was = overLabel()
		}
		where := "the next daily briefing lists it with your recommendation, where they answer it; if no briefing reaches them " +
			"with it within 24 hours, or by 11 hours before its deadline, the hub pushes it after all"
		if !briefingOn {
			where = "no daily briefing is on, so it is never pushed: they answer it there when they look, and a reversible default " +
				"is taken at its deadline"
		}
		return fmt.Sprintf("Task %s%s waits for the user (needs_user), and its decision can wait (can_wait): no push and no card went out. "+
			"It is in their Needs you now, and %s. Don't ask them or push it yourself; review it once the agent stops.%s%s",
			todoID, was, where, pushed, heldMainNote) + waitBacklogHint + visualNotice
	}
	if notHeld != "" {
		pushed += " can_wait was ignored (" + notHeld + "): it is pushed as usual."
	}
	if phone {
		pushed += " A push with your recommendation also went to their phone; its \"OK\" takes the recommendation and sends it " +
			"to the task's agent, which ends the decision too (drop a question of yours about it then)."
	}
	if carded {
		said := "a card with what they are to decide went to them in Lark, and their answer goes to the task's agent"
		if hasRecommend {
			said = "a card with what they are to decide and your recommendation went to them in Lark; \"OK\" takes the " +
				"recommendation, and their answer goes to the task's agent"
		}
		if over {
			return fmt.Sprintf("Task %s%s waits for the user (needs_user): %s. Don't ask them "+
				"again; review it once the agent stops.%s", todoID, overLabel(), said, pushed) + waitBacklogHint + visualNotice
		}
		return fmt.Sprintf("Task %s waits for the user: %s. Don't ask them again; review it once the agent stops.%s", todoID, said, pushed) + waitBacklogHint + visualNotice
	}
	if background {
		was := ""
		if over {
			was = overLabel()
		}
		tell := "Push what is to decide, with your recommendation, to the user with notify_user (they do not read this conversation)"
		if phone {
			tell = "Don't push it again"
		}
		return fmt.Sprintf("Task %s%s waits for the user (needs_user), and the main conversation was told. %s; review it again once "+
			"they decide (that also ends the decision the briefing lists for it).%s", todoID, was, tell, pushed) + visualNotice
	}
	if over {
		return fmt.Sprintf("Task %s%s waits for the user (needs_user). Tell the user what is "+
			"still missing and ask how to go on (ask_user or in your answer); review it again once they decide (that also ends the decision "+
			"the briefing lists for it).%s", todoID, overLabel(), pushed) + waitBacklogHint + visualNotice
	}
	return fmt.Sprintf("Task %s waits for the user. Ask them (ask_user, or in your answer, pushed with notify_user if they are away); "+
		"review it again once they decide (that also ends the decision the briefing lists for it).%s", todoID, pushed) + waitBacklogHint + visualNotice
}

// AcceptedReviewReply formats the tool_result text returned after task_review(verdict="accepted") closes a task.
func AcceptedReviewReply(todoID, against string, withdraw, verifiedBySupervisor, ownerDelivered, carded bool) string {
	switch {
	case withdraw:
		return fmt.Sprintf("Task %s: you withdrew its needs_user and accepted it yourself; it is closed. Its decision card "+
			"is closed as superseded (not recorded as the user's choice), it left Needs you, and no conclusion card or "+
			"push went out. Don't tell the user unless they asked about it.", todoID) + against
	case verifiedBySupervisor:
		return fmt.Sprintf("Task %s is accepted and closed, and marked verified by you: its \"Please verify\" card now says so and the "+
			"user is not asked to pass it. Tell the user the result in a line only if "+
			"they are waiting for it, and hand out or schedule anything that follows (TestFlight, closing an issue).", todoID) + against
	case ownerDelivered:
		return fmt.Sprintf("Task %s is accepted and closed. Its result is in the originating conversation.", todoID) + against
	case carded:
		return fmt.Sprintf("Task %s is accepted and closed. Its conclusion card (the verdict, "+
			"why in a sentence, the link) went to the user in Lark, marked checked by you (nothing waits for them): don't push the result again. Hand out or schedule anything that "+
			"follows (deploy, TestFlight, closing an issue).", todoID) + against
	default:
		return fmt.Sprintf("Task %s is accepted and closed. Tell the user the result in a line or two "+
			"if they are waiting for it, and hand out or schedule anything that follows (deploy, TestFlight, closing an issue).", todoID) + against
	}
}
