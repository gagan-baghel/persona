package knowledge

import (
	"context"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Match the installation before opening the archive. An unselected provider sees
// the same error for every chat, account, date and import state.
func (c *Component) ProviderBinding(ctx context.Context, req assistantwire.KBProviderRequest) (assistantwire.KBImportProvider, *assistantwire.KBHistory, bool) {
	set := c.Settings(ctx)
	if set == nil || set.Off || set.ImportProvider == nil || !set.History.On() {
		return assistantwire.KBImportProvider{}, nil, false
	}
	b := *set.ImportProvider
	stamp, err := time.Parse(time.RFC3339Nano, req.InstalledAt)
	if err != nil || stamp.IsZero() || !b.InstalledAt.Equal(stamp) || b.Extension == "" || b.Extension != req.Extension ||
		b.StorageID == "" || b.StorageID != req.StorageID || b.Connector == "" || b.SourceID == "" || b.FiledAs == "" {
		return assistantwire.KBImportProvider{}, nil, false
	}
	return b, set.History, true
}

func kbProviderDenied() *rpc.Error {
	return &rpc.Error{Code: "permission_denied", Message: "knowledge import selection unavailable"}
}

func (c *Component) kbProviderCheckpointRPC(ctx context.Context, req assistantwire.KBProviderRequest) (*wire.KBImportCheckpointResult, error) {
	b, history, ok := c.ProviderBinding(ctx, req)
	if !ok {
		return nil, kbProviderDenied()
	}
	if req.Params != (assistantwire.KBImportQuery{}) {
		return nil, kbInvalidParams(assistantwire.MethodKBProviderCheckpoint, "expected an empty checkpoint query")
	}
	// K2: the checkpoint projection is core-owned (internal/kb/historyconsent), so it answers without the
	// knowledge-history module for imports the host still holds.
	_, cp, ok := c.kbHistoryCheckpoint(ctx, b, history, "")
	if !ok || !c.kbApprovalCurrent(ctx, req, b, cp.Approval) {
		return nil, kbProviderDenied()
	}
	return &cp, nil
}

func (c *Component) kbProviderSentMarkersRPC(ctx context.Context, req assistantwire.KBProviderRequest) (*wire.KBSentMarkersResult, error) {
	b, history, ok := c.ProviderBinding(ctx, req)
	// Unlike the checkpoint, this read requires an active importer.
	if !ok {
		return nil, kbProviderDenied()
	}
	ctx, done, _, active := c.historyRun(ctx)
	if !active {
		return nil, kbProviderDenied()
	}
	defer done()
	query := req.Params
	if _, err := time.Parse(time.DateOnly, query.Day); err != nil || query.After < 0 || query.Approval == "" {
		return nil, kbInvalidParams(assistantwire.MethodKBProviderSentMarkers, "invalid day, approval or starting line")
	}
	engine, cp, ok := c.kbHistoryCheckpoint(ctx, b, history, query.Day)
	if !ok || cp.Approval != query.Approval {
		return nil, kbProviderDenied()
	}
	day, err := c.host.DaySent(ctx, engine, assistantwire.KBDayParams{ID: assistantwire.KBEntityID(kb.ChatID(b.FiledAs, string(b.SourceID))), Day: query.Day})
	if err != nil || day.SentOrigin != "available" {
		return nil, &rpc.Error{Code: "unavailable", Message: "sent markers unavailable"}
	}
	// The ledger lookup can span a change to the selected account, retention or plan.
	if !c.HistoryAvailable(ctx) || !c.kbApprovalCurrent(ctx, req, b, cp.Approval) {
		return nil, kbProviderDenied()
	}
	page := kbMarkerPage(day.Messages, query.After)
	return &page, nil
}

// The installation can survive a revoked source, a new approval or a change
// of retention. Resolve the current engine too, as it owns the live limits.
func (c *Component) kbApprovalCurrent(ctx context.Context, req assistantwire.KBProviderRequest, b assistantwire.KBImportProvider, approval string) bool {
	current, history, ok := c.ProviderBinding(ctx, req)
	if !ok || current != b {
		return false
	}
	_, fresh, ok := c.kbHistoryCheckpoint(ctx, b, history, req.Params.Day)
	return ok && fresh.Approval == approval
}

func kbMarkerPage(messages []kb.DayMessage, after int) wire.KBSentMarkersResult {
	const pageSize = 100
	result := wire.KBSentMarkersResult{Markers: []wire.KBSentMarker{}}
	for _, line := range messages {
		if line.N <= after || line.SentBy != "assistant" {
			continue
		}
		if len(result.Markers) == pageSize {
			result.NextAfter = result.Markers[pageSize-1].N
			break
		}
		marker := wire.KBSentMarker{N: line.N, SentBy: line.SentBy, Authored: line.Authored.String(), ToneCard: line.ToneCard.String(),
			ToneCardVersion: int64(line.ToneCardVersion)}
		if line.RecalledAt != nil {
			marker.RecalledAt = *line.RecalledAt
		}
		result.Markers = append(result.Markers, marker)
	}
	return result
}
