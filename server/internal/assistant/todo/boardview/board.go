// Package boardview adapts projected to-do decisions and waits to the board wire contract.
//
//persona:layer application
package boardview

import (
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/todo/mergetrain"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// PrimaryWait builds the primary wait for one projected row.
func PrimaryWait(wait *assistantwire.TodoWait, blocker assistantwire.TodoBlockerID, repos []repository.TaskRepository) *assistantwire.TodoPrimaryWait {
	if wait == nil {
		return nil
	}
	w := &assistantwire.TodoPrimaryWait{TodoWait: *wait, TargetKind: assistantwire.TodoWaitTargetKindExternalTarget}
	if blocker != "" {
		w.BlockerID, w.TargetKind = blocker, assistantwire.TodoWaitTargetKindBlocker
	}
	if w.HandoffTodoID != "" {
		w.TodoID, w.TargetKind = w.HandoffTodoID, assistantwire.TodoWaitTargetKindTodo
		return w
	}
	if repo, number, _, ok := mergetrain.ParsePRURL(w.URL); ok {
		w.TargetKind, w.RepoKey, w.PrNumber = assistantwire.TodoWaitTargetKindPullRequest, repo, number
		w.RepoID = assistantwire.TodoRepositoryID(repo)
		for _, binding := range repos {
			if u, err := url.Parse(binding.SourceSnapshot.Identity.CanonicalURL); err == nil &&
				strings.EqualFold(strings.TrimRight(u.Host+u.Path, "/"), repo) {
				w.RepoID = assistantwire.TodoRepositoryID(binding.RepoID)
				break
			}
		}
	}
	return w
}

// DecisionTerminal identifies the exact machine session a decision resume would attach to.
func DecisionTerminal(machine, session string) *assistantwire.TodoDecisionTerminal {
	return &assistantwire.TodoDecisionTerminal{MachineID: wireids.MachineID(machine), SessionID: wireids.SessionID(session)}
}

// DecisionSuggestion maps a rule suggestion onto the owner-decision card wire shape.
func DecisionSuggestion(s proto.RuleSuggestion) *assistantwire.TodoDecisionRuleSuggestion {
	return &assistantwire.TodoDecisionRuleSuggestion{
		ID: assistantwire.TodoDecisionRuleSuggestionID(s.ID), Kind: assistantwire.TodoDecisionSuggestionKind(s.Kind), Text: s.Text,
		Creates: s.Creates, Setting: s.Setting, Count: s.Count,
		Scope: assistantwire.TodoDecisionRuleScope{
			MachineID: wireids.MachineID(s.Scope.MachineID), Machine: s.Scope.Machine, Directory: s.Scope.Directory,
			Action: s.Scope.Action, Conditions: s.Scope.Conditions, Quote: s.Scope.Quote,
		},
	}
}
