package health

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func catalogAccess(r *http.Request) bool {
	role, one := singleRole(r)
	return one && role == "full" && r.Header.Get(assistantwire.ExtensionHeader) == "" &&
		r.Header.Get(assistantwire.HealthCatalogHeader) == "1"
}

func (s *Service) healthCatalogMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !catalogAccess(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if s.catalog == nil || !s.h.StrengthAtlasEnabled(r.Context()) {
		http.NotFound(w, r)
		return
	}
	pack, ref := s.catalog.openMedia(r.PathValue("token"), time.Now())
	if pack == nil {
		http.NotFound(w, r)
		return
	}
	data, _, err := s.catalog.image(pack, ref)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("Content-Disposition", "inline")
	_, _ = w.Write(data)
}

func catalogButton(l i18n.Lang, label, action string, args ...i18n.Args) wire.Component {
	return wire.Component{Type: wire.ComponentButton, Title: strengthText(l, "offline_"+label, args...), Action: &wire.Action{ID: "offline_" + action}}
}

func catalogText(l i18n.Lang, key string, args ...i18n.Args) wire.Component {
	return wire.Component{Type: wire.ComponentText, Text: strengthText(l, "offline_"+key, args...)}
}

func (c *offlineCatalog) controls(l i18n.Lang, pack *installedCatalog, phase string, lowDisk bool) wire.Section {
	size := i18n.Args{"size": fmt.Sprintf("%.2f", float64(c.release.downloadBytes)/1e6)}
	items := []wire.Component{catalogText(l, "storage")}
	switch phase {
	case catalogMissing:
		items = append(items, catalogButton(l, "download", "install", size))
	case catalogDownloading, catalogVerifying:
		items = append(items, catalogText(l, phase), catalogButton(l, "cancel", "cancel"))
	case catalogInstalled:
		items = append(items, catalogText(l, "installed"))
	case catalogUpdate:
		items = append(items, catalogText(l, "update"), catalogButton(l, "download_update", "install", size))
	case catalogFailed:
		key := "failed"
		switch {
		case lowDisk:
			key = "disk"
		case pack != nil:
			key = "update_failed"
		}
		items = append(items, catalogText(l, key), catalogButton(l, "download", "install", size))
	}
	if (pack != nil || phase == catalogFailed) && phase != catalogDownloading && phase != catalogVerifying {
		remove := catalogButton(l, "remove", "remove")
		remove.Role = wire.ButtonRoleDestructive
		remove.Action.Confirm = strengthText(l, "offline_remove_confirm")
		items = append(items, remove)
	}
	return wire.Section{Title: strengthText(l, "offline_title"), Items: items}
}

func (c *offlineCatalog) addDetail(view *wire.View, p strengthPageState, l i18n.Lang, version int, pack *installedCatalog, key string) {
	entry, matched := catalogExercise{}, false
	if pack != nil {
		entry, matched = pack.entries[pack.matches[key]]
	}
	overview := catalogButton(l, "title", "overview")
	overview.Action.Push = &wire.Push{State: `{"page":"strength.overview"}`, Title: strengthText(l, "title")}
	view.Sections[1].Items = append(view.Sections[1].Items, overview)
	if !matched {
		return
	}
	items := c.demonstration(view, l, version, pack, entry)
	if equipment := entry.Equipment; equipment != "" {
		switch equipment {
		case "barbell", "cable", "dumbbell", "machine":
			equipment = strengthText(l, "offline_equipment_"+equipment)
		}
		items = append(items, catalogText(l, "equipment", i18n.Args{"equipment": equipment}))
	}
	if len(entry.Instructions) != 0 {
		if version >= 15 {
			view.Model.AdditionalProperties["offline_steps"] = json.RawMessage("false")
			items = append(items, catalogPills(l, "offline_steps", "steps", "hide_steps", "show_steps", "false", "true"))
			visible := wire.BindableBoolean(`{"$expr":["get","offline_steps"]}`)
			for i, step := range entry.Instructions {
				items = append(items, wire.Component{Type: wire.ComponentText, Text: strconv.Itoa(i+1) + ". " + step, Visible: &visible})
			}
		} else {
			items = append(items, catalogButton(l, "show_steps", "steps_show"))
			if p.OfflineSteps {
				items[len(items)-1] = catalogButton(l, "hide_steps", "steps_hide")
				for i, step := range entry.Instructions {
					items = append(items, wire.Component{Type: wire.ComponentText, Text: strconv.Itoa(i+1) + ". " + step})
				}
			}
		}
	}
	// Personal equipment settings are always the first section.
	demo := wire.Section{Title: strengthText(l, "offline_demo"), Items: items}
	view.Sections = slices.Insert(view.Sections, 1, demo)
}

func catalogPills(l i18n.Lang, bind, label, first, second, firstValue, secondValue string) wire.Component {
	return wire.Component{
		Type: wire.ComponentControlBar, Kind: "pills", Bind: bind, Label: strengthText(l, "offline_"+label),
		Options: []wire.ControlBarOption{
			{Label: strengthText(l, "offline_"+first), Value: json.RawMessage(firstValue)},
			{Label: strengthText(l, "offline_"+second), Value: json.RawMessage(secondValue)},
		},
	}
}

func (c *offlineCatalog) demonstration(view *wire.View, l i18n.Lang, version int, pack *installedCatalog, entry catalogExercise) []wire.Component {
	if version < 15 {
		return nil
	}
	view.Model = &wire.DataModel{AdditionalProperties: wire.ExtraJSON{}}
	if len(entry.Images) != 2 {
		return nil
	}
	refs := [2]string{entry.Images[0], entry.Images[1]}
	switch entry.ID {
	case "Standing_Low-Pulley_Deltoid_Raise", "Butterfly", "V-Bar_Pulldown", "Close-Grip_Barbell_Bench_Press":
		// These entries put the written starting position in the second photo.
		refs[0], refs[1] = refs[1], refs[0]
	}
	items := []wire.Component{catalogPills(l, "offline_frame", "position", "start", "finish", "0", "1")}
	for i, name := range []string{"start", "finish"} {
		_, dimensions, err := c.image(pack, refs[i])
		if err != nil {
			return nil
		}
		visible := wire.BindableBoolean(`{"$expr":["eq",["get","offline_frame"],` + strconv.Itoa(i) + `]}`)
		label := strengthText(l, "offline_"+name)
		items = append(items, wire.Component{
			Type: wire.ComponentImage, Src: &wire.ImageSource{Ref: refs[i], Width: dimensions.Width, Height: dimensions.Height},
			Key: "offline_" + name, Alt: label, Aspect: wire.ImageAspectAuto, Fit: wire.ImageFitFit, Visible: &visible,
		})
	}
	view.Model.AdditionalProperties["offline_frame"] = json.RawMessage("0")
	return items
}

// The fitter only accepts ref. Replace those module-generated refs with authenticated paths after fitting.
func (c *offlineCatalog) resolveMedia(view *wire.View, pack *installedCatalog) {
	now := time.Now()
	for i := range view.Sections {
		for j := range view.Sections[i].Items {
			item := &view.Sections[i].Items[j]
			if item.Type != wire.ComponentImage || item.Src == nil || (item.Key != "offline_start" && item.Key != "offline_finish") {
				continue
			}
			if token := c.signMedia(pack, item.Src.Ref, now); token != "" {
				item.Src.Ref = ""
				item.Src.Path = assistantwire.HealthCatalogMediaPrefix + token
			} else {
				*item = wire.Component{Type: wire.ComponentText, Text: item.Alt, Visible: item.Visible}
			}
		}
	}
}
