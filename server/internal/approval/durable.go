package approval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// DurableVersion is the schema version of persisted prepared approval descriptors.
const DurableVersion = 1

// Executor families for durable manager-owned prepared approval cards (#21461).
const (
	FamilyExtConnector     = "extmgr.connector"
	FamilyExtSetting       = "extmgr.setting"
	FamilyExtSubscription  = "extmgr.subscription"
	FamilyAssistantSetting = "assistant.setting"
	FamilyExternalSources  = "assistant.external_sources"
	FamilyRepositoryAdd    = "assistant.repository_add"
	FamilyMessageSend      = "assistant.message_send"
	FamilyHubSetting       = "hub.setting"
)

var (
	// ErrContainsCredentials reports that a durable approval descriptor carried a
	// credential-named field and therefore must not be persisted.
	ErrContainsCredentials = errors.New("durable approval payload contains credentials")
	// ErrUnsupportedVersion reports that a persisted descriptor uses an unknown version.
	ErrUnsupportedVersion = errors.New("unsupported durable approval version")
	// ErrInvalidDurable reports a malformed or incomplete durable approval descriptor.
	ErrInvalidDurable = errors.New("invalid durable approval descriptor")
)

// Durable is a versioned, serializable description of one manager-owned prepared
// approval operation. It carries normalized arguments, origin identity, decision
// class, privacy/redaction flags, occurrence identity, idempotency token and
// expiry — never credentials and never in-process closures.
type Durable struct {
	version          int
	family           string
	toolName         string
	canonicalArgs    json.RawMessage
	meta             json.RawMessage
	machineID        string
	sessionID        string
	decisionClass    proto.DecisionClass
	private          bool
	redacted         bool
	interactionID    string
	idempotencyToken string
	replacement      string
	denied           string
	unanswered       string
	createdAt        time.Time
	expiresAt        time.Time
}

type durableWire struct {
	Version          int                 `json:"version"`
	Family           string              `json:"family"`
	ToolName         string              `json:"tool_name"`
	CanonicalArgs    json.RawMessage     `json:"canonical_args"`
	Meta             json.RawMessage     `json:"meta,omitempty"`
	MachineID        string              `json:"machine_id,omitempty"`
	SessionID        string              `json:"session_id,omitempty"`
	DecisionClass    proto.DecisionClass `json:"decision_class,omitempty"`
	Private          bool                `json:"private,omitempty"`
	Redacted         bool                `json:"redacted,omitempty"`
	InteractionID    string              `json:"interaction_id,omitempty"`
	IdempotencyToken string              `json:"idempotency_token,omitempty"`
	Replacement      string              `json:"replacement,omitempty"`
	ReplacementParts []string            `json:"replacement_parts,omitempty"`
	Denied           string              `json:"denied,omitempty"`
	Unanswered       string              `json:"unanswered,omitempty"`
	CreatedAt        time.Time           `json:"created_at,omitzero"`
	ExpiresAt        time.Time           `json:"expires_at,omitzero"`
}

// NewDurable constructs a validated, canonicalized durable operation descriptor.
// Empty args default to `{}`. Credential-named fields are rejected fail-closed.
func NewDurable(family, toolName string, args json.RawMessage) (Durable, error) {
	family = strings.TrimSpace(family)
	toolName = strings.TrimSpace(toolName)
	if family == "" || toolName == "" {
		return Durable{}, fmt.Errorf("%w: family and tool_name are required", ErrInvalidDurable)
	}
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	canonical, err := proto.CanonicalJSON(args)
	if err != nil {
		return Durable{}, fmt.Errorf("%w: canonicalize args: %v", ErrInvalidDurable, err)
	}
	if ContainsCredential(canonical) {
		return Durable{}, ErrContainsCredentials
	}
	return Durable{
		version:       DurableVersion,
		family:        family,
		toolName:      toolName,
		canonicalArgs: canonical,
	}, nil
}

// WithMeta attaches canonicalized, credential-free family verification metadata.
func (d Durable) WithMeta(meta any) (Durable, error) {
	if meta == nil {
		d.meta = nil
		return d, nil
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return Durable{}, fmt.Errorf("%w: marshal meta: %v", ErrInvalidDurable, err)
	}
	canonical, err := proto.CanonicalJSON(raw)
	if err != nil {
		return Durable{}, fmt.Errorf("%w: canonicalize meta: %v", ErrInvalidDurable, err)
	}
	if ContainsCredential(canonical) {
		return Durable{}, ErrContainsCredentials
	}
	d.meta = canonical
	return d, nil
}

// WithOrigin stamps the originating machine and conversation session.
func (d Durable) WithOrigin(machineID, sessionID string) Durable {
	d.machineID = machineID
	d.sessionID = sessionID
	return d
}

// WithPolicy stamps the decision class, privacy flag, and redaction flag.
func (d Durable) WithPolicy(class proto.DecisionClass, private, redacted bool) Durable {
	d.decisionClass = class
	d.private = private
	d.redacted = redacted
	return d
}

// WithOccurrence stamps the authoritative interaction ID and timestamps.
func (d Durable) WithOccurrence(interactionID string, createdAt, expiresAt time.Time) Durable {
	d.interactionID = interactionID
	d.createdAt = createdAt.UTC()
	d.expiresAt = expiresAt.UTC()
	return d
}

// WithIdempotencyToken stamps the unique idempotency token for this approval.
func (d Durable) WithIdempotencyToken(token string) Durable {
	d.idempotencyToken = strings.TrimSpace(token)
	return d
}

// WithOutcomeText stamps replacement scope and non-approval tool text.
func (d Durable) WithOutcomeText(replacement, denied, unanswered string) Durable {
	d.replacement = replacement
	d.denied = denied
	d.unanswered = unanswered
	return d
}

// WithExpiresAt returns a copy with an updated expiry timestamp.
func (d Durable) WithExpiresAt(expiresAt time.Time) Durable {
	d.expiresAt = expiresAt.UTC()
	return d
}

// Validate checks schema version, required identity fields, and credential safety.
func (d Durable) Validate() error {
	if d.version != DurableVersion {
		return fmt.Errorf("%w: %d", ErrUnsupportedVersion, d.version)
	}
	if strings.TrimSpace(d.family) == "" || strings.TrimSpace(d.toolName) == "" {
		return fmt.Errorf("%w: family and tool_name are required", ErrInvalidDurable)
	}
	if len(bytes.TrimSpace(d.canonicalArgs)) == 0 {
		return fmt.Errorf("%w: canonical_args is required", ErrInvalidDurable)
	}
	if ContainsCredential(d.canonicalArgs) {
		return ErrContainsCredentials
	}
	if len(bytes.TrimSpace(d.meta)) > 0 && ContainsCredential(d.meta) {
		return ErrContainsCredentials
	}
	return nil
}

func (d Durable) Version() int                       { return d.version }
func (d Durable) Family() string                     { return d.family }
func (d Durable) ToolName() string                   { return d.toolName }
func (d Durable) CanonicalArgs() json.RawMessage     { return bytes.Clone(d.canonicalArgs) }
func (d Durable) Meta() json.RawMessage              { return bytes.Clone(d.meta) }
func (d Durable) MachineID() string                  { return d.machineID }
func (d Durable) SessionID() string                  { return d.sessionID }
func (d Durable) DecisionClass() proto.DecisionClass { return d.decisionClass }
func (d Durable) Private() bool                      { return d.private }
func (d Durable) Redacted() bool                     { return d.redacted }
func (d Durable) InteractionID() string              { return d.interactionID }
func (d Durable) IdempotencyToken() string           { return d.idempotencyToken }
func (d Durable) Replacement() string                { return d.replacement }
func (d Durable) Denied() string                     { return d.denied }
func (d Durable) Unanswered() string                 { return d.unanswered }
func (d Durable) CreatedAt() time.Time               { return d.createdAt }
func (d Durable) ExpiresAt() time.Time               { return d.expiresAt }

// MarshalJSON encodes the durable descriptor after validating version and credential safety.
func (d Durable) MarshalJSON() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	w := durableWire{
		Version:          d.version,
		Family:           d.family,
		ToolName:         d.toolName,
		CanonicalArgs:    d.canonicalArgs,
		Meta:             d.meta,
		MachineID:        d.machineID,
		SessionID:        d.sessionID,
		DecisionClass:    d.decisionClass,
		Private:          d.private,
		Redacted:         d.redacted,
		InteractionID:    d.interactionID,
		IdempotencyToken: d.idempotencyToken,
		Denied:           d.denied,
		Unanswered:       d.unanswered,
		CreatedAt:        d.createdAt,
		ExpiresAt:        d.expiresAt,
	}
	if d.replacement != "" {
		// Replacement scopes use NUL ("\x00") separators, which PostgreSQL JSONB
		// rejects as SQLSTATE 22P05. Encode them as a JSON string slice so JSONB
		// stays valid and round-tripping restores the exact scope string.
		if strings.ContainsRune(d.replacement, '\x00') {
			w.ReplacementParts = strings.Split(d.replacement, "\x00")
		} else {
			w.Replacement = d.replacement
		}
	}
	return json.Marshal(w)
}

// UnmarshalJSON decodes a durable descriptor strictly, rejecting unknown fields,
// unsupported versions, malformed JSON payloads, and any credential-named fields.
func (d *Durable) UnmarshalJSON(data []byte) error {
	var w durableWire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidDurable, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("%w: trailing JSON data", ErrInvalidDurable)
	}
	if w.Version != DurableVersion {
		return fmt.Errorf("%w: %d", ErrUnsupportedVersion, w.Version)
	}
	if strings.TrimSpace(w.Family) == "" || strings.TrimSpace(w.ToolName) == "" {
		return fmt.Errorf("%w: family and tool_name are required", ErrInvalidDurable)
	}
	if len(bytes.TrimSpace(w.CanonicalArgs)) == 0 {
		return fmt.Errorf("%w: canonical_args is required", ErrInvalidDurable)
	}
	canonicalArgs, err := proto.CanonicalJSON(w.CanonicalArgs)
	if err != nil {
		return fmt.Errorf("%w: canonicalize args: %v", ErrInvalidDurable, err)
	}
	if ContainsCredential(canonicalArgs) {
		return ErrContainsCredentials
	}
	var canonicalMeta json.RawMessage
	if len(bytes.TrimSpace(w.Meta)) > 0 {
		canonicalMeta, err = proto.CanonicalJSON(w.Meta)
		if err != nil {
			return fmt.Errorf("%w: canonicalize meta: %v", ErrInvalidDurable, err)
		}
		if ContainsCredential(canonicalMeta) {
			return ErrContainsCredentials
		}
	}
	replacement := w.Replacement
	if len(w.ReplacementParts) > 0 {
		replacement = strings.Join(w.ReplacementParts, "\x00")
	}
	*d = Durable{
		version:          w.Version,
		family:           strings.TrimSpace(w.Family),
		toolName:         strings.TrimSpace(w.ToolName),
		canonicalArgs:    canonicalArgs,
		meta:             canonicalMeta,
		machineID:        w.MachineID,
		sessionID:        w.SessionID,
		decisionClass:    w.DecisionClass,
		private:          w.Private,
		redacted:         w.Redacted,
		interactionID:    w.InteractionID,
		idempotencyToken: strings.TrimSpace(w.IdempotencyToken),
		replacement:      replacement,
		denied:           w.Denied,
		unanswered:       w.Unanswered,
		createdAt:        w.CreatedAt.UTC(),
		expiresAt:        w.ExpiresAt.UTC(),
	}
	return nil
}

// ContainsCredential reports whether raw JSON contains any credential-named field.
// Structural non-secret identifier keys used by prepared approval tools are
// explicitly allowlisted in their narrow positions; all other secret-named keys
// fail closed.
func ContainsCredential(raw json.RawMessage) bool {
	if len(bytes.TrimSpace(raw)) == 0 {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return true // fail closed on unreadable JSON
	}
	return valueContainsCredential(v, "")
}

func valueContainsCredential(v any, parent string) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if isCredentialKey(k, parent) {
				return true
			}
			if valueContainsCredential(child, strings.ToLower(k)) {
				return true
			}
		}
	case []any:
		for _, elem := range x {
			if valueContainsCredential(elem, parent) {
				return true
			}
		}
	}
	return false
}

func isCredentialKey(key, parent string) bool {
	if !proto.SecretKey(key) {
		return false
	}
	switch strings.ToLower(key) {
	case "idempotency_key", "session_key", "session_id", "sender_key", "default_sender", "option_key":
		return false
	case "key":
		// "key" is a non-secret setting name at top level (persona_settings) or
		// a sender option identifier inside prep_options (message_send).
		return parent != "" && parent != "prep_options"
	default:
		return true
	}
}
