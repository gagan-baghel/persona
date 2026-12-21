package extmgr

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

const maxTaskOffers = 100

type offerQuery struct {
	keyword, kind, category, client string
	caps                            extwire.UICapabilities
	state                           extwire.TaskOfferState
	zeroConfig                      *bool
	limit                           int
}

func (manager *Manager) DiscoverTaskOffers(ctx context.Context, query string, kind extwire.TaskOfferKind, state extwire.TaskOfferState, zeroConfig *bool, limit int) ([]extwire.TaskOffer, error) {
	if !manager.startedNow() || manager.extensions == nil || manager.extensions.loadFailed.Load() {
		return nil, errAssistantOffline
	}
	return manager.discover(ctx, offerQuery{keyword: query, kind: string(kind), state: state, zeroConfig: zeroConfig, limit: limit}), nil
}

func (manager *Manager) discover(ctx context.Context, query offerQuery) []extwire.TaskOffer {
	lang := manager.contextLang(ctx)
	query.keyword = strings.ToLower(strings.TrimSpace(query.keyword))
	snapshots, dormant, _ := manager.extensions.reg.CatalogSnapshots()
	installed := make(map[string]*extension.Extension, len(snapshots)+len(dormant))
	for _, current := range snapshots {
		installed[current.Record.ID] = current
	}
	for _, row := range dormant {
		installed[row.ID] = nil
	}
	lookup := func(id string) *extension.Extension { return installed[id] }
	matches := []extwire.TaskOffer{}
	markets := make(map[string]extension.MarketRecord)
	listed := make(map[string]CatalogItem)
	for _, market := range manager.marketStates() {
		markets[market.rec.ID] = market.rec
		if market.index == nil || !marketVerified(market.rec) {
			continue
		}
		for index := range market.index.Extensions {
			entry := &market.index.Extensions[index]
			manifest := entry.Parsed
			if current, exists := installed[manifest.ID]; exists && current == nil {
				continue
			}
			source := entry.VerifiedProvenance(market.rec)
			if !source.Valid() {
				continue
			}
			translations := entry.Translations()
			item, current := manager.catalogCandidate(lang, market, entry, translations, lookup)
			if current != nil {
				fromSource := item.FromThisMarket || current.Record.Source == extension.SourceBuiltin && item.Upgradable
				if fromSource && (item.RenameFrom == "" || listed[current.Record.ID].ID == "") {
					listed[current.Record.ID] = item
				}
				continue
			}
			offer := extwire.TaskOffer{ID: wireids.ExtensionID(item.ID), Name: item.Name, Description: item.Description, MarketID: extwire.MarketID(item.Market), MarketName: item.MarketName,
				Version: item.Version, IconURL: item.IconURL, Downloads: item.Downloads, Tags: item.Tags, Problem: item.Problem,
				Provenance: extwire.WebBundleProvenance(source.String()), InstallState: extwire.OfferAvailable, NextAction: extwire.OfferInstall}
			if item.Problem != "" {
				offer.InstallState, offer.NextAction = extwire.OfferIncompatible, ""
			}
			matches = query.add(matches, offer, manifest, translations, entry.Tags, false)
		}
	}
	for _, current := range snapshots {
		market := markets[extension.FromMarket(current.Record.Origin)]
		offer := manager.installedOffer(ctx, current, market, listed[current.Record.ID])
		matches = query.add(matches, offer, current.Manifest, current.L10n, current.Full.Tags, true)
	}
	slices.SortFunc(matches, compareOffers)
	return matches[:min(len(matches), cmp.Or(query.limit, maxTaskOffers), maxTaskOffers)]
}

func (manager *Manager) installedOffer(ctx context.Context, current *extension.Extension, market extension.MarketRecord, item CatalogItem) extwire.TaskOffer {
	lang := manager.contextLang(ctx)
	view := manager.extensions.summaryView(ctx, current)
	record := current.Record
	offer := extwire.TaskOffer{ID: wireids.ExtensionID(record.ID), Name: view.Name, Description: view.Description, InstalledVersion: record.Version,
		Version: record.Version, MarketID: extwire.MarketID(extension.FromMarket(record.Origin)), MarketName: marketName(lang, market),
		Tags: append([]string{}, current.L10n.Tags(lang, current.Full.Tags)...), Problem: view.Error,
		InstallState: extwire.OfferInstalledEnabled, Blocker: string(manager.extensions.capabilityBlocker(current, view.NodeStatus))}
	if current.Manifest == current.Full {
		offer.Contributes = view.Contributes
	}
	if source := record.VerifiedProvenance(market); source.Valid() {
		offer.Provenance = extwire.WebBundleProvenance(source.String())
	}
	if item.ID != "" {
		offer.MarketID, offer.MarketName, offer.IconURL, offer.Downloads = extwire.MarketID(item.Market), item.MarketName, item.IconURL, item.Downloads
		offer.Tags = item.Tags
		if item.Upgradable && item.Problem == "" {
			offer.InstallState, offer.Version = extwire.OfferUpgradable, item.Version
		}
	}
	switch {
	case current.Problem != "":
		offer.InstallState, offer.Problem = extwire.OfferIncompatible, current.ProblemText(lang)
	case !record.Enabled:
		offer.InstallState, offer.NextAction = extwire.OfferInstalledDisabled, extwire.OfferConfigure
	case view.Status == extensionNeedsSetup || offer.Blocker != "":
		offer.NextAction = extwire.OfferConfigure
	case view.Status == host.StateStopped:
		offer.NextAction = extwire.OfferLoad
	case view.Status == host.StateRunning:
		offer.NextAction = extwire.OfferUse
	}
	return offer
}

func (query offerQuery) add(matches []extwire.TaskOffer, offer extwire.TaskOffer, manifest *extension.Manifest, translations extension.Translations, tags []string, installed bool) []extwire.TaskOffer {
	if query.state != "" && query.state != offer.InstallState && !(query.state == "installed" && installed) {
		return matches
	}
	if query.client != "" && len(manifest.Clients) > 0 && !slices.Contains(manifest.Clients, query.client) {
		return matches
	}
	for _, category := range manifest.CatalogCategories() {
		offer.Categories = append(offer.Categories, string(category))
	}
	if query.category != "" && !slices.Contains(offer.Categories, query.category) {
		return matches
	}
	offer.Publisher, offer.Homepage, offer.Clients = manifest.Publisher, manifest.Homepage, manifest.Clients
	if offer.Contributes == nil {
		offer.Contributes = manifest.Contributions()
	}
	for _, member := range manifest.ExtensionPack {
		offer.Contributes["extension_pack"] = append(offer.Contributes["extension_pack"], member.ID)
	}
	pages := manifest.UIs()
	query.projectOfferUI(&offer, manifest, pages)
	if (query.client != "" || query.caps != "") && len(pages) > 0 && len(offer.Contributes) == 0 {
		return matches
	}
	kind := query.kind
	switch kind {
	case "tool":
		kind = "mcp_tools"
	case "skill":
		kind = "skills"
	}
	if kind != "" && len(offer.Contributes[kind]) == 0 {
		return matches
	}
	offer.MatchScore = query.relevance(offer, manifest, translations, tags, pages)
	if offer.MatchScore < 0 {
		return matches
	}
	offer.ZeroConfig = offer.InstallState != extwire.OfferIncompatible && manifest.ZeroConfig()
	if query.zeroConfig != nil && *query.zeroConfig != offer.ZeroConfig {
		return matches
	}
	return append(matches, offer)
}

func (query offerQuery) projectOfferUI(offer *extwire.TaskOffer, manifest *extension.Manifest, pages []extension.UIItem) {
	offer.ClientTier = extwire.OfferHeadless
	delete(offer.Contributes, "ui")
	for _, page := range pages {
		if query.client != "" || query.caps != "" {
			selected, ok := manifest.UIForCapabilities(pages, page, query.client, query.caps)
			if !ok || selected.ID != page.ID {
				continue
			}
		}
		offer.Contributes["ui"] = append(offer.Contributes["ui"], page.ID)
		if page.WebBundle.Tier != "" {
			offer.Contributes["web_bundle"] = append(offer.Contributes["web_bundle"], page.ID)
			offer.ClientTier = extwire.OfferWebBundle
		} else if offer.ClientTier == extwire.OfferHeadless {
			offer.ClientTier = extwire.OfferDeclarative
		}
	}
	if offer.NextAction == extwire.OfferUse && offer.ClientTier != extwire.OfferHeadless {
		offer.NextAction = extwire.OfferOpen
	}
}

func (query offerQuery) relevance(offer extwire.TaskOffer, manifest *extension.Manifest, translations extension.Translations, tags []string, pages []extension.UIItem) int {
	if query.keyword == "" {
		return 0
	}
	names := []string{offer.ID.String(), offer.Name, manifest.Name}
	for _, lang := range i18n.Langs {
		if text := translations[lang]; text != nil {
			names = append(names, text.Name)
		}
	}
	contains := func(word string) bool { return strings.Contains(strings.ToLower(word), query.keyword) }
	if slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, query.keyword) }) {
		return 3
	}
	if slices.ContainsFunc(names, contains) {
		return 2
	}
	if contains(manifest.Description) || contains(offer.Publisher) || slices.ContainsFunc(tags, contains) || slices.ContainsFunc(offer.Tags, contains) ||
		slices.ContainsFunc(offer.Categories, contains) || slices.ContainsFunc(translatedWords(translations), contains) {
		return 1
	}
	for point, ids := range offer.Contributes {
		if contains(point) || slices.ContainsFunc(ids, contains) {
			return 1
		}
	}
	for _, page := range pages {
		if !slices.Contains(offer.Contributes["ui"], page.ID) {
			continue
		}
		for _, lang := range i18n.Langs {
			if contains(page.Title) || contains(translations.UITitle(lang, page.ID, page.Title)) {
				return 1
			}
		}
	}
	for _, tool := range manifest.MCPTools() {
		if contains(tool.Description) {
			return 1
		}
	}
	return -1
}

func compareOffers(left, right extwire.TaskOffer) int {
	priority := func(offer extwire.TaskOffer) int {
		switch offer.NextAction {
		case extwire.OfferUse, extwire.OfferOpen:
			return 4
		case extwire.OfferLoad:
			return 3
		case extwire.OfferConfigure:
			return 2
		case extwire.OfferInstall:
			return 1
		}
		return 0
	}
	if order := cmp.Or(cmp.Compare(right.MatchScore, left.MatchScore), cmp.Compare(priority(right), priority(left))); order != 0 {
		return order
	}
	if official, other := left.Provenance == extwire.WebBundleOfficialSigned, right.Provenance == extwire.WebBundleOfficialSigned; official != other {
		if official {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(downloadCount(right.Downloads), downloadCount(left.Downloads)), cmp.Compare(left.ID, right.ID), cmp.Compare(left.MarketID, right.MarketID))
}
