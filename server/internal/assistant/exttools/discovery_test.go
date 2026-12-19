package exttools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type discoveryReader struct {
	queries []discoveryFilter
	offers  []extwire.TaskOffer
	err     error
}

func (reader *discoveryReader) DiscoverTaskOffers(_ context.Context, query string, kind extwire.TaskOfferKind, state extwire.TaskOfferState, zeroConfig *bool, limit int) ([]extwire.TaskOffer, error) {
	reader.queries = append(reader.queries, discoveryFilter{query, kind, state, zeroConfig, limit})
	return reader.offers, reader.err
}

func TestExtensionDiscoverFiltersAndResult(t *testing.T) {
	reader := &discoveryReader{}
	downloads := int64(42)
	offer := extwire.TaskOffer{ID: "weather", Name: "Weather", Description: strings.Repeat("forecast ", 400),
		MarketName: "Example", Downloads: &downloads, Provenance: extwire.WebBundleOfficialSigned,
		InstallState: extwire.OfferAvailable, NextAction: extwire.OfferInstall, ZeroConfig: true, ClientTier: extwire.OfferWebBundle,
		Tags: []string{"unneeded metadata"}}
	for range 12 {
		reader.offers = append(reader.offers, offer)
	}
	call := func(raw string) proto.ToolResult {
		return Discover(t.Context(), reader, json.RawMessage(raw))
	}
	result := call(`{"query":"weather","kind":"web_bundle","state":"available","zero_config":true,"limit":1000}`)
	var output struct {
		Offers   []extwire.TaskOffer `json:"offers"`
		Guidance string              `json:"guidance"`
	}
	text := result.Content[0].Text
	if result.IsError || json.Unmarshal([]byte(text), &output) != nil || len(output.Offers) != 8 || len(reader.queries) != 1 {
		t.Fatalf("discovery: %s", text)
	}
	query := reader.queries[0]
	if query.Query != "weather" || query.Kind != "web_bundle" || query.State != extwire.OfferAvailable || query.ZeroConfig == nil || !*query.ZeroConfig || query.Limit != 8 {
		t.Fatalf("filters: %+v", query)
	}
	got := output.Offers[0]
	if got.Provenance != offer.Provenance || got.InstallState != offer.InstallState || got.NextAction != offer.NextAction || !got.ZeroConfig ||
		got.ID != offer.ID || got.Name != offer.Name || got.ClientTier != offer.ClientTier || got.MarketName != offer.MarketName || got.Downloads == nil || *got.Downloads != downloads ||
		len(got.Description) > 512 || strings.Contains(text, "unneeded metadata") || !strings.Contains(output.Guidance, "Settings") {
		t.Fatalf("unexpected offer: %+v, guidance: %q", got, output.Guidance)
	}
	for _, raw := range []string{`{`, `null`, `{"limit":0}`, `{"limit":-1}`, `{"limit":1.5}`, `{"query":true}`, `{"state":"missing"}`, `{"zero_config":"false"}`, `{"install":true}`} {
		if result := call(raw); !result.IsError || len(reader.queries) != 1 {
			t.Errorf("invalid arguments reached discovery: %s: %+v", raw, result)
		}
	}
	reader.offers = nil
	if result := call(`{}`); result.IsError || !strings.Contains(result.Content[0].Text, `"offers":[]`) || reader.queries[1].Limit != 5 || reader.queries[1].ZeroConfig != nil {
		t.Fatalf("empty search: %+v", result)
	}
	reader.err = errors.New("internal market details")
	if result := call(`{}`); !result.IsError || result.ErrorKind != proto.ToolErrorUnavailable || strings.Contains(result.Content[0].Text, reader.err.Error()) {
		t.Fatalf("unavailable: %+v", result)
	}
}

func TestExtensionDiscoverSetupRequired(t *testing.T) {
	reader := &discoveryReader{offers: []extwire.TaskOffer{
		{ID: "calendar", InstallState: extwire.OfferInstalledDisabled, NextAction: extwire.OfferConfigure, Blocker: "disabled"},
		{ID: "other", InstallState: extwire.OfferIncompatible, Problem: "not supported"},
	}}
	result := Discover(t.Context(), reader, json.RawMessage(`{"state":"installed","zero_config":false,"limit":1}`))
	var output struct {
		Offers []discoveryOffer `json:"offers"`
	}
	text := result.Content[0].Text
	if result.IsError || json.Unmarshal([]byte(text), &output) != nil || len(output.Offers) != 1 || len(reader.queries) != 1 {
		t.Fatalf("discovery: %s", text)
	}
	query, got := reader.queries[0], output.Offers[0]
	if query.State != "installed" || query.ZeroConfig == nil || *query.ZeroConfig || query.Limit != 1 || got.Blocker != "disabled" ||
		got.InstallState != extwire.OfferInstalledDisabled || got.NextAction != extwire.OfferConfigure || !strings.Contains(text, `"zero_config":false`) ||
		!strings.Contains(text, "Settings › Extensions") {
		t.Fatalf("filters: %+v, result: %s", query, text)
	}
}
