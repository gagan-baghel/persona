package factbooks

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Bounds of the assistant.factbooks setting. These mirror the rulebook setting's scale and the extension contract.
const (
	// MaxBooks is how many managed factbooks the setting holds.
	MaxBooks = 16
	// MaxTitleBytes bounds a book's owner-facing title.
	MaxTitleBytes = 120
	// MaxDescriptionBytes bounds a book's description.
	MaxDescriptionBytes = 2000
	// MaxAllowedExtensions bounds the per-book extension allowlist size.
	MaxAllowedExtensions = 32
)

// SlugPattern is a factbook slug, isomorphic to a managed rulebook slug: lowercase letters and digits, separated by
// "-" or "_", starting with a letter or digit, at most 64 characters. A slug is never a path.
var SlugPattern = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ExtensionIDPattern matches the extension identifiers the extension manager registers (the manifest ID shape,
// ^[a-z0-9][a-z0-9_-]{0,31}$, with headroom for registry-assigned ids).
var ExtensionIDPattern = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,127}$`)

// CleanConfigs checks the setting's value and fills its defaults: each slug once and valid, the title defaulting to
// the slug, trimmed text and a trimmed, de-duplicated extension allowlist, at most MaxBooks books.
func CleanConfigs(in []assistantwire.FactbookConfig) ([]assistantwire.FactbookConfig, error) {
	if len(in) > MaxBooks {
		return nil, fmt.Errorf("at most %d factbooks", MaxBooks)
	}
	out := make([]assistantwire.FactbookConfig, 0, len(in))
	seen := map[string]bool{}
	for _, c := range in {
		c.Slug = strings.TrimSpace(c.Slug)
		c.Title = strings.TrimSpace(c.Title)
		if c.Title == "" {
			c.Title = c.Slug
		}
		c.Description = strings.TrimSpace(c.Description)
		c.AllowedExtensions = cleanExtensionIDs(c.AllowedExtensions)
		if err := ValidateConfig(c); err != nil {
			return nil, err
		}
		if seen[c.Slug] {
			return nil, fmt.Errorf("factbook %q is listed twice", c.Slug)
		}
		seen[c.Slug] = true
		out = append(out, c)
	}
	return out, nil
}

// ValidateConfig checks one saved factbook configuration.
func ValidateConfig(c assistantwire.FactbookConfig) error {
	if !SlugPattern.MatchString(c.Slug) {
		return fmt.Errorf("factbook slug %q must be lowercase letters, digits, - or _ (at most 64)", c.Slug)
	}
	if c.Title == "" || len(c.Title) > MaxTitleBytes {
		return fmt.Errorf("factbook %q: a title of at most %d bytes", c.Slug, MaxTitleBytes)
	}
	if len(c.Description) > MaxDescriptionBytes {
		return fmt.Errorf("factbook %q: a description of at most %d bytes", c.Slug, MaxDescriptionBytes)
	}
	if !slices.Contains([]string{"", "system", "assistant", "any"}, c.Scope.Executor) ||
		c.Scope.Executor == "any" && !c.Scope.Personal {
		return fmt.Errorf("factbook %q: scope executor is system, assistant or any (any needs personal)", c.Slug)
	}
	if len(c.AllowedExtensions) > MaxAllowedExtensions {
		return fmt.Errorf("factbook %q: at most %d allowed extensions", c.Slug, MaxAllowedExtensions)
	}
	seen := map[string]bool{}
	for _, id := range c.AllowedExtensions {
		if !ExtensionIDPattern.MatchString(id) {
			return fmt.Errorf("factbook %q: allowed extension id %q is invalid", c.Slug, id)
		}
		if seen[id] {
			return fmt.Errorf("factbook %q: allowed extension %q is listed twice", c.Slug, id)
		}
		seen[id] = true
	}
	return nil
}

// cleanExtensionIDs trims and drops empty allowlist entries; duplicates are rejected by ValidateConfig so a saved
// list never silently narrows or widens the policy.
func cleanExtensionIDs(in []string) []string {
	out := make([]string, 0, len(in))
	for _, id := range in {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// SelfWriteAllowed reports whether extensionID may self-write the book: the owner explicitly enabled extension
// self-writes and, when an allowlist is configured, the extension is on it. The caller has already established a
// non-empty authenticated extension identity and verified the extension's live assistant.entries.write grant.
func SelfWriteAllowed(cfg assistantwire.FactbookConfig, extensionID string) bool {
	if !cfg.ExtensionSelfWrite || extensionID == "" {
		return false
	}
	if len(cfg.AllowedExtensions) == 0 {
		return true
	}
	return slices.Contains(cfg.AllowedExtensions, extensionID)
}
