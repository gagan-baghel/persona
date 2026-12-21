package kb

import (
	"slices"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// ItemFromWire is an item a connector handed over (kbwire.Item) as the store keeps it. Provenance, excluded and writer
// are the store's, never a connector's: writer says who owns a controlled document (kb.put_doc), and a connector's
// could claim another writer's document or keep it from expiring. A category that is not a slug is left out.
func ItemFromWire(w kbwire.Item) Item {
	category, ok := kbwire.NormalizeCategory(w.Category)
	if !ok {
		category = ""
	}
	it := Item{BodyState: w.BodyState, BodyBytes: w.BodyBytes, BodyFetchedAt: w.BodyFetchedAt, BodySourceUpdatedAt: w.BodySourceUpdatedAt,
		Kind: w.Kind, Source: w.Source, ID: w.ID, Title: w.Title, URL: w.URL, At: w.At, Where: w.Where, Projects: w.Projects,
		Note: w.Note, Seen: w.Seen, Signals: kbwire.CanonicalSignals(w.Signals), CanonicalKey: w.CanonicalKey, Aliases: slices.Clone(w.Aliases),
		Revision: w.Revision, BodyHash: w.BodyHash, Content: w.Content, Summary: w.Summary, Category: category, Sensitive: w.Sensitive,
		ModifiedAt: w.ModifiedAt, Sources: slices.Clone(w.Sources), Tagging: Tagging{Importance: w.Importance, Relevance: w.Relevance, Tags: w.Tags,
			Locked: w.Locked, TaggedAt: w.TaggedAt, Pinned: w.Pinned, LockedFields: w.LockedFields}}
	it.normalizeBody()
	return it
}
