package extension

import (
	"errors"
	"slices"

	"github.com/nwverse/persona/sdk/go/wire"
)

func downgrade18(view *View) {
	for name, page := range view.Pages {
		downgrade18(&page)
		view.Pages[name] = page
	}
	for index := range view.Sections {
		section := &view.Sections[index]
		section.Collapsible, section.Collapsed = wire.SectionFoldFlagDefault, wire.SectionFoldFlagDefault
		for itemIndex := range section.Items {
			item := &section.Items[itemIndex]
			item.Span = ""
			if item.Type == wire.ComponentField {
				item.Bind = ""
			}
		}
	}
	stripCopy := false
	for _, action := range Actions(view) {
		if action.Push != nil && action.Push.Presentation != "" {
			action.Push = pagePush(action.Push)
		}
		stripCopy = stripCopy || action.Copy != nil
	}
	if stripCopy {
		wire.StripCopyActions(view)
	}
}

func pagePush(push *Push) *Push {
	page := *push
	page.Presentation = ""
	return &page
}

func fitResultPush(result *ActionResult, version int) error {
	push := result.Push
	if push == nil || push.Presentation == "" {
		return nil
	}
	if !push.Presentation.Valid() {
		return errors.New("push: presentation must be page or sheet")
	}
	if version < 18 {
		result.Push = pagePush(push)
	}
	return nil
}

func hasSensitiveCopy(view *View) bool {
	for _, action := range Actions(view) {
		if action.Copy != nil && action.Copy.Sensitive {
			return true
		}
	}
	return false
}

func copyOnlyComponent(item *UIElem) bool {
	switch item.Type {
	case wire.ComponentButton, wire.ComponentSegmented:
		return item.Action != nil && item.Action.Copy != nil
	case wire.ComponentComposer:
		return len(item.Buttons) != 0 && !slices.ContainsFunc(item.Buttons, func(button wire.ComposerButton) bool {
			return button.Action.Copy == nil
		})
	}
	return false
}
