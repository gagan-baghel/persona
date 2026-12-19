package memoryapp

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// DeliveryRetentionDays is how long delivery rounds stay in the manager
// database. Cleanup is opportunistic: every recorded round also asks the
// store to delete rows older than this, so a quiet hub does not run a job and
// a busy one cannot grow the table without bound.
const DeliveryRetentionDays = 30

const (
	deliveryQueryIDsMost      = 100
	deliveryQueryLimitDefault = 100
	deliveryQueryLimitMost    = 200
	deliveryInsertChunk       = 500
)

// DeliveryStore is the manager database's delivery-journal boundary. The
// methods take and return the wire contract types directly, so no exported
// record is needed in this component.
type DeliveryStore interface {
	InsertAssistantMemoryDelivery(ctx context.Context, extensionID string, entryIDs []string, row proto.AssistantMemoryDelivery) error
	ListAssistantMemoryDeliveries(ctx context.Context, extensionID string, p proto.AssistantMemoryDeliveriesParams) ([]proto.AssistantMemoryDelivery, error)
	DeleteAssistantMemoryDeliveriesBefore(ctx context.Context, before time.Time) error
}

// RecordDeliveries journals the extension entries actually included in one
// rendered memory section. It reads only e.ID and e.MemoryExtension: entry
// text, tags and categories never enter this path. Entries from another
// source and entries without an owning extension are skipped. IDs are stored
// extension-local (without the Hub's memory-extension: prefix), sorted and
// split into bounded rows; all ids of one round are retained across chunks.
func RecordDeliveries(ctx context.Context, st DeliveryStore, row proto.AssistantMemoryDelivery, entries []proto.AssistantEntry) error {
	if st == nil || len(entries) == 0 {
		return nil
	}
	groups := map[string]map[string]bool{}
	for _, e := range entries {
		ext := strings.TrimSpace(e.MemoryExtension)
		local, ok := strings.CutPrefix(string(e.ID), ExtensionEntryIDPrefix)
		if ext == "" || !ok || local == "" {
			continue
		}
		if groups[ext] == nil {
			groups[ext] = map[string]bool{}
		}
		groups[ext][local] = true
	}
	if len(groups) == 0 {
		return nil
	}
	for _, ext := range slices.Sorted(maps.Keys(groups)) {
		ids := slices.Sorted(maps.Keys(groups[ext]))
		for len(ids) > 0 {
			n := min(len(ids), deliveryInsertChunk)
			part := ids[:n]
			ids = ids[n:]
			row.EntryIDs = make([]proto.AssistantMemoryEntryID, len(part))
			for i, id := range part {
				row.EntryIDs[i] = proto.AssistantMemoryEntryID(id)
			}
			if err := st.InsertAssistantMemoryDelivery(ctx, ext, part, row); err != nil {
				return err
			}
		}
	}
	return st.DeleteAssistantMemoryDeliveriesBefore(ctx, row.DeliveredAt.AddDate(0, 0, -DeliveryRetentionDays))
}

// ValidateDeliveryParams checks the read query and applies its default page
// size. It mutates p.Limit; the caller decodes a fresh request value.
func ValidateDeliveryParams(p *proto.AssistantMemoryDeliveriesParams) error {
	if p == nil {
		return errors.New("params are required")
	}
	if len(p.EntryIDs) == 0 || len(p.EntryIDs) > deliveryQueryIDsMost {
		return errors.New("entry_ids must contain 1 to 100 ids")
	}
	for _, id := range p.EntryIDs {
		if !entryIDPattern.MatchString(string(id)) {
			return errors.New("entry_ids contains an invalid id")
		}
	}
	if p.Since.IsZero() {
		return errors.New("since is required")
	}
	if !p.Until.IsZero() && !p.Until.After(p.Since) {
		return errors.New("until must be later than since")
	}
	if p.Limit == 0 {
		p.Limit = deliveryQueryLimitDefault
	}
	if p.Limit < 0 || p.Limit > deliveryQueryLimitMost {
		return errors.New("limit must be 1 to 200")
	}
	return nil
}

// QueryDeliveries reads one calling extension's own rounds. extensionID is
// the authenticated caller supplied by the extension manager, never a request
// field, so one extension cannot read another's metadata.
func QueryDeliveries(ctx context.Context, st DeliveryStore, extensionID string, p proto.AssistantMemoryDeliveriesParams) (proto.AssistantMemoryDeliveriesResult, error) {
	out := proto.AssistantMemoryDeliveriesResult{Deliveries: []proto.AssistantMemoryDelivery{}, RetentionDays: DeliveryRetentionDays}
	if st == nil {
		return out, errors.New("the delivery journal requires the manager database")
	}
	if strings.TrimSpace(extensionID) == "" {
		return out, errors.New("the calling extension is not known")
	}
	rows, err := st.ListAssistantMemoryDeliveries(ctx, extensionID, p)
	if err != nil {
		return out, err
	}
	if rows != nil {
		out.Deliveries = rows
	}
	return out, nil
}
