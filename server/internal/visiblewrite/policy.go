package visiblewrite

import (
	"slices"
	"strings"
)

// ToolPolicy describes a single tool's or write route's visible-write boundary metadata.
// All fields are unexported and immutable after construction.
type ToolPolicy struct {
	toolName          string
	audience          Audience
	format            ContentFormat
	visibleTextFields []string
	defaultAutolinks  []string
}

// PolicyOption configures optional fields on a ToolPolicy constructed via NewToolPolicy.
type PolicyOption func(*ToolPolicy)

// WithFormat sets the content syntax of the tool's visible text fields.
func WithFormat(format ContentFormat) PolicyOption {
	return func(p *ToolPolicy) {
		if format.Valid() {
			p.format = format
		}
	}
}

// WithVisibleTextFields sets the argument JSON field paths carrying human-visible prose.
func WithVisibleTextFields(fields []string) PolicyOption {
	return func(p *ToolPolicy) {
		p.visibleTextFields = cleanUniqueStrings(fields)
	}
}

// WithDefaultAutolinks sets destination-platform autolink prefixes exempted for this tool by default.
func WithDefaultAutolinks(prefixes []string) PolicyOption {
	return func(p *ToolPolicy) {
		p.defaultAutolinks = cleanUniqueStrings(prefixes)
	}
}

// NewToolPolicy builds an immutable ToolPolicy for toolName and audience.
// Format defaults to FormatPlain when not supplied via WithFormat.
func NewToolPolicy(toolName string, audience Audience, opts ...PolicyOption) ToolPolicy {
	p := ToolPolicy{
		toolName: strings.TrimSpace(toolName),
		audience: audience,
		format:   FormatPlain,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&p)
		}
	}
	if !p.format.Valid() {
		p.format = FormatPlain
	}
	return p
}

// ToolName returns the canonical tool or route name.
func (p ToolPolicy) ToolName() string { return p.toolName }

// Audience returns the closed audience classification.
func (p ToolPolicy) Audience() Audience { return p.audience }

// Format returns the closed content format (defaults to FormatPlain).
func (p ToolPolicy) Format() ContentFormat {
	if !p.format.Valid() {
		return FormatPlain
	}
	return p.format
}

// VisibleTextFields returns a defensive copy of the declared visible text field paths.
func (p ToolPolicy) VisibleTextFields() []string { return slices.Clone(p.visibleTextFields) }

// DefaultAutolinks returns a defensive copy of the default platform autolink prefixes.
func (p ToolPolicy) DefaultAutolinks() []string { return slices.Clone(p.defaultAutolinks) }

// Valid reports whether p carries a non-empty tool name, valid audience, and valid format.
func (p ToolPolicy) Valid() bool {
	return p.toolName != "" && p.audience.Valid() && p.format.Valid()
}

func (p ToolPolicy) clone() ToolPolicy {
	return ToolPolicy{
		toolName:          p.toolName,
		audience:          p.audience,
		format:            p.Format(),
		visibleTextFields: slices.Clone(p.visibleTextFields),
		defaultAutolinks:  slices.Clone(p.defaultAutolinks),
	}
}

func cleanUniqueStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
