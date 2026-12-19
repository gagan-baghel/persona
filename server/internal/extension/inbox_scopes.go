package extension

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/nwverse/persona/sdk/go/wire"
)

// Inbox scopes (docs/assistant/inbox.md "Channels and scopes"): an extension offers named sets of connector channels
// the user can narrow the Inbox to. The manager asks it which scopes it has and what each covers
// (inbox_scope.list, inbox_scope.channels) and filters the list itself: the provider is never handed an item.

func init() {
	Points["inbox_scopes"] = Point{
		Name: "inbox_scopes", Namespace: "inbox_scope", Version: 1, NeedsRPC: true,
		Item: func(raw json.RawMessage) (string, error) {
			var item wire.InboxScopeItem
			if err := strict(raw, &item); err != nil {
				return "", err
			}
			if !ValidID(item.ID.String()) {
				return "", fmt.Errorf("inbox_scopes: invalid id %q", item.ID)
			}
			if !shortText(item.Name, 40) {
				return "", fmt.Errorf("inbox_scopes %s: name must have 1 to 40 characters of plain text", item.ID)
			}
			return item.ID.String(), nil
		},
	}
	catalogItemTypes["inbox_scopes"] = reflect.TypeFor[wire.InboxScopeItem]()
}

// InboxScopes lists the Inbox scope providers declared by the extension.
func (m *Manifest) InboxScopes() []wire.InboxScopeItem {
	var items []wire.InboxScopeItem
	_ = json.Unmarshal(m.Contributes["inbox_scopes"], &items)
	return items
}
