package entityref

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// IDRole classifies whether a machine identifier is an opaque internal key or a natural
// human-facing reference. The zero value is invalid (fail-closed).
type IDRole struct{ value uint8 }

const (
	idRoleUnset          uint8 = 0
	idRoleInternalKey    uint8 = 1
	idRoleHumanReference uint8 = 2
)

// IDRoleInternalKey returns the role for opaque internal/database/platform keys that must not
// be appended to human-facing prose when a verified display name or URL exists.
func IDRoleInternalKey() IDRole { return IDRole{value: idRoleInternalKey} }

// IDRoleHumanReference returns the role for identifiers humans naturally read and cite, such
// as pull-request numbers, issue keys, or public slugs.
func IDRoleHumanReference() IDRole { return IDRole{value: idRoleHumanReference} }

// ParseIDRole parses a wire string into an IDRole. Unknown or empty strings return the zero
// IDRole and false.
func ParseIDRole(raw string) (IDRole, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "internal_key":
		return IDRoleInternalKey(), true
	case "human_reference":
		return IDRoleHumanReference(), true
	default:
		return IDRole{}, false
	}
}

// String returns the stable wire name of r, or "" when r is invalid.
func (r IDRole) String() string {
	switch r.value {
	case idRoleInternalKey:
		return "internal_key"
	case idRoleHumanReference:
		return "human_reference"
	default:
		return ""
	}
}

// Valid reports whether r is one of the declared ID roles.
func (r IDRole) Valid() bool {
	return r.value == idRoleInternalKey || r.value == idRoleHumanReference
}

// IsInternalKey reports whether r is internal_key.
func (r IDRole) IsInternalKey() bool { return r.value == idRoleInternalKey }

// IsHumanReference reports whether r is human_reference.
func (r IDRole) IsHumanReference() bool { return r.value == idRoleHumanReference }

// MarshalJSON encodes r as its wire JSON string, failing closed on an invalid role.
func (r IDRole) MarshalJSON() ([]byte, error) {
	if !r.Valid() {
		return nil, fmt.Errorf("entityref: invalid id_role")
	}
	return json.Marshal(r.String())
}

// UnmarshalJSON decodes a wire JSON string into an IDRole, rejecting null and unknown values.
func (r *IDRole) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("entityref: id_role cannot be null")
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return fmt.Errorf("entityref: decode id_role: %w", err)
	}
	parsed, ok := ParseIDRole(raw)
	if !ok {
		return fmt.Errorf("entityref: unsupported id_role %q", raw)
	}
	*r = parsed
	return nil
}

// EntityKind is the closed set of entity categories supported by dual-channel references.
// The zero value is invalid (fail-closed).
type EntityKind struct{ value uint8 }

const (
	kindUnset   uint8 = 0
	kindCluster uint8 = 1
	kindIssue   uint8 = 2
	kindService uint8 = 3
	kindProject uint8 = 4
	kindTask    uint8 = 5
	kindDoc     uint8 = 6
	kindChat    uint8 = 7
	kindTicket  uint8 = 8
	kindPerson  uint8 = 9
	kindPR      uint8 = 10
	kindRepo    uint8 = 11
)

// KindCluster returns the cluster entity kind ("cluster").
func KindCluster() EntityKind { return EntityKind{value: kindCluster} }

// KindIssue returns the issue entity kind ("issue").
func KindIssue() EntityKind { return EntityKind{value: kindIssue} }

// KindService returns the service entity kind ("service").
func KindService() EntityKind { return EntityKind{value: kindService} }

// KindProject returns the project entity kind ("project").
func KindProject() EntityKind { return EntityKind{value: kindProject} }

// KindTask returns the task entity kind ("task").
func KindTask() EntityKind { return EntityKind{value: kindTask} }

// KindDoc returns the document entity kind ("doc").
func KindDoc() EntityKind { return EntityKind{value: kindDoc} }

// KindChat returns the chat entity kind ("chat").
func KindChat() EntityKind { return EntityKind{value: kindChat} }

// KindTicket returns the ticket entity kind ("ticket").
func KindTicket() EntityKind { return EntityKind{value: kindTicket} }

// KindPerson returns the person entity kind ("person").
func KindPerson() EntityKind { return EntityKind{value: kindPerson} }

// KindPR returns the pull-request/merge-request entity kind ("pr").
func KindPR() EntityKind { return EntityKind{value: kindPR} }

// KindRepo returns the repository entity kind ("repo").
func KindRepo() EntityKind { return EntityKind{value: kindRepo} }

// AllEntityKinds returns every declared EntityKind in stable order.
func AllEntityKinds() []EntityKind {
	return []EntityKind{
		KindCluster(),
		KindIssue(),
		KindService(),
		KindProject(),
		KindTask(),
		KindDoc(),
		KindChat(),
		KindTicket(),
		KindPerson(),
		KindPR(),
		KindRepo(),
	}
}

// ParseEntityKind parses a wire string into an EntityKind. Unknown or empty strings return
// the zero EntityKind and false.
func ParseEntityKind(raw string) (EntityKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "cluster":
		return KindCluster(), true
	case "issue":
		return KindIssue(), true
	case "service":
		return KindService(), true
	case "project":
		return KindProject(), true
	case "task":
		return KindTask(), true
	case "doc":
		return KindDoc(), true
	case "chat":
		return KindChat(), true
	case "ticket":
		return KindTicket(), true
	case "person":
		return KindPerson(), true
	case "pr":
		return KindPR(), true
	case "repo":
		return KindRepo(), true
	default:
		return EntityKind{}, false
	}
}

// String returns the stable wire name of k, or "" when k is invalid.
func (k EntityKind) String() string {
	switch k.value {
	case kindCluster:
		return "cluster"
	case kindIssue:
		return "issue"
	case kindService:
		return "service"
	case kindProject:
		return "project"
	case kindTask:
		return "task"
	case kindDoc:
		return "doc"
	case kindChat:
		return "chat"
	case kindTicket:
		return "ticket"
	case kindPerson:
		return "person"
	case kindPR:
		return "pr"
	case kindRepo:
		return "repo"
	default:
		return ""
	}
}

// Valid reports whether k is one of the declared entity kinds.
func (k EntityKind) Valid() bool {
	return k.value >= kindCluster && k.value <= kindRepo
}

// MarshalJSON encodes k as its wire JSON string, failing closed on an invalid kind.
func (k EntityKind) MarshalJSON() ([]byte, error) {
	if !k.Valid() {
		return nil, fmt.Errorf("entityref: invalid entity kind")
	}
	return json.Marshal(k.String())
}

// UnmarshalJSON decodes a wire JSON string into an EntityKind, rejecting null and unknown values.
func (k *EntityKind) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("entityref: kind cannot be null")
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return fmt.Errorf("entityref: decode kind: %w", err)
	}
	parsed, ok := ParseEntityKind(raw)
	if !ok {
		return fmt.Errorf("entityref: unsupported kind %q", raw)
	}
	*k = parsed
	return nil
}

// ProvenanceSource identifies the subsystem that produced an entity reference.
// The zero value represents no provenance source.
type ProvenanceSource struct{ value uint8 }

const (
	sourceUnset     uint8 = 0
	sourceConnector uint8 = 1
	sourceKB        uint8 = 2
	sourceTool      uint8 = 3
)

// SourceConnector returns the connector provenance source ("connector").
func SourceConnector() ProvenanceSource { return ProvenanceSource{value: sourceConnector} }

// SourceKB returns the knowledge-base provenance source ("kb").
func SourceKB() ProvenanceSource { return ProvenanceSource{value: sourceKB} }

// SourceTool returns the tool provenance source ("tool").
func SourceTool() ProvenanceSource { return ProvenanceSource{value: sourceTool} }

// ParseProvenanceSource parses a wire string into a ProvenanceSource.
func ParseProvenanceSource(raw string) (ProvenanceSource, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "connector":
		return SourceConnector(), true
	case "kb":
		return SourceKB(), true
	case "tool":
		return SourceTool(), true
	default:
		return ProvenanceSource{}, false
	}
}

// String returns the stable wire name of s, or "" when s is unset/invalid.
func (s ProvenanceSource) String() string {
	switch s.value {
	case sourceConnector:
		return "connector"
	case sourceKB:
		return "kb"
	case sourceTool:
		return "tool"
	default:
		return ""
	}
}

// Valid reports whether s is one of the declared provenance sources.
func (s ProvenanceSource) Valid() bool {
	return s.value >= sourceConnector && s.value <= sourceTool
}

// MarshalJSON encodes s as its wire JSON string, failing closed on an invalid source.
func (s ProvenanceSource) MarshalJSON() ([]byte, error) {
	if !s.Valid() {
		return nil, fmt.Errorf("entityref: invalid provenance source")
	}
	return json.Marshal(s.String())
}

// UnmarshalJSON decodes a wire JSON string into a ProvenanceSource, rejecting null and unknown values.
func (s *ProvenanceSource) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("entityref: provenance source cannot be null")
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return fmt.Errorf("entityref: decode provenance source: %w", err)
	}
	parsed, ok := ParseProvenanceSource(raw)
	if !ok {
		return fmt.Errorf("entityref: unsupported provenance source %q", raw)
	}
	*s = parsed
	return nil
}
