package views

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Web Overview cards for Dashboards (#13020, #24378; docs/assistant/dashboards.md):
// a kept page with on_overview has an overview_card place id `g_` + the page id's 16 hex digits, opening the page
// (`pg_<hex>`). Places are listed only when the client passes `?pages_overview=1` on GET /api/v1/extensions/-/ui.
// POST /api/v1/extensions/-pages/-/ui/g_<hex> draws a watch page's title and `persona.watch` section alone (capping a
// table display at its first 5 rows), or a non-watch page's bounded read-only root View with its fallback and the
// server-recorded content time.

const OverviewTableRows = 5

var overviewIDPattern = lazyre.New(`^g_[0-9a-f]{16}$`)

// OverviewCardID maps a page id `pg_<16 hex>` to its Overview card id `g_<16 hex>`.
func OverviewCardID(pageID string) string {
	if hex, ok := strings.CutPrefix(pageID, "pg_"); ok {
		return "g_" + hex
	}
	return ""
}

// pageIDFromOverview maps an Overview card id `g_<16 hex>` to its page id `pg_<16 hex>`.
func pageIDFromOverview(gid string) string {
	if hex, ok := strings.CutPrefix(gid, "g_"); ok {
		return "pg_" + hex
	}
	return ""
}

// pageOverviewPlace is the overview_card place listed for kept page p when on_overview is on.
func pageOverviewPlace(p db.AssistantPageRow) extmgr.UIPlace {
	return extmgr.UIPlace{
		Extension:     extmgr.PagesExtension,
		ExtensionName: "Persona",
		ID:            OverviewCardID(p.ID),
		Title:         p.Title,
		Placement:     "overview_card",
		Size:          extension.SizeCompact,
		Opens:         p.ID,
	}
}

// overviewCard answers POST /api/v1/extensions/-pages/-/ui/g_<hex>: a watch section alone (tables capped to
// OverviewTableRows rows), or a non-watch page's read-only compact root projection. Both are read-only.
func (r *pageRequest) overviewCard(ctx context.Context, gid string) (extension.ActionResult, error) {
	if r.in.Action != "" {
		return extension.ActionResult{}, pagesRefusal(http.StatusBadRequest, "bad_request", "bad_action")
	}
	pid := pageIDFromOverview(gid)
	p, err := r.st.AssistantPage(ctx, pid)
	if errors.Is(err, db.ErrAssistantPageNotFound) || err == nil && (p.Status != db.AssistantPageActive || !p.OnOverview) {
		return extension.ActionResult{}, pagesRefusal(http.StatusNotFound, "not_found", "not_found")
	}
	if err != nil {
		return extension.ActionResult{}, err
	}
	if len(p.Watch) == 0 {
		return r.overviewRootCard(p, gid)
	}
	watch, err := wire.ParsePageWatch(p.Watch)
	if err != nil {
		v := drawBrokenPage(p, r.l)
		if err := r.fitSlot(&v, "overview_card"); err != nil {
			return extension.ActionResult{}, err
		}
		return extension.ActionResult{View: &v}, nil
	}
	rows, err := r.st.AssistantPageReadings(ctx, p.ID, db.AssistantPageReadingsKept)
	if err != nil {
		return extension.ActionResult{}, err
	}
	v := wire.View{
		Title: p.Title,
		Sections: []wire.Section{
			drawWatchSection(watch, parseWatchReadings(watch, rows), r.l, r.loc, r.now, OverviewTableRows),
		},
	}
	if err := r.fitSlot(&v, "overview_card"); err != nil {
		r.s.host.Logf("assistant pages: overview card %s does not fit UI version %d: %v", gid, r.version, err)
		v = drawBrokenPage(p, r.l)
		if err := r.fitSlot(&v, "overview_card"); err != nil {
			return extension.ActionResult{}, err
		}
	}
	return extension.ActionResult{View: &v}, nil
}

// overviewRootCard draws a non-watch page's stored root View. A legacy or otherwise invalid root uses the same broken
// page fallback as the full Dashboard; a valid root that an older client cannot fit degrades to its plain-text fallback.
func (r *pageRequest) overviewRootCard(p *db.AssistantPageRow, gid string) (extension.ActionResult, error) {
	root, err := wire.ParseStoredAgentPage(p.View)
	if err != nil {
		fallback := pageWord(r.l, "broken_title") + "\n" + pageWord(r.l, "broken_detail")
		v := drawBrokenPage(p, r.l)
		v.Fallback = fallback
		r.addOverviewTimestamp(&v, p)
		if err := r.fitSlot(&v, "overview_card"); err != nil {
			return extension.ActionResult{}, err
		}
		v.Fallback = fallback
		return extension.ActionResult{View: &v}, nil
	}
	return r.overviewRootFit(p, root, gid)
}

func (r *pageRequest) overviewRootFit(p *db.AssistantPageRow, root *wire.View, gid string) (extension.ActionResult, error) {
	v := r.overviewRootProjection(p, root)
	slot, _ := extension.Slot("overview_card")
	dropped, fitErr := extension.Fit(&v, slot, r.version, r.l)
	if fitErr != nil || overviewNeedsTextFallback(dropped, &v, pageTime(r.l, r.loc, r.now, p.ContentAt, "updated")) {
		if fitErr != nil {
			r.s.host.Logf("assistant pages: overview card %s does not fit UI version %d: %v", gid, r.version, fitErr)
		}
		v = r.overviewTextProjection(p, root.Fallback)
		if err := r.fitSlot(&v, "overview_card"); err != nil {
			return extension.ActionResult{}, err
		}
	}
	v.Fallback = root.Fallback
	return extension.ActionResult{View: &v}, nil
}

func overviewNeedsTextFallback(dropped []string, v *wire.View, timestamp string) bool {
	return overviewDroppedContent(dropped) || !overviewHasMeaningfulContent(v, timestamp)
}

func overviewDroppedContent(dropped []string) bool {
	for _, typ := range dropped {
		if _, component := wire.ComponentSince[typ]; component {
			return true
		}
	}
	return false
}

// overviewHasMeaningfulContent says whether a fitted card retains anything beyond the hub timestamp. Older clients may
// remove component keys, so the timestamp's text and style identify it as well.
func overviewHasMeaningfulContent(v *wire.View, timestamp string) bool {
	for _, sec := range v.Sections {
		for _, item := range sec.Items {
			if item.Type == wire.ComponentText && item.Style == "caption" && item.Text == timestamp {
				continue
			}
			return true
		}
	}
	return false
}

// overviewRootProjection keeps at most two read-only root sections and reserves one of the compact slot's twelve items
// for the hub-owned content timestamp. Detail pages, refresh timers and every model-owned action stay off Overview.
func (r *pageRequest) overviewRootProjection(p *db.AssistantPageRow, root *wire.View) wire.View {
	v := wire.View{Title: p.Title, Fallback: root.Fallback}
	remaining := extension.CompactItems - 1
	for _, sec := range root.Sections {
		if len(v.Sections) == extension.CompactSections {
			break
		}
		readOnly, ok := readOnlySection(sec)
		if !ok {
			continue
		}
		projected := readOnly
		projected.Items = nil
		for _, item := range readOnly.Items {
			cost := 1 + max(len(item.Tiles)-1, 0)
			if cost > remaining {
				continue
			}
			projected.Items = append(projected.Items, item)
			remaining -= cost
		}
		if len(projected.Items) > 0 {
			v.Sections = append(v.Sections, projected)
		}
	}
	if len(v.Sections) == 0 {
		v.Sections = append(v.Sections, wire.Section{Key: "persona.overview", Items: []wire.Component{{
			Type: wire.ComponentText, Key: "persona.summary", Text: root.Fallback, Style: wire.TextStyleSecondary,
		}}})
	}
	r.addOverviewTimestamp(&v, p)
	return v
}

// overviewTextProjection is the deterministic last resort for a valid root whose rich components do not fit the
// requesting client's UI version. It still carries the stored fallback and the content's server-recorded timestamp.
func (r *pageRequest) overviewTextProjection(p *db.AssistantPageRow, fallback string) wire.View {
	return wire.View{Title: p.Title, Fallback: fallback, Sections: []wire.Section{{Key: "persona.overview", Items: []wire.Component{
		{Type: wire.ComponentText, Key: "persona.summary", Text: fallback, Style: wire.TextStyleSecondary},
		{Type: wire.ComponentText, Key: "persona.updated", Text: pageTime(r.l, r.loc, r.now, p.ContentAt, "updated"), Style: "caption"},
	}}}}
}

func (r *pageRequest) addOverviewTimestamp(v *wire.View, p *db.AssistantPageRow) {
	sec := &v.Sections[len(v.Sections)-1]
	key := "persona.updated"
	for {
		used := false
		for _, sec := range v.Sections {
			for _, item := range sec.Items {
				if item.Key == key {
					used = true
					break
				}
				for _, tile := range item.Tiles {
					if tile.Key == key {
						used = true
						break
					}
				}
				if used {
					break
				}
			}
			if used {
				break
			}
		}
		if !used {
			break
		}
		key += "."
	}
	sec.Items = append(sec.Items, wire.Component{
		Type: wire.ComponentText, Key: key, Text: pageTime(r.l, r.loc, r.now, p.ContentAt, "updated"), Style: "caption",
	})
}
