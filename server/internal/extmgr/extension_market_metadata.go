package extmgr

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/extension"
)

func (h *Manager) decorateMarketMetadata(ctx context.Context, v *ExtensionView, p *extension.Extension) {
	market := extension.FromMarket(p.Record.Origin)
	if p.Record.Source != extension.SourceInstalled || market == "" || h.marketsLoad(ctx) != nil {
		return
	}
	ms := h.marketsState()
	ms.mu.Lock()
	defer ms.mu.Unlock()
	s := ms.byID[market]
	if s == nil || s.index == nil || !marketVerified(s.rec) {
		return
	}
	for _, e := range s.index.Extensions {
		if e.Parsed == nil || e.Parsed.ID != p.Record.ID || p.Record.Origin != "market:"+market+"/"+e.Parsed.ID {
			continue
		}
		v.IconURL, v.Downloads, v.DownloadsUpdatedAt = e.IconURL, e.Downloads, s.index.DownloadsUpdatedAt
		if extension.ValidIconPath(e.Icon) {
			v.IconURL = ""
		}
		return
	}
}

// shadowedMarketOf returns the highest-priority registered market entry matching a non-market installed package.
func (h *Manager) shadowedMarketOf(ctx context.Context, p *extension.Extension) *ExtensionShadowedMarket {
	if p.Record.Source != extension.SourceInstalled || p.Record.Remote != nil || extension.FromMarket(p.Record.Origin) != "" {
		return nil
	}
	if h.marketsLoad(ctx) != nil {
		return nil
	}
	states := h.marketStates()
	slices.SortFunc(states, func(a, b *marketState) int {
		if c := cmp.Compare(marketShadowRank(a.rec), marketShadowRank(b.rec)); c != 0 {
			return c
		}
		return strings.Compare(a.rec.ID, b.rec.ID)
	})
	lang := h.contextLang(ctx)
	platform := extension.Platform()
	for _, s := range states {
		if s.index == nil || !marketVerified(s.rec) {
			continue
		}
		for i := range s.index.Extensions {
			e := &s.index.Extensions[i]
			if e.Parsed == nil || e.Parsed.ID != p.Record.ID {
				continue
			}
			if e.EngineProblem(h.build.Number) != nil || e.PackageFor(platform) == nil {
				continue
			}
			version := e.Parsed.Version
			return &ExtensionShadowedMarket{
				Market:     s.rec.ID,
				MarketName: marketName(lang, s.rec),
				Version:    version,
				Newer:      extension.NewerVersion(version, p.Record.Version),
			}
		}
	}
	return nil
}

func marketShadowRank(rec extension.MarketRecord) int {
	switch {
	case extension.IsOfficialMarket(rec.Spec):
		return 0
	case len(rec.TrustedKeys) > 0 || rec.Signature.State == extension.SigSigned:
		return 1
	default:
		return 2
	}
}
