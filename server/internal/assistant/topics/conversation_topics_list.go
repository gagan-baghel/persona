package topics

import (
	"cmp"
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const FilterNeedsAction = "needs_action"

type conversationTopicSummaryStore interface {
	AssistantConversationTopicSummaries(ctx context.Context, machineIDs []string, space string, conversationIDs []string) ([]db.AssistantConversationTopicSummaryRow, error)
}

// AttachSummaries enriches assistant conversation list rows with optional topic_summary rollups
// in one batched read. Returns available=false when the current store cannot serve topic summaries, and leaves every
// row's TopicSummary nil on unavailability or error so unknown/older state never turns into a fake zero.
func (s *Component) AttachSummaries(ctx context.Context, defaultMachine, space string, convs []proto.Session) (available bool, err error) {
	st, ok := s.host.Store().(conversationTopicSummaryStore)
	if !ok {
		return false, nil
	}
	if len(convs) == 0 {
		return true, nil
	}
	var machineIDs []string
	var conversationIDs []string
	seenMachines := make(map[string]bool, 4)
	seenIDs := make(map[string]bool, len(convs))
	for _, c := range convs {
		if c.SessionID == "" {
			continue
		}
		if !seenIDs[c.SessionID] {
			seenIDs[c.SessionID] = true
			conversationIDs = append(conversationIDs, c.SessionID)
		}
		mid := cmp.Or(c.MachineID, defaultMachine)
		if mid == "" {
			continue
		}
		for _, alias := range s.host.PhysicalAliases(mid) {
			if alias != "" && !seenMachines[alias] {
				seenMachines[alias] = true
				machineIDs = append(machineIDs, alias)
			}
		}
	}
	if len(machineIDs) == 0 || len(conversationIDs) == 0 {
		return true, nil
	}
	rows, err := st.AssistantConversationTopicSummaries(ctx, machineIDs, space, conversationIDs)
	if err != nil {
		return true, err
	}
	if len(rows) == 0 {
		return true, nil
	}
	byID := make(map[string][]db.AssistantConversationTopicSummaryRow, len(rows))
	for _, row := range rows {
		byID[row.LogicalConversationID] = append(byID[row.LogicalConversationID], row)
	}
	for i := range convs {
		candidates := byID[convs[i].SessionID]
		if len(candidates) == 0 {
			continue
		}
		effectiveMachine := cmp.Or(convs[i].MachineID, defaultMachine)
		var matched *db.AssistantConversationTopicSummaryRow
		ambiguous := false
		for j := range candidates {
			cand := &candidates[j]
			if cand.Space != convs[i].Space || !s.host.PhysicalSameMachine(cand.MachineID, effectiveMachine) {
				continue
			}
			if matched != nil {
				ambiguous = true
				break
			}
			matched = cand
		}
		if ambiguous || matched == nil {
			continue
		}
		convs[i].SetTopicSummary(&proto.ConversationTopicSummary{
			NeedsAction: matched.NeedsAction,
			HandedOff:   matched.HandedOff,
			Resolved:    matched.Resolved,
			Total:       matched.Total,
			Freshness:   matched.Freshness,
			Version:     matched.Version,
		})
	}
	return true, nil
}

func FilterConversations(convs []proto.Session, filter string) []proto.Session {
	if filter != FilterNeedsAction {
		return convs
	}
	return slices.DeleteFunc(convs, func(c proto.Session) bool {
		sum := c.TopicSummary()
		return sum == nil || sum.NeedsAction <= 0
	})
}
