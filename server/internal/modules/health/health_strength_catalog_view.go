package health

import (
	"slices"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func strengthCatalogButton(e assistantwire.StrengthExercise, l i18n.Lang) wire.Component {
	label := "catalog_link"
	if e.CatalogKey != "" {
		label = "catalog_change"
	}
	return wire.Component{Type: "button", Title: strengthText(l, label), Action: &wire.Action{ID: "catalog_edit:" + e.ID}}
}

func strengthCatalogEditor(e assistantwire.StrengthExercise, l i18n.Lang) []wire.Component {
	matches := strengthCatalogCandidates(e)
	value := "choose"
	if _, ok := strengthCatalogByKey(e.CatalogKey); ok {
		value = e.CatalogKey
	} else if e.CatalogKey == "" && len(matches) == 1 {
		value = matches[0].key
	}
	field := wire.Component{Type: "field", Kind: "choice", Name: "catalog_key", Value: value,
		Label:   strengthText(l, "catalog_label"),
		Choices: []wire.Choice{{Value: "choose", Title: strengthText(l, "catalog_choose")}}}
	for _, entry := range matches {
		field.Choices = append(field.Choices, wire.Choice{
			Value: entry.key, Title: strengthText(l, "catalog_suggested", i18n.Args{"name": strengthText(l, "catalog_"+entry.key)}),
		})
	}
	for _, entry := range strengthCatalog {
		if !slices.ContainsFunc(matches, func(match strengthCatalogExercise) bool { return match.key == entry.key }) {
			field.Choices = append(field.Choices, wire.Choice{Value: entry.key, Title: strengthText(l, "catalog_"+entry.key)})
		}
	}
	items := []wire.Component{
		field,
		{Type: "button", Title: strengthText(l, "save"), Action: &wire.Action{ID: "catalog_save", Submit: true}},
		{Type: "button", Title: strengthText(l, "cancel"), Action: &wire.Action{ID: "catalog_cancel"}},
	}
	if e.CatalogKey != "" {
		items = append(items, wire.Component{Type: "button", Title: strengthText(l, "catalog_remove"),
			Action: &wire.Action{ID: "catalog_unlink"}})
	}
	return items
}
