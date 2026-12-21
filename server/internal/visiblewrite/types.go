package visiblewrite

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

const (
	audienceInvalid uint8 = iota
	audienceReadOnly
	audienceMachineOrAdmin
	audienceOwnerInternal
	audienceHumanExternal
)

// Audience classifies who reads what a tool produces. It is strictly tool- or manifest-defined and
// never overridable by model-supplied arguments.
type Audience struct {
	value uint8
}

var (
	// AudienceReadOnly marks read-only tools that produce no external write.
	AudienceReadOnly = Audience{value: audienceReadOnly}
	// AudienceMachineOrAdmin marks machine, system, agent-orchestration, or admin mutations with no human-visible external prose.
	AudienceMachineOrAdmin = Audience{value: audienceMachineOrAdmin}
	// AudienceOwnerInternal marks owner-private notes, tasks, notifications, or views visible only to the owner.
	AudienceOwnerInternal = Audience{value: audienceOwnerInternal}
	// AudienceHumanExternal marks writes whose prose is visible to other people and observed by Persona's visible-write boundary.
	AudienceHumanExternal = Audience{value: audienceHumanExternal}
)

// AllAudiences returns every valid Audience value in canonical order.
func AllAudiences() []Audience {
	return []Audience{
		AudienceReadOnly,
		AudienceMachineOrAdmin,
		AudienceOwnerInternal,
		AudienceHumanExternal,
	}
}

// ParseAudience parses a wire audience name into a closed Audience value.
func ParseAudience(raw string) (Audience, bool) {
	switch strings.TrimSpace(raw) {
	case connectorwire.VisibleWriteAudienceReadOnly:
		return AudienceReadOnly, true
	case connectorwire.VisibleWriteAudienceMachineOrAdmin:
		return AudienceMachineOrAdmin, true
	case connectorwire.VisibleWriteAudienceOwnerInternal:
		return AudienceOwnerInternal, true
	case connectorwire.VisibleWriteAudienceHumanExternal:
		return AudienceHumanExternal, true
	default:
		return Audience{}, false
	}
}

// Valid reports whether a is one of the four declared Audience values.
func (a Audience) Valid() bool {
	return a.value >= audienceReadOnly && a.value <= audienceHumanExternal
}

// IsHumanExternal reports whether a represents content visible to external humans.
func (a Audience) IsHumanExternal() bool {
	return a.value == audienceHumanExternal
}

// String returns the canonical wire string for a, or "" when invalid.
func (a Audience) String() string {
	switch a.value {
	case audienceReadOnly:
		return connectorwire.VisibleWriteAudienceReadOnly
	case audienceMachineOrAdmin:
		return connectorwire.VisibleWriteAudienceMachineOrAdmin
	case audienceOwnerInternal:
		return connectorwire.VisibleWriteAudienceOwnerInternal
	case audienceHumanExternal:
		return connectorwire.VisibleWriteAudienceHumanExternal
	default:
		return ""
	}
}

// MarshalJSON encodes a as its canonical wire string.
func (a Audience) MarshalJSON() ([]byte, error) {
	if !a.Valid() {
		return nil, fmt.Errorf("visiblewrite: cannot marshal invalid Audience")
	}
	return json.Marshal(a.String())
}

// UnmarshalJSON decodes a closed wire Audience value.
func (a *Audience) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("visiblewrite: decode Audience: %w", err)
	}
	parsed, ok := ParseAudience(raw)
	if !ok {
		return fmt.Errorf("visiblewrite: unknown Audience %q", raw)
	}
	*a = parsed
	return nil
}

const (
	formatInvalid uint8 = iota
	formatPlain
	formatMarkdown
	formatHTML
	formatXMLFragment
)

// ContentFormat declares the markup syntax of visible text fields so delta extraction parses inline
// formatting, links, and tables accurately without false positives.
type ContentFormat struct {
	value uint8
}

var (
	// FormatPlain is plain text (default).
	FormatPlain = ContentFormat{value: formatPlain}
	// FormatMarkdown is Markdown prose.
	FormatMarkdown = ContentFormat{value: formatMarkdown}
	// FormatHTML is an HTML document or fragment.
	FormatHTML = ContentFormat{value: formatHTML}
	// FormatXMLFragment is a rich-text XML fragment (for example block replacement payloads).
	FormatXMLFragment = ContentFormat{value: formatXMLFragment}
)

// AllContentFormats returns every valid ContentFormat value in canonical order.
func AllContentFormats() []ContentFormat {
	return []ContentFormat{
		FormatPlain,
		FormatMarkdown,
		FormatHTML,
		FormatXMLFragment,
	}
}

// ParseContentFormat parses a wire format name into a closed ContentFormat value.
func ParseContentFormat(raw string) (ContentFormat, bool) {
	switch strings.TrimSpace(raw) {
	case connectorwire.VisibleWriteFormatPlain:
		return FormatPlain, true
	case connectorwire.VisibleWriteFormatMarkdown:
		return FormatMarkdown, true
	case connectorwire.VisibleWriteFormatHTML:
		return FormatHTML, true
	case connectorwire.VisibleWriteFormatXMLFragment:
		return FormatXMLFragment, true
	default:
		return ContentFormat{}, false
	}
}

// Valid reports whether f is one of the four declared ContentFormat values.
func (f ContentFormat) Valid() bool {
	return f.value >= formatPlain && f.value <= formatXMLFragment
}

// String returns the canonical wire string for f, or "" when invalid.
func (f ContentFormat) String() string {
	switch f.value {
	case formatPlain:
		return connectorwire.VisibleWriteFormatPlain
	case formatMarkdown:
		return connectorwire.VisibleWriteFormatMarkdown
	case formatHTML:
		return connectorwire.VisibleWriteFormatHTML
	case formatXMLFragment:
		return connectorwire.VisibleWriteFormatXMLFragment
	default:
		return ""
	}
}

// MarshalJSON encodes f as its canonical wire string.
func (f ContentFormat) MarshalJSON() ([]byte, error) {
	if !f.Valid() {
		return nil, fmt.Errorf("visiblewrite: cannot marshal invalid ContentFormat")
	}
	return json.Marshal(f.String())
}

// UnmarshalJSON decodes a closed wire ContentFormat value.
func (f *ContentFormat) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("visiblewrite: decode ContentFormat: %w", err)
	}
	parsed, ok := ParseContentFormat(raw)
	if !ok {
		return fmt.Errorf("visiblewrite: unknown ContentFormat %q", raw)
	}
	*f = parsed
	return nil
}
