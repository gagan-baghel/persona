package acceptlanding

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ReviewFacts is the root-owned delivery/review facts the landing guards judge.
// The root Service gathers these from its brief, review args, attribution and
// delivery refs; this package stays free of the root Service type. Its fields
// stay unexported (an application package adds no exported-field record): build
// it with NewReviewFacts, then Delivery, Review and Turn.
type ReviewFacts struct {
	taskID          string
	goal            string
	completionMode  assistantwire.CompletionMode
	taskPRURL       string
	link            string
	links           []string
	checks          []assistantwire.ReviewCheck
	note            string
	reason          string
	deferredScope   string
	followUpTodoID  string
	report          string
	turnItems       []proto.Item
	codeContext     bool
	prURLPattern    func(string) bool
	otherReviewLink func(string) bool
	clip            func(string, int) string
	codeDelivery    func() bool
}

// NewReviewFacts starts the facts of task taskID's review: its brief's goal and effective completion mode.
func NewReviewFacts(taskID, goal string, mode assistantwire.CompletionMode) ReviewFacts {
	return ReviewFacts{taskID: taskID, goal: goal, completionMode: mode}
}

// Delivery adds what the delivery cites: the task's pull request URL, the review's link and links, and its checks.
func (f ReviewFacts) Delivery(taskPRURL, link string, links []string, checks []assistantwire.ReviewCheck) ReviewFacts {
	f.taskPRURL, f.link, f.links, f.checks = taskPRURL, link, links, checks
	return f
}

// Review adds the review's note, reason, deferred scope and linked follow-up to-do.
func (f ReviewFacts) Review(note, reason, deferredScope, followUpTodoID string) ReviewFacts {
	f.note, f.reason, f.deferredScope, f.followUpTodoID = note, reason, deferredScope, followUpTodoID
	return f
}

// Turn adds the attributed turn's report and items, whether the task is code work, and the root's matchers: a pull
// request URL, another review link, and the clip that shortens quoted text.
func (f ReviewFacts) Turn(report string, items []proto.Item, codeContext bool, prURLPattern, otherReviewLink func(string) bool,
	clip func(string, int) string) ReviewFacts {
	f.report, f.turnItems, f.codeContext = report, items, codeContext
	f.prURLPattern, f.otherReviewLink, f.clip = prURLPattern, otherReviewLink, clip
	return f
}

// Code adds the root's check of whether the task shows any sign of delivering code. Without one, an explicit landed or
// verified mode alone asks no landing (#36757); a landing the goal's own words ask for still does.
func (f ReviewFacts) Code(delivers func() bool) ReviewFacts {
	f.codeDelivery = delivers
	return f
}

// G1Refusal implements the goal-vs-delivery alignment guard. It returns nil when
// the review may proceed. enabled is the owner setting (read by the root).
func G1Refusal(f ReviewFacts, enabled bool) error {
	if !enabled {
		return nil
	}
	mode := f.completionMode
	if (mode == assistantwire.CompletionModeLanded || mode == assistantwire.CompletionModeVerified) && f.codeDelivery != nil && !f.codeDelivery() {
		mode = ""
	}
	demand, phrase := GoalDemand(f.goal, mode)
	if !demand {
		return nil
	}
	if f.hasLandingEvidence() {
		return nil
	}
	if f.followUpTodoID != "" && f.deferredScope != "" {
		return nil
	}
	return fmt.Errorf("accepted refused: goal landing not evidenced — the brief goal requires landing (%q) but the delivery has no pull request, merge or deploy evidence (only a local branch/commit or report). A local commit does not meet this goal. Either create a landing child to-do under this task and pass its id as follow_up_todo_id with deferred_scope, use verdict=rework to push the branch and open/finish the PR, or use verdict=needs_user to ask the owner whether the landing goal is dropped or changed. Nothing was written", f.clip(phrase, 120))
}

// G2Refusal implements the unlanded-delivery follow-up requirement.
func G2Refusal(f ReviewFacts, enabled bool) error {
	if !enabled {
		return nil
	}
	if f.hasLandingEvidence() {
		return nil
	}
	if f.followUpTodoID != "" && f.deferredScope != "" {
		return nil
	}
	if sig := LocalOnlySignal(f.note, f.reason, f.report); sig != "" {
		return followupRefusal(f.taskID, "local-only delivery ("+sig+")")
	}
	if weak, art := WeakCloseoutArtifact(f.report, f.clip); weak {
		return followupRefusal(f.taskID, "weak closeout artifact ("+art+")")
	}
	if ok, phrase := ProposalSignal(f.goal, f.note, f.reason, f.report, f.codeContext); ok {
		return followupRefusal(f.taskID, "draft/proposal/report deliverable ("+phrase+")")
	}
	return nil
}

func followupRefusal(taskID, why string) error {
	return fmt.Errorf("accepted refused: unlanded delivery needs a follow-up — %s on task %s has no PR, merge or deploy evidence and no linked follow_up_todo_id. Create a landing child to-do (todo_create with part_of=%s or todo_split), then retry task_review with follow_up_todo_id and deferred_scope, use verdict=rework to finish pushing and opening the PR, or use verdict=needs_user to ask the owner. Nothing was written", why, taskID, taskID)
}

// G3Refusal implements the structured cross-conversation handoff guard.
func G3Refusal(f ReviewFacts, enabled bool) error {
	if !enabled {
		return nil
	}
	if f.followUpTodoID != "" && f.deferredScope != "" {
		return nil
	}
	text := f.note + "\n" + f.reason + "\n" + f.report
	phrase := HandoffPhrase(text)
	if phrase == "" {
		return nil
	}
	if TurnHasStructuredHandoff(f.turnItems) {
		return nil
	}
	return fmt.Errorf("accepted refused: cross-conversation handoff is only a chat statement (%q). Closeout responsibility must be handed over structurally: create a linked landing child to-do (todo_create with part_of=%s or todo_split) and pass it as follow_up_todo_id with deferred_scope, call agent_transfer or todo_update with transfer_supervision=true to move supervision to the receiving conversation, or use agent_send with a handoff object. A sentence such as \"the main conversation handles PR/CI\" does not create a to-do and the work can be dropped. Nothing was written", f.clip(phrase, 160), f.taskID)
}
