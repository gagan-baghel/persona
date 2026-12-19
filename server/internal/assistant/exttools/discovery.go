package exttools

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

const DiscoverTool = "extension_discover"

type TaskOfferReader interface {
	DiscoverTaskOffers(ctx context.Context, query string, kind extwire.TaskOfferKind, state extwire.TaskOfferState, zeroConfig *bool, limit int) ([]extwire.TaskOffer, error)
}

type discoveryFilter struct {
	Query      string                 `json:"query"`
	Kind       extwire.TaskOfferKind  `json:"kind"`
	State      extwire.TaskOfferState `json:"state"`
	ZeroConfig *bool                  `json:"zero_config"`
	Limit      int                    `json:"limit"`
}

type discoveryOffer struct {
	ID           wireids.ExtensionID         `json:"id"`
	Name         string                      `json:"name"`
	Description  string                      `json:"description,omitempty"`
	MarketName   string                      `json:"market_name,omitempty"`
	Downloads    *int64                      `json:"downloads,omitempty"`
	Provenance   extwire.WebBundleProvenance `json:"provenance,omitempty"`
	InstallState extwire.TaskOfferState      `json:"install_state"`
	NextAction   extwire.TaskOfferAction     `json:"next_action,omitempty"`
	ZeroConfig   bool                        `json:"zero_config"`
	ClientTier   extwire.TaskOfferClientTier `json:"client_tier"`
	Problem      string                      `json:"problem,omitempty"`
	Blocker      string                      `json:"blocker,omitempty"`
}

func Discover(ctx context.Context, reader TaskOfferReader, raw json.RawMessage) proto.ToolResult {
	filter := &discoveryFilter{Limit: 5}
	if err := jsonv2.Unmarshal(raw, &filter, jsonv2.RejectUnknownMembers(true)); err != nil || filter == nil || filter.Limit < 1 || !filter.State.ValidFilter() {
		return proto.TextResult("Invalid extension discovery filters. Check the tool schema.", true)
	}
	filter.Limit = min(filter.Limit, 8)
	const unavailable = "Extension discovery is unavailable. No changes were made."
	if reader == nil {
		return proto.ErrorResult(proto.ToolErrorUnavailable, unavailable, 0)
	}
	offers, err := reader.DiscoverTaskOffers(ctx, filter.Query, filter.Kind, filter.State, filter.ZeroConfig, filter.Limit)
	if err != nil {
		return proto.ErrorResult(proto.ToolErrorUnavailable, unavailable, 0)
	}
	offers = offers[:min(len(offers), filter.Limit)]
	result := struct {
		Offers   []discoveryOffer `json:"offers"`
		Guidance string           `json:"guidance,omitempty"`
	}{Offers: make([]discoveryOffer, 0, len(offers))}
	for _, offer := range offers {
		result.Offers = append(result.Offers, discoveryOffer{
			ID: offer.ID, Name: textfmt.ClipBytes(offer.Name, 128), Description: textfmt.ClipBytes(offer.Description, 384),
			MarketName: textfmt.ClipBytes(offer.MarketName, 128), Downloads: offer.Downloads, Provenance: offer.Provenance,
			InstallState: offer.InstallState, NextAction: offer.NextAction, ZeroConfig: offer.ZeroConfig, ClientTier: offer.ClientTier,
			Problem: textfmt.ClipBytes(offer.Problem, 192), Blocker: offer.Blocker,
		})
		switch offer.NextAction {
		case extwire.OfferInstall, extwire.OfferConfigure, extwire.OfferLoad:
			result.Guidance = "The user can install, enable or configure a match in Settings › Extensions. After they confirm setup, recheck availability before continuing the original task."
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return proto.ErrorResult(proto.ToolErrorUnavailable, unavailable, 0)
	}
	return proto.TextResult(string(encoded), false)
}
