package topics

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/conversationtopics/conversationtopicsadapt"
	"github.com/nwverse/persona/server/internal/db"
)

func conversationTopicRecord(row db.AssistantConversationTopicRow) conversationtopicsadapt.Record {
	return conversationtopicsadapt.Record{
		LogicalConversationID: row.LogicalConversationID,
		ID:                    row.ID, Title: row.Title, Status: row.Status, Resolution: row.Resolution,
		TodoID: row.TodoID, TargetConversationID: row.TargetConversationID, SourceItemID: row.SourceItemID,
		UserOverride: row.UserOverride, DeletedAt: row.DeletedAt, UpdatedAt: row.UpdatedAt,
	}
}

func conversationTopicStoredRow(record conversationtopicsadapt.Record) db.AssistantConversationTopicRow {
	return db.AssistantConversationTopicRow{
		LogicalConversationID: record.LogicalConversationID,
		ID:                    record.ID, Title: record.Title, Status: record.Status, Resolution: record.Resolution,
		TodoID: record.TodoID, TargetConversationID: record.TargetConversationID, SourceItemID: record.SourceItemID,
		UserOverride: record.UserOverride, DeletedAt: record.DeletedAt, UpdatedAt: record.UpdatedAt,
	}
}

type conversationTopicReconcileResult struct {
	Topics []db.AssistantConversationTopicRow `json:"-"`
	pruned []string
}

// reconcileConversationTopics merges one model proposal into the complete current board. The database repeats the
// owner/tombstone checks transactionally; this reducer makes the same rule visible and testable without IO.
func reconcileConversationTopics(current, proposed []db.AssistantConversationTopicRow, evidence map[string]string) ([]db.AssistantConversationTopicRow, error) {
	res, err := reconcileConversationTopicsWithRemovals(current, proposed, nil, evidence)
	if err != nil {
		return nil, err
	}
	return res.Topics, nil
}

// reconcileConversationTopicsWithRemovals merges one automatic proposal and optional model-requested removals into the
// current board, keeping at most db.AssistantConversationTopicsMost live topics. Deletion tombstones stay in the result
// without consuming live capacity, and user_override topics are never modified, removed, or evicted automatically.
func reconcileConversationTopicsWithRemovals(current, proposed []db.AssistantConversationTopicRow, removed []string,
	evidence map[string]string) (conversationTopicReconcileResult, error) {
	currentAt := make(map[string]int, len(current))
	for i := range current {
		if _, exists := currentAt[current[i].ID]; exists {
			return conversationTopicReconcileResult{}, errors.New("duplicate stored conversation topic")
		}
		currentAt[current[i].ID] = i
	}
	proposedSet := make(map[string]bool, len(proposed))
	newProposed := 0
	for _, candidate := range proposed {
		if proposedSet[candidate.ID] {
			return conversationTopicReconcileResult{}, errors.New("duplicate proposed conversation topic")
		}
		proposedSet[candidate.ID] = true
		if _, exists := currentAt[candidate.ID]; !exists {
			newProposed++
		}
	}
	// A full-board proposal may echo pre-existing topics alongside newly discovered ones; cap brand-new topics early
	// and let the live-count eviction pass below converge echoed full-board proposals back within the limit.
	if newProposed > db.AssistantConversationTopicsMost {
		return conversationTopicReconcileResult{}, db.ErrAssistantConversationTopicLimit
	}

	explicitRemove := map[string]bool{}
	for _, rawID := range removed {
		id := strings.TrimSpace(rawID)
		if id == "" || proposedSet[id] {
			continue
		}
		if i, exists := currentAt[id]; exists && conversationtopicsadapt.CheckAutomaticWritable(conversationTopicRecord(current[i])) == nil {
			explicitRemove[id] = true
		}
	}

	out := make([]db.AssistantConversationTopicRow, 0, len(current)+len(proposed))
	at := make(map[string]int, len(current)+len(proposed))
	wasCurrent := make(map[string]bool, len(current))
	origStatus := make(map[string]string, len(current))
	origUpdatedAt := make(map[string]time.Time, len(current))
	pruned := make([]string, 0, len(explicitRemove))
	for _, row := range current {
		if explicitRemove[row.ID] {
			pruned = append(pruned, row.ID)
			continue
		}
		at[row.ID] = len(out)
		wasCurrent[row.ID] = true
		origStatus[row.ID] = row.Status
		origUpdatedAt[row.ID] = row.UpdatedAt
		out = append(out, row)
	}

	inProposed := make(map[string]bool, len(proposed))
	for _, candidate := range proposed {
		if i, exists := at[candidate.ID]; exists && conversationtopicsadapt.CheckAutomaticWritable(conversationTopicRecord(out[i])) != nil {
			continue
		}
		normalized, err := conversationtopicsadapt.Automatic(conversationTopicRecord(candidate), evidence[candidate.ID])
		if err != nil {
			return conversationTopicReconcileResult{}, err
		}
		inProposed[candidate.ID] = true
		if i, exists := at[candidate.ID]; exists {
			out[i] = conversationTopicStoredRow(normalized)
			continue
		}
		at[candidate.ID] = len(out)
		out = append(out, conversationTopicStoredRow(normalized))
	}

	liveCount := 0
	for _, row := range out {
		if row.DeletedAt == nil {
			liveCount++
		}
	}
	if liveCount > db.AssistantConversationTopicsMost {
		excess := liveCount - db.AssistantConversationTopicsMost
		type evictCandidate struct {
			id        string
			rank      int
			updatedAt time.Time
		}
		candidates := make([]evictCandidate, 0, liveCount)
		for _, row := range out {
			if row.DeletedAt != nil || row.UserOverride || !wasCurrent[row.ID] {
				continue
			}
			rank := conversationTopicEvictionRank(inProposed[row.ID], origStatus[row.ID], row.Status)
			candidates = append(candidates, evictCandidate{
				id:        row.ID,
				rank:      rank,
				updatedAt: origUpdatedAt[row.ID],
			})
		}
		if len(candidates) < excess {
			return conversationTopicReconcileResult{}, db.ErrAssistantConversationTopicLimit
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].rank != candidates[j].rank {
				return candidates[i].rank < candidates[j].rank
			}
			if !candidates[i].updatedAt.Equal(candidates[j].updatedAt) {
				return candidates[i].updatedAt.Before(candidates[j].updatedAt)
			}
			return candidates[i].id < candidates[j].id
		})
		evicted := make(map[string]bool, excess)
		for _, c := range candidates[:excess] {
			evicted[c.id] = true
			pruned = append(pruned, c.id)
		}
		kept := make([]db.AssistantConversationTopicRow, 0, len(out)-excess)
		for _, row := range out {
			if evicted[row.ID] {
				continue
			}
			kept = append(kept, row)
		}
		out = kept
	}
	return conversationTopicReconcileResult{Topics: out, pruned: pruned}, nil
}

// conversationTopicEvictionRank orders pre-existing automatic topics from most-evictable to least-evictable when a
// long-lived board exceeds the live topic limit. Omitted resolved topics are evicted first, then previously resolved
// topics, then newly resolved topics, then omitted active topics, and finally echoed active topics.
func conversationTopicEvictionRank(keptInProposal bool, previousStatus, nextStatus string) int {
	switch {
	case !keptInProposal && nextStatus == "resolved":
		return 0
	case keptInProposal && previousStatus == "resolved" && nextStatus == "resolved":
		return 1
	case keptInProposal && nextStatus == "resolved":
		return 2
	case !keptInProposal && nextStatus == "handed_off":
		return 3
	case !keptInProposal:
		return 4
	case nextStatus == "handed_off":
		return 5
	default:
		return 6
	}
}
