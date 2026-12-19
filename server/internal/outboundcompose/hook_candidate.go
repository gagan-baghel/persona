package outboundcompose

import (
	"strings"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// HookCandidate is one candidate returned by a domain-neutral outboundhook
// provider. Core treats provider text as untrusted: it is re-screened through the
// exact same authoritative visiblewrite airlock as a Core-generated candidate
// before adoption (see ScreenHookCandidate). Provider identity and model are
// anonymous metadata only.
type HookCandidate struct {
	text       string
	modelID    string
	providerID string
}

// NewHookCandidate builds an immutable HookCandidate.
func NewHookCandidate(text, modelID, providerID string) HookCandidate {
	return HookCandidate{
		text:       strings.TrimSpace(text),
		modelID:    strings.TrimSpace(modelID),
		providerID: strings.TrimSpace(providerID),
	}
}

func (c HookCandidate) Text() string       { return c.text }
func (c HookCandidate) ModelID() string    { return c.modelID }
func (c HookCandidate) ProviderID() string { return c.providerID }

// firstRejectCode returns the first closed diagnostic code when available, else
// the supplied fallback. It never includes diagnostic messages or candidate text.
func firstRejectCode(diags []visiblewrite.Diagnostic, fallback string) string {
	for _, d := range diags {
		if code := strings.TrimSpace(d.Code().String()); code != "" {
			return code
		}
	}
	return fallback
}

// SafeSlotLabel exposes the package-internal sanitized slot label for adapters
// building neutral wire slot metadata. It returns only a bounded display label;
// callers must still prefer structural kinds and never send raw target keys.
func SafeSlotLabel(slot visiblewrite.Slot) string {
	return safeSlotLabel(slot)
}
