package topicprogress

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/conversationtopics/conversationtopicsadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// SourceIndex is the organizer's existing source resolver, without exposing application storage details to this component.
type SourceIndex interface {
	NonWritableExisting(assistantwire.ConversationTopicID) bool
	Resolve(assistantwire.ConversationTopicModelTopic) (string, bool)
	ExistingSource(assistantwire.ConversationItemID) (assistantwire.ConversationTopicID, bool)
	CurrentTopics() map[string]db.AssistantConversationTopicRow
}

func progressText(raw string, limit int) string {
	text := textfmt.OneLine(raw)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(textfmt.Cut(text, limit-1)) + "…"
}

// FromModel validates every claim against exact new-history IDs. Invalid evidence rejects only the additive claim.
func FromModel(row db.AssistantConversationTopicRow, candidate assistantwire.ConversationTopicModelTopic, sourceIdx SourceIndex, historyIDs map[string]bool) (*db.AssistantConversationTopicProgressPayload, error) {
	changed := progressText(candidate.Changed, assistantwire.ConversationTopicProgressChangedMax)
	why := progressText(candidate.Why, assistantwire.ConversationTopicProgressWhyMax)
	next := progressText(candidate.Next, assistantwire.ConversationTopicProgressNextMax)
	if strings.ContainsRune(changed, 0) || strings.ContainsRune(why, 0) || strings.ContainsRune(next, 0) {
		return nil, errors.New("topic progress contains a NUL character")
	}
	if row.TodoID != "" {
		next = ""
	}
	if len(candidate.EvidenceItemIDs) > assistantwire.ConversationTopicProgressEvidenceMax {
		return nil, errors.New("too many topic progress evidence ids")
	}
	evidence := make([]assistantwire.ConversationItemID, 0, len(candidate.EvidenceItemIDs))
	seen := map[string]bool{}
	for _, raw := range candidate.EvidenceItemIDs {
		resolved, ok := sourceIdx.Resolve(assistantwire.ConversationTopicModelTopic{ID: assistantwire.ConversationTopicID(row.ID), SourceItemID: raw})
		if !ok || !historyIDs[resolved] || seen[resolved] {
			if !ok || !historyIDs[resolved] {
				return nil, errors.New("topic progress references evidence outside new_history")
			}
			continue
		}
		seen[resolved] = true
		evidence = append(evidence, assistantwire.ConversationItemID(resolved))
	}
	if (changed != "" || why != "" || next != "") && len(evidence) == 0 {
		return nil, errors.New("topic progress prose needs new_history evidence")
	}
	slices.SortFunc(evidence, func(a, b assistantwire.ConversationItemID) int { return strings.Compare(string(a), string(b)) })
	return &db.AssistantConversationTopicProgressPayload{
		ConversationID: wireids.ConversationID(row.LogicalConversationID), TopicID: assistantwire.ConversationTopicID(row.ID),
		Title: row.Title, Status: assistantwire.ConversationTopicStatus(row.Status), Resolution: row.Resolution,
		Changed: changed, Why: why, Next: next, EvidenceItemIDs: evidence, TodoID: wireids.TodoID(row.TodoID),
		TargetConversationID: wireids.ConversationID(row.TargetConversationID), SourceItemID: assistantwire.ConversationItemID(row.SourceItemID),
	}, nil
}

func deterministicID(conversation, source, title string) assistantwire.ConversationTopicID {
	digest := sha256.Sum256([]byte(conversation + "\x00" + source + "\x00" + strings.TrimSpace(title)))
	return assistantwire.ConversationTopicID("topic_" + hex.EncodeToString(digest[:8]))
}

func idNeedsReplacement(id assistantwire.ConversationTopicID, existing map[string]db.AssistantConversationTopicRow) bool {
	if id == "" {
		return true
	}
	if _, ok := existing[string(id)]; ok {
		return false
	}
	return utf8.RuneCountInString(string(id)) > 64 || strings.ContainsAny(string(id), "\r\n\x00")
}

// Sanitize keeps the first valid proposal for each normalized ID and rejects a batch only when all writable proposals are invalid.
func Sanitize(ctx context.Context, conversation string, sourceIdx SourceIndex, history []proto.Item, historyIDs map[string]bool, rawTopics []assistantwire.ConversationTopicModelTopic, now time.Time,
	normalizeTarget func(context.Context, string, string, []proto.Item) string, logf func(string, ...any)) ([]db.AssistantConversationTopicRow, assistantwire.ConversationTopicFailure, error) {
	proposed := make([]db.AssistantConversationTopicRow, 0, len(rawTopics))
	seen := make(map[assistantwire.ConversationTopicID]bool, len(rawTopics))
	droppedDuplicates := 0
	var droppedInvalidSource, droppedInvalidItem, proseTopics int
	var firstInvalidSourceErr, firstInvalidItemErr error
	for _, candidate := range rawTopics {
		candidate.ID = assistantwire.ConversationTopicID(strings.TrimSpace(string(candidate.ID)))
		if sourceIdx.NonWritableExisting(candidate.ID) {
			continue
		}
		resolvedSource, ok := sourceIdx.Resolve(candidate)
		if !ok {
			droppedInvalidSource++
			err := errors.New("topic referenced an unknown source_item_id")
			if firstInvalidSourceErr == nil {
				firstInvalidSourceErr = err
			}
			logf("conversation topics: skipping topic with unknown source_item_id for %s: %v", conversation, err)
			continue
		}
		candidate.SourceItemID = assistantwire.ConversationItemID(resolvedSource)
		candidate.Title = progressText(candidate.Title, 160)
		if candidate.Title == "" || strings.ContainsRune(candidate.Title, 0) {
			droppedInvalidItem++
			err := errors.New("topic title must be nonempty and contain no NUL character")
			if firstInvalidItemErr == nil {
				firstInvalidItemErr = err
			}
			logf("conversation topics: skipping invalid title for %s: %v", conversation, err)
			continue
		}
		candidate.Resolution = strings.TrimSpace(candidate.Resolution)
		if utf8.RuneCountInString(candidate.Resolution) > 1000 {
			candidate.Resolution = strings.TrimSpace(textfmt.Cut(candidate.Resolution, 999)) + "…"
		}
		if candidate.ID == "" && candidate.SourceItemID != "" {
			if existingID, exists := sourceIdx.ExistingSource(candidate.SourceItemID); exists {
				candidate.ID = existingID
			}
		}
		if sourceIdx.NonWritableExisting(candidate.ID) {
			continue
		}
		if idNeedsReplacement(candidate.ID, sourceIdx.CurrentTopics()) {
			origID := candidate.ID
			candidate.ID = deterministicID(conversation, string(candidate.SourceItemID), candidate.Title)
			if origID != "" {
				logf("conversation topics: replaced invalid topic id for %s (runes=%d -> %s)", conversation, utf8.RuneCountInString(string(origID)), candidate.ID)
			}
			if sourceIdx.NonWritableExisting(candidate.ID) {
				continue
			}
		}
		candidate.Status = assistantwire.ConversationTopicStatus(strings.ToLower(strings.TrimSpace(string(candidate.Status))))
		if candidate.Status == "" {
			candidate.Status = assistantwire.ConversationTopicNeedsAction
		}
		candidate.TodoID = wireids.TodoID(strings.TrimSpace(string(candidate.TodoID)))
		if utf8.RuneCountInString(string(candidate.TodoID)) > 512 {
			candidate.TodoID = ""
		}
		targetID := normalizeTarget(ctx, string(candidate.TargetConversationID), string(candidate.SourceItemID), history)
		if utf8.RuneCountInString(targetID) > 512 {
			targetID = ""
		}
		row := db.AssistantConversationTopicRow{LogicalConversationID: conversation, ID: string(candidate.ID), Title: candidate.Title,
			Status: string(candidate.Status), Resolution: candidate.Resolution, TodoID: string(candidate.TodoID), TargetConversationID: targetID,
			SourceItemID: string(candidate.SourceItemID), UpdatedAt: now}
		_, err := conversationtopicsadapt.Automatic(conversationtopicsadapt.Record{LogicalConversationID: row.LogicalConversationID,
			ID: row.ID, Title: row.Title, Status: row.Status, Resolution: row.Resolution, TodoID: row.TodoID,
			TargetConversationID: row.TargetConversationID, SourceItemID: row.SourceItemID, UpdatedAt: row.UpdatedAt}, "none")
		if err == nil && (strings.ContainsRune(row.Resolution, 0) || strings.ContainsRune(row.TodoID, 0) ||
			strings.ContainsRune(row.TargetConversationID, 0) || strings.ContainsRune(row.SourceItemID, 0)) {
			err = errors.New("topic resolution or reference contains a NUL character")
		}
		if err != nil {
			droppedInvalidItem++
			if firstInvalidItemErr == nil {
				firstInvalidItemErr = err
			}
			logf("conversation topics: skipping invalid proposed topic for %s: id=%q err=%v", conversation, candidate.ID, err)
			continue
		}
		if seen[candidate.ID] {
			droppedDuplicates++
			logf("conversation topics: skipping duplicate proposed topic for %s: id=%q", conversation, candidate.ID)
			continue
		}
		seen[candidate.ID] = true
		hasProse := candidate.Changed != "" || candidate.Why != "" || candidate.Next != "" || len(candidate.EvidenceItemIDs) != 0
		if hasProse && proseTopics >= assistantwire.ConversationTopicOrganizerProseTopicsMax {
			proposed = append(proposed, row)
			continue
		}
		if hasProse {
			proseTopics++
		}
		progress, progressErr := FromModel(row, candidate, sourceIdx, historyIDs)
		if progressErr != nil {
			logf("conversation topics: rejected ungrounded progress for %s: id=%q err=%v", conversation, candidate.ID, progressErr)
			// An invalid later claim never deletes an existing valid pending fingerprint.
		} else {
			row.Progress = progress
		}
		proposed = append(proposed, row)
	}
	dropped := droppedInvalidSource + droppedInvalidItem + droppedDuplicates
	if dropped > 0 {
		if len(proposed) == 0 {
			if droppedInvalidSource >= droppedInvalidItem && firstInvalidSourceErr != nil {
				return nil, assistantwire.ConversationTopicInvalidSource, firstInvalidSourceErr
			}
			return nil, assistantwire.ConversationTopicReconcileFailed, firstInvalidItemErr
		}
		logf("conversation topics: kept %d valid topic(s) and skipped %d invalid topic(s) for %s (invalid_source=%d invalid_item=%d duplicate_id=%d)",
			len(proposed), dropped, conversation, droppedInvalidSource, droppedInvalidItem, droppedDuplicates)
	}
	return proposed, "", nil
}
