package assistantwire

import (
	"context"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/proto"
)

const MethodAssistantEntriesList = "assistant.entries.list"
const MethodAssistantMemoryDeliveriesList = "assistant.memory_deliveries.list"
const EventAssistantEntriesChanged = "assistant.entries.changed"

type AssistantEntriesParams = proto.AssistantEntriesParams
type AssistantEntriesResult = proto.AssistantEntriesResult

// The delivery journal query (assistant.entries.read). The extension
// manager supplies the authenticated caller id; params never name it.
type AssistantMemoryDeliveriesParams = proto.AssistantMemoryDeliveriesParams
type AssistantMemoryDelivery = proto.AssistantMemoryDelivery
type AssistantMemoryDeliveriesResult = proto.AssistantMemoryDeliveriesResult

var AssistantEntriesListMethod = buswire.Method[AssistantEntriesParams, AssistantEntriesResult]{Name: MethodAssistantEntriesList}

// Entry changes are invalidation hints, not entry contents. RecordID names the
// appended record; ID names the entry it is about: one marked wrong, one a managed write made active, or one it
// retired (superseded).
type AssistantEntriesChanged struct {
	ID       string `json:"id"`
	RecordID string `json:"record_id"`
	Status   string `json:"status"`
	// Rulebook is the managed rulebook of the changed entry; empty for any other entry.
	Rulebook string `json:"rulebook,omitempty"`
	// Factbook is the managed factbook of the changed fact entry; empty for any other entry.
	Factbook string `json:"factbook,omitempty"`
	// Personal is internal routing metadata, omitted from plugin notifications.
	Personal bool `json:"personal,omitempty"`
}

func init() {
	Routes = append(Routes, "GET /api/v1/assistant/entries", "POST /api/v1/assistant/entries/{id}/wrong")
}

type extensionReaderKey struct{}

// WithEntriesReader is transport-only identity: the extension manager sets it
// after checking the caller's live grant. Request JSON cannot assert it.
func WithEntriesReader(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, extensionReaderKey{}, id)
}
func EntriesReader(ctx context.Context) string {
	id, _ := ctx.Value(extensionReaderKey{}).(string)
	return id
}
