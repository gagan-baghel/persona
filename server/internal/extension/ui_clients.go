package extension

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
)

// The manifest distinguishes an omitted list from a present JSON null.
type clientPlatforms []string

func (c *clientPlatforms) UnmarshalJSON(raw []byte) error {
	if err := json.Unmarshal(raw, (*[]string)(c)); err != nil {
		return fmt.Errorf("clients: %w", err)
	}
	if *c == nil {
		return fmt.Errorf("clients must be an array")
	}
	return nil
}

func (c clientPlatforms) check(allowed []string) error {
	if c != nil && len(c) == 0 {
		return fmt.Errorf("must name at least one client platform")
	}
	for i, platform := range c {
		if !slices.Contains(allowed, platform) {
			return fmt.Errorf("%q is not one of %v", platform, allowed)
		}
		if slices.Contains(c[:i], platform) {
			return fmt.Errorf("lists %q twice", platform)
		}
	}
	return nil
}

type fallbackUIID struct{ value string }

func (id fallbackUIID) IsZero() bool { return id.value == "" }

func (id fallbackUIID) MarshalJSON() ([]byte, error) { return json.Marshal(id.value) }

func (id *fallbackUIID) UnmarshalJSON(raw []byte) error {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("fallback_ui: %w", err)
	}
	if !ValidID(value) {
		return fmt.Errorf("fallback_ui: %q is not a contribution ID", value)
	}
	id.value = value
	return nil
}

func (m *Manifest) checkUIClients(items []UIItem) error {
	allowed := []string(m.Clients)
	if allowed == nil {
		allowed = wire.Platforms
	}
	fallbacks := map[string]string{}
	for _, item := range items {
		if err := item.Clients.check(allowed); err != nil {
			return fmt.Errorf("%s clients: %w", item.ID, err)
		}
		target := item.FallbackUI.value
		if target == "" {
			continue
		}
		if !FullPage(item.Placement) || target == item.ID || !slices.ContainsFunc(items, func(u UIItem) bool {
			return u.ID == target && FullPage(u.Placement) && u.WebBundle.Tier == ""
		}) {
			return fmt.Errorf("%s fallback_ui: %q must link a full page to a different declarative full page in this extension", item.ID, target)
		}
		fallbacks[item.ID] = target
	}
	if len(fallbacks) == 0 {
		return nil
	}
	// A visited page either has a finished chain or is still on the current chain.
	visiting := map[string]bool{}
	var cyclic func(string) bool
	cyclic = func(id string) bool {
		if fallbacks[id] == "" {
			return false
		}
		if active, seen := visiting[id]; seen {
			return active
		}
		visiting[id] = true
		if cyclic(fallbacks[id]) {
			return true
		}
		visiting[id] = false
		return false
	}
	for _, item := range items {
		if cyclic(item.ID) {
			return fmt.Errorf("%s fallback_ui: cycle", item.ID)
		}
	}
	return nil
}

// UIFor selects the first supported page for a client without a capability declaration.
func (m *Manifest) UIFor(items []UIItem, item UIItem, platform string) (UIItem, bool) {
	return m.UIForCapabilities(items, item, platform, "")
}

func (m *Manifest) UIForCapabilities(items []UIItem, item UIItem, platform string, caps extwire.UICapabilities) (UIItem, bool) {
	return m.uiFor(items, item, platform, caps.SupportsWebBundle(platform))
}

// DeclarativeUIFor selects what the declarative UI and view-action routes can run.
func (m *Manifest) DeclarativeUIFor(items []UIItem, item UIItem, platform string) (UIItem, bool) {
	return m.uiFor(items, item, platform, false)
}

func (m *Manifest) uiFor(items []UIItem, item UIItem, platform string, webBundle bool) (UIItem, bool) {
	if platform != "" && m.Clients != nil && !slices.Contains(m.Clients, platform) {
		return UIItem{}, false
	}
	for (item.WebBundle.Tier != "" && !webBundle) || (platform != "" && item.Clients != nil && !slices.Contains(item.Clients, platform)) {
		target := item.FallbackUI.value
		if target == "" {
			return UIItem{}, false
		}
		i := slices.IndexFunc(items, func(u UIItem) bool { return u.ID == target })
		if i < 0 {
			return UIItem{}, false
		}
		item = items[i]
	}
	return item, true
}
