package entityref

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Ref is a validated dual-channel entity reference separating human display fields from
// machine routing identifiers and provenance.
//
// Ref values are immutable and directly comparable. Always build them via NewRef,
// NewInternalKey, NewHumanReference, or json.Unmarshal.
type Ref struct {
	alias       string
	category    EntityKind
	displayName string
	displayURL  string
	machineKey  string
	roleCode    IDRole
	origin      ProvenanceSource
	scope       string
}

type refConfig struct {
	displayName string
	displayURL  string
	origin      ProvenanceSource
	hasOrigin   bool
	scope       string
}

// RefOption configures optional display and provenance fields on a Ref.
type RefOption func(*refConfig)

// WithDisplayName attaches a verified human-readable display name. Leading and trailing
// whitespace is trimmed; blank strings are treated as absent.
func WithDisplayName(name string) RefOption {
	return func(cfg *refConfig) {
		cfg.displayName = name
	}
}

// WithDisplayURL attaches a clickable http:// or https:// URL. Blank strings are treated as
// absent; unsafe schemes or control characters cause NewRef to fail closed.
func WithDisplayURL(rawURL string) RefOption {
	return func(cfg *refConfig) {
		cfg.displayURL = rawURL
	}
}

// WithProvenance records where the reference came from and its account/tenant/workspace scope.
func WithProvenance(source ProvenanceSource, scope string) RefOption {
	return func(cfg *refConfig) {
		cfg.origin = source
		cfg.hasOrigin = true
		cfg.scope = scope
	}
}

// NewRef constructs and validates a dual-channel entity reference.
// ref, kind, machineKey, and role are all required (fail-closed).
func NewRef(ref string, kind EntityKind, machineKey string, role IDRole, opts ...RefOption) (Ref, error) {
	alias, err := validateRefAlias(ref)
	if err != nil {
		return Ref{}, err
	}
	if !kind.Valid() {
		return Ref{}, errors.New("entityref: kind is required and must be valid")
	}
	key, err := validateRequiredToken("machine.id", machineKey)
	if err != nil {
		return Ref{}, err
	}
	if !role.Valid() {
		return Ref{}, errors.New("entityref: id_role is required and must be valid")
	}

	var cfg refConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	name := normalizeDisplayName(cfg.displayName)
	safeURL, err := validateDisplayURL(cfg.displayURL)
	if err != nil {
		return Ref{}, err
	}

	var origin ProvenanceSource
	var scope string
	if cfg.hasOrigin {
		if !cfg.origin.Valid() {
			return Ref{}, errors.New("entityref: provenance source must be valid")
		}
		origin = cfg.origin
		scope, err = validateOptionalSingleLine("provenance.scope", cfg.scope)
		if err != nil {
			return Ref{}, err
		}
	}

	return Ref{
		alias:       alias,
		category:    kind,
		displayName: name,
		displayURL:  safeURL,
		machineKey:  key,
		roleCode:    role,
		origin:      origin,
		scope:       scope,
	}, nil
}

// NewInternalKey constructs a Ref with id_role="internal_key".
func NewInternalKey(ref string, kind EntityKind, machineKey string, opts ...RefOption) (Ref, error) {
	return NewRef(ref, kind, machineKey, IDRoleInternalKey(), opts...)
}

// NewHumanReference constructs a Ref with id_role="human_reference".
func NewHumanReference(ref string, kind EntityKind, machineKey string, opts ...RefOption) (Ref, error) {
	return NewRef(ref, kind, machineKey, IDRoleHumanReference(), opts...)
}

// Valid reports whether r is a fully initialized, valid Ref.
func (r Ref) Valid() bool {
	return r.alias != "" && r.category.Valid() && r.machineKey != "" && r.roleCode.Valid() &&
		(r.origin.Valid() || r.scope == "")
}

// Ref returns the stable alias of the reference (wire key "ref").
func (r Ref) Ref() string { return r.alias }

// Kind returns the closed entity category (wire key "kind").
func (r Ref) Kind() EntityKind { return r.category }

// DisplayName returns the verified human display name, or "" when absent.
func (r Ref) DisplayName() string { return r.displayName }

// HasDisplayName reports whether a verified human display name is present.
func (r Ref) HasDisplayName() bool { return r.displayName != "" }

// DisplayURL returns the validated clickable URL, or "" when absent.
func (r Ref) DisplayURL() string { return r.displayURL }

// HasDisplayURL reports whether a validated clickable URL is present.
func (r Ref) HasDisplayURL() bool { return r.displayURL != "" }

// MachineKey returns the exact machine identifier (wire key "machine.id").
func (r Ref) MachineKey() string { return r.machineKey }

// Role returns the identifier role (wire key "id_role").
func (r Ref) Role() IDRole { return r.roleCode }

// ProvenanceSource returns the provenance subsystem, or the zero value when unset.
func (r Ref) ProvenanceSource() ProvenanceSource { return r.origin }

// HasProvenance reports whether provenance metadata was recorded on r.
func (r Ref) HasProvenance() bool { return r.origin.Valid() }

// ProvenanceScope returns the provenance account/tenant/workspace scope, or "" when unset.
func (r Ref) ProvenanceScope() string { return r.scope }

// ProjectHuman renders the display-first human representation of r:
//   - Name + URL: clickable Markdown link "[escapedName](escapedURL)".
//   - Name only: display name; for human_reference, appends "(machineKey)" only if machineKey
//     is not already contained in the name; for internal_key, never appends machineKey.
//   - URL only: "[<kind> <machineKey>](url)" for human_reference, "[unnamed <kind>](url)" for
//     internal_key.
//   - Neither name nor URL: "<kind> <machineKey>" for human_reference, and the explicit
//     anti-hallucination fallback "unnamed <kind>, id <machineKey>" for internal_key.
func (r Ref) ProjectHuman() string {
	if !r.Valid() {
		return ""
	}
	hasName := r.HasDisplayName()
	hasURL := r.HasDisplayURL()

	switch {
	case hasName && hasURL:
		return fmt.Sprintf("[%s](%s)", escapeMarkdownLabel(r.displayName), escapeMarkdownURL(r.displayURL))
	case hasName:
		escapedName := escapeMarkdownLabel(r.displayName)
		if r.roleCode.IsHumanReference() && !containsStandaloneToken(strings.ToLower(r.displayName), strings.ToLower(r.machineKey)) {
			return fmt.Sprintf("%s (%s)", escapedName, escapeMarkdownLabel(r.machineKey))
		}
		return escapedName
	case hasURL:
		if r.roleCode.IsHumanReference() {
			label := r.category.String() + " " + r.machineKey
			return fmt.Sprintf("[%s](%s)", escapeMarkdownLabel(label), escapeMarkdownURL(r.displayURL))
		}
		return fmt.Sprintf("[unnamed %s](%s)", r.category.String(), escapeMarkdownURL(r.displayURL))
	default:
		if r.roleCode.IsHumanReference() {
			return r.category.String() + " " + escapeMarkdownLabel(r.machineKey)
		}
		return fmt.Sprintf("unnamed %s, id %s", r.category.String(), escapeMarkdownLabel(r.machineKey))
	}
}

// ProjectContextLine renders a writing-context bullet that places human display first and
// omits opaque machine IDs so human-facing drafting does not copy raw internal keys into prose.
// As defense-in-depth, when an internal_key Ref has a display name or URL and its ref alias
// embeds the raw machine key, the ref metadata field is omitted.
func (r Ref) ProjectContextLine() string {
	if !r.Valid() {
		return ""
	}
	if r.roleCode.IsInternalKey() && (r.HasDisplayName() || r.HasDisplayURL()) &&
		strings.Contains(strings.ToLower(r.alias), strings.ToLower(r.machineKey)) {
		return fmt.Sprintf("- %s [kind=%s]", r.ProjectHuman(), r.category.String())
	}
	return fmt.Sprintf("- %s [ref=%s, kind=%s]", r.ProjectHuman(), r.alias, r.category.String())
}

// ProjectToolLine renders a tool-context bullet that still places human display first while
// isolating the exact machine identifier and provenance in structured trailing metadata.
func (r Ref) ProjectToolLine() string {
	if !r.Valid() {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- %s [ref=%s, kind=%s, id_role=%s, machine_id=%s",
		r.ProjectHuman(), r.alias, r.category.String(), r.roleCode.String(), formatMetadataValue(r.machineKey))
	if r.HasProvenance() {
		fmt.Fprintf(&b, ", source=%s", r.origin.String())
		if r.scope != "" {
			fmt.Fprintf(&b, ", scope=%s", formatMetadataValue(r.scope))
		}
	}
	b.WriteByte(']')
	return b.String()
}

// ProjectMachine renders deterministic compact JSON containing only machine-channel fields
// (ref, kind, machine, id_role, and optional provenance) for tool execution.
func (r Ref) ProjectMachine() string {
	if !r.Valid() {
		return ""
	}
	wire := wireMachineProjection{
		Alias:      r.alias,
		Category:   r.category,
		Machine:    wireMachine{Key: r.machineKey},
		RoleCode:   r.roleCode,
		Provenance: r.wireProvenance(),
	}
	raw, err := marshalCompactNoEscape(wire)
	if err != nil {
		return ""
	}
	return string(raw)
}

type wireDisplay struct {
	Name *string `json:"name"`
	URL  *string `json:"url"`
}

type wireMachine struct {
	Key string `json:"id"`
}

type wireProvenance struct {
	Origin ProvenanceSource `json:"source"`
	Scope  string           `json:"scope,omitempty"`
}

type wireRef struct {
	Alias      string          `json:"ref"`
	Category   EntityKind      `json:"kind"`
	Display    wireDisplay     `json:"display"`
	Machine    wireMachine     `json:"machine"`
	RoleCode   IDRole          `json:"id_role"`
	Provenance *wireProvenance `json:"provenance,omitempty"`
}

type wireMachineProjection struct {
	Alias      string          `json:"ref"`
	Category   EntityKind      `json:"kind"`
	Machine    wireMachine     `json:"machine"`
	RoleCode   IDRole          `json:"id_role"`
	Provenance *wireProvenance `json:"provenance,omitempty"`
}

func (r Ref) wireProvenance() *wireProvenance {
	if !r.origin.Valid() {
		return nil
	}
	return &wireProvenance{
		Origin: r.origin,
		Scope:  r.scope,
	}
}

// MarshalJSON encodes r into the dual-channel JSON wire contract with explicit JSON nulls for
// absent display.name and display.url.
func (r Ref) MarshalJSON() ([]byte, error) {
	if !r.Valid() {
		return nil, errors.New("entityref: cannot marshal invalid Ref")
	}
	var namePtr *string
	if r.displayName != "" {
		n := r.displayName
		namePtr = &n
	}
	var urlPtr *string
	if r.displayURL != "" {
		u := r.displayURL
		urlPtr = &u
	}
	return marshalCompactNoEscape(wireRef{
		Alias:      r.alias,
		Category:   r.category,
		Display:    wireDisplay{Name: namePtr, URL: urlPtr},
		Machine:    wireMachine{Key: r.machineKey},
		RoleCode:   r.roleCode,
		Provenance: r.wireProvenance(),
	})
}

// UnmarshalJSON decodes and validates a dual-channel JSON entity reference.
func (r *Ref) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("entityref: Ref cannot be null")
	}
	var wire wireRef
	if err := json.Unmarshal(trimmed, &wire); err != nil {
		return fmt.Errorf("entityref: decode Ref: %w", err)
	}
	var opts []RefOption
	if wire.Display.Name != nil {
		opts = append(opts, WithDisplayName(*wire.Display.Name))
	}
	if wire.Display.URL != nil {
		opts = append(opts, WithDisplayURL(*wire.Display.URL))
	}
	if wire.Provenance != nil {
		opts = append(opts, WithProvenance(wire.Provenance.Origin, wire.Provenance.Scope))
	}
	built, err := NewRef(wire.Alias, wire.Category, wire.Machine.Key, wire.RoleCode, opts...)
	if err != nil {
		return err
	}
	*r = built
	return nil
}

func validateRefAlias(raw string) (string, error) {
	trimmed, err := validateRequiredToken("ref", raw)
	if err != nil {
		return "", err
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) || r == ',' || r == '[' || r == ']' || r == '=' {
			return "", fmt.Errorf("entityref: ref contains forbidden whitespace or delimiter %q", r)
		}
	}
	return trimmed, nil
}

func validateRequiredToken(field, raw string) (string, error) {
	if containsControl(raw) {
		return "", fmt.Errorf("entityref: %s contains control characters", field)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("entityref: %s is required", field)
	}
	return trimmed, nil
}

func validateOptionalSingleLine(field, raw string) (string, error) {
	if containsControl(raw) {
		return "", fmt.Errorf("entityref: %s contains control characters", field)
	}
	return strings.TrimSpace(raw), nil
}

func normalizeDisplayName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Collapse control characters, Unicode line/paragraph separators, and whitespace runs into
	// single ASCII spaces so display names stay safe single-line labels.
	var b strings.Builder
	b.Grow(len(trimmed))
	prevSpace := false
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '\u2028' || r == '\u2029' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

func validateDisplayURL(raw string) (string, error) {
	if containsControl(raw) {
		return "", errors.New("entityref: display.url contains control characters")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", errors.New("entityref: display.url must not contain whitespace or control characters")
		}
		switch r {
		case '\\', '<', '>', '"', '`':
			return "", fmt.Errorf("entityref: display.url contains forbidden character %q", r)
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("entityref: invalid display.url: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("entityref: display.url scheme %q is not allowed (want http or https)", parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("entityref: display.url must include a non-empty host")
	}
	return trimmed, nil
}

func containsControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func formatMetadataValue(v string) string {
	for _, r := range v {
		if unicode.IsSpace(r) || r == ',' || r == '[' || r == ']' || r == '=' || r == '"' || r == '\\' {
			return strconv.Quote(v)
		}
	}
	return v
}

var markdownLabelReplacer = strings.NewReplacer(
	`\`, `\\`,
	`[`, `\[`,
	`]`, `\]`,
)

func escapeMarkdownLabel(label string) string {
	return markdownLabelReplacer.Replace(label)
}

var markdownURLReplacer = strings.NewReplacer(
	`\`, `%5C`,
	`(`, `%28`,
	`)`, `%29`,
)

func escapeMarkdownURL(rawURL string) string {
	return markdownURLReplacer.Replace(rawURL)
}

func marshalCompactNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func marshalIndentedNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
