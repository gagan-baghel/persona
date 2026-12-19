package topicprogress

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/todo/journey"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// JourneyInput is the canonical pure Journey adapter input.
type JourneyInput = journey.Input

// JourneyReader resolves one linked to-do's current canonical input without adding methods to the root Service.
type JourneyReader func(context.Context, string) (JourneyInput, error)

func supportingIDs(p assistantwire.ConversationTopicProgress) []string {
	ids := make([]string, 0, len(p.EvidenceItemIDs)+1)
	if p.SourceItemID != "" {
		ids = append(ids, string(p.SourceItemID))
	}
	for _, id := range p.EvidenceItemIDs {
		if id != "" {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

type semanticNext struct {
	Action assistantwire.TodoJourneyAction       `json:"action"`
	Reason assistantwire.TodoJourneyReason       `json:"reason"`
	Target assistantwire.TodoJourneyTarget       `json:"target,omitempty"`
	Ref    string                                `json:"ref,omitempty"`
	Wait   *assistantwire.TodoJourneyWaitDetails `json:"wait,omitempty"`
}

// Fingerprint hashes canonical semantics, never generated wording, display ages, board versions, or retry counts.
func Fingerprint(board db.AssistantConversationTopicBoardRow, p assistantwire.ConversationTopicProgress,
	allBlockers []assistantwire.ConversationTopicProgressBlocker) string {
	if allBlockers == nil {
		allBlockers = p.Blockers
	}
	var next *semanticNext
	if p.NextAction != nil {
		n := semanticNext{Action: p.NextAction.Action, Reason: p.NextAction.Reason, Target: p.NextAction.Target, Ref: p.NextAction.Ref}
		if p.NextAction.Wait != nil {
			n.Wait = &assistantwire.TodoJourneyWaitDetails{Reason: p.NextAction.Wait.Reason, Target: p.NextAction.Wait.Target}
		}
		next = &n
	}
	semantic := struct {
		Version            int                                                `json:"version"`
		History            string                                             `json:"history"`
		Epoch              int64                                              `json:"epoch"`
		ProjectionVersion  int64                                              `json:"projection_version"`
		Status             assistantwire.ConversationTopicStatus              `json:"status"`
		TodoID             wireids.TodoID                                     `json:"todo_id,omitempty"`
		TargetConversation wireids.ConversationID                             `json:"target_conversation_id,omitempty"`
		SupportingItemIDs  []string                                           `json:"supporting_item_ids"`
		ReopenGeneration   string                                             `json:"reopen_generation,omitempty"`
		NextAction         *semanticNext                                      `json:"next_action,omitempty"`
		Blockers           []assistantwire.ConversationTopicProgressBlocker   `json:"blockers,omitempty"`
		Milestones         []assistantwire.ConversationTopicProgressMilestone `json:"milestones,omitempty"`
	}{Version: 1, History: board.History, Epoch: board.Epoch, ProjectionVersion: board.ProjectionVersion,
		Status: p.Status, TodoID: p.TodoID, TargetConversation: p.TargetConversationID,
		SupportingItemIDs: supportingIDs(p), ReopenGeneration: p.ReopenGeneration,
		NextAction: next, Blockers: allBlockers, Milestones: p.Milestones}
	raw, err := json.Marshal(semantic)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func milestone(code assistantwire.TodoJourneyEventCode) bool {
	switch code {
	case assistantwire.TodoJourneyEventReopened, assistantwire.TodoJourneyEventCompleted,
		assistantwire.TodoJourneyEventReviewAccepted, assistantwire.TodoJourneyEventReviewRework,
		assistantwire.TodoJourneyEventDecisionRecorded, assistantwire.TodoJourneyEventPRMerged,
		assistantwire.TodoJourneyEventPRConflict, assistantwire.TodoJourneyEventBlockerResolved,
		assistantwire.TodoJourneyEventRunFinished:
		return true
	default:
		return false
	}
}

func hasFreshEvidence(p assistantwire.ConversationTopicProgress, history []proto.Item, reopened time.Time) bool {
	if reopened.IsZero() {
		return true
	}
	ids := supportingIDs(p)
	for _, item := range history {
		if item.TS.After(reopened) && slices.Contains(ids, item.ID) {
			return true
		}
	}
	return false
}

// AttachProgress binds model claims to final reconciled rows and suppresses unchanged pre-sidecar echoes.
func AttachProgress(current, proposed, reconciled []db.AssistantConversationTopicRow) []db.AssistantConversationTopicRow {
	proposedByID := make(map[string]db.AssistantConversationTopicRow, len(proposed))
	for _, candidate := range proposed {
		proposedByID[candidate.ID] = candidate
	}
	currentByID := make(map[string]db.AssistantConversationTopicRow, len(current))
	for _, row := range current {
		currentByID[row.ID] = row
	}
	for i := range reconciled {
		candidate, ok := proposedByID[reconciled[i].ID]
		if !ok {
			continue
		}
		if candidate.ProgressSuppressed {
			reconciled[i].ProgressSuppressed = true
			continue
		}
		if candidate.Progress == nil {
			continue
		}
		old, exists := currentByID[reconciled[i].ID]
		emptyDelta := candidate.Progress.Changed == "" && candidate.Progress.Why == "" && candidate.Progress.Next == "" && len(candidate.Progress.EvidenceItemIDs) == 0
		if exists && emptyDelta && old.Status == reconciled[i].Status && old.TodoID == reconciled[i].TodoID &&
			old.TargetConversationID == reconciled[i].TargetConversationID && old.SourceItemID == reconciled[i].SourceItemID {
			continue
		}
		progress := *candidate.Progress
		progress.Title = reconciled[i].Title
		progress.Status = assistantwire.ConversationTopicStatus(reconciled[i].Status)
		progress.Resolution = reconciled[i].Resolution
		progress.TodoID = wireids.TodoID(reconciled[i].TodoID)
		progress.TargetConversationID = wireids.ConversationID(reconciled[i].TargetConversationID)
		progress.SourceItemID = assistantwire.ConversationItemID(reconciled[i].SourceItemID)
		reconciled[i].Progress = &progress
	}
	return reconciled
}

// Enrich attaches canonical linked-to-do facts and fences old completion evidence to the current reopen generation.
func Enrich(ctx context.Context, history []proto.Item, topics []db.AssistantConversationTopicRow,
	board db.AssistantConversationTopicBoardRow, read JourneyReader) {
	for i := range topics {
		topic := &topics[i]
		p := topic.Progress
		if p == nil {
			continue
		}
		p.MachineID = wireids.MachineID(board.MachineID)
		if p.TodoID == "" {
			p.Fingerprint = Fingerprint(board, *p, nil)
			if p.Fingerprint == "" {
				topic.Progress, topic.ProgressSuppressed = nil, true
			}
			continue
		}
		in, err := read(ctx, string(p.TodoID))
		if err != nil {
			// A transient read failure suppresses only this attempt; it must not delete a valid unbriefed claim.
			topic.Progress = nil
			continue
		}
		in.Now = board.UpdatedAt
		built := journey.Build(in)
		next := built.NextAction
		next.Since, next.AgeSeconds = time.Time{}, 0
		if next.Wait != nil {
			wait := *next.Wait
			next.Wait = &wait
		}
		p.Next, p.NextAction = "", &next
		acceptedReopen := p.ReopenGeneration
		p.Blockers, p.BlockerTotal, p.Milestones, p.ReopenGeneration = nil, 0, nil, ""
		var allBlockers []assistantwire.ConversationTopicProgressBlocker
		for _, blocker := range in.Blockers {
			if blocker.State == "active" {
				allBlockers = append(allBlockers, assistantwire.ConversationTopicProgressBlocker{ID: blocker.ID, Kind: blocker.Kind, TargetRef: blocker.TargetRef})
			}
		}
		slices.SortFunc(allBlockers, func(a, b assistantwire.ConversationTopicProgressBlocker) int {
			return strings.Compare(string(a.ID), string(b.ID))
		})
		p.BlockerTotal = len(allBlockers)
		p.Blockers = slices.Clone(allBlockers[:min(len(allBlockers), assistantwire.ConversationTopicProgressBlockersMax)])
		reopened := in.Todo.ReopenedAt
		if !reopened.IsZero() {
			p.ReopenGeneration = reopened.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
		}
		completionCurrent := false
		for _, event := range built.Events {
			if !reopened.IsZero() && event.At.Before(reopened) || !milestone(event.Code) {
				continue
			}
			if event.Code == assistantwire.TodoJourneyEventCompleted {
				completionCurrent = true
			}
			p.Milestones = append(p.Milestones, assistantwire.ConversationTopicProgressMilestone{Code: event.Code, At: event.At, Ref: event.Ref})
		}
		if len(p.Milestones) > assistantwire.ConversationTopicProgressMilestonesMax {
			p.Milestones = slices.Clone(p.Milestones[len(p.Milestones)-assistantwire.ConversationTopicProgressMilestonesMax:])
		}
		if p.Status == assistantwire.ConversationTopicResolved && !reopened.IsZero() && !completionCurrent &&
			acceptedReopen != p.ReopenGeneration && !hasFreshEvidence(*p, history, reopened) {
			topic.Progress, topic.ProgressSuppressed = nil, true
			continue
		}
		p.Fingerprint = Fingerprint(board, *p, allBlockers)
		if p.Fingerprint == "" {
			topic.Progress = nil
		}
	}
}

// Store is the existing organizer write boundary.
type Store interface {
	ApplyAssistantConversationTopicsAutomatic(context.Context, db.AssistantConversationTopicKey, int64,
		db.AssistantConversationTopicBoardRow, []db.AssistantConversationTopicRow, ...string) (*db.AssistantConversationTopicSnapshot, error)
}

// Apply uses the additive progress-aware write when available and preserves the legacy store boundary otherwise.
func Apply(ctx context.Context, store Store, key db.AssistantConversationTopicKey, expected int64,
	board db.AssistantConversationTopicBoardRow, topics []db.AssistantConversationTopicRow, pruneIDs ...string) (*db.AssistantConversationTopicSnapshot, error) {
	if progressStore, ok := store.(interface {
		ApplyAssistantConversationTopicsAutomaticWithProgress(context.Context, db.AssistantConversationTopicKey, int64,
			db.AssistantConversationTopicBoardRow, []db.AssistantConversationTopicRow, ...string) (*db.AssistantConversationTopicSnapshot, error)
	}); ok {
		return progressStore.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, expected, board, topics, pruneIDs...)
	}
	return store.ApplyAssistantConversationTopicsAutomatic(ctx, key, expected, board, topics, pruneIDs...)
}

// BriefRefs converts owner-feed rows into exact fingerprint acknowledgements.
func BriefRefs(rows []assistantwire.ConversationTopicProgress) []db.AssistantConversationTopicProgressBriefRef {
	refs := make([]db.AssistantConversationTopicProgressBriefRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, db.AssistantConversationTopicProgressBriefRef{LogicalConversationID: string(row.ConversationID),
			TopicID: string(row.TopicID), Fingerprint: row.Fingerprint})
	}
	return refs
}

// AppendFeed atomically persists a briefing and its topic acknowledgements when the store supports that additive path.
func AppendFeed(ctx context.Context, store platform.Store, row db.FeedRow, body any) error {
	var rows []assistantwire.ConversationTopicProgress
	switch brief := body.(type) {
	case modapi.BriefBody:
		rows = brief.TopicProgress
	case *modapi.BriefBody:
		if brief != nil {
			rows = brief.TopicProgress
		}
	}
	if len(rows) == 0 {
		return store.AppendFeed(ctx, row)
	}
	if progressStore, ok := store.(interface {
		AppendFeedWithTopicProgress(context.Context, db.FeedRow, []db.AssistantConversationTopicProgressBriefRef, time.Time) error
	}); ok {
		return progressStore.AppendFeedWithTopicProgress(ctx, row, BriefRefs(rows), row.At)
	}
	return store.AppendFeed(ctx, row)
}
