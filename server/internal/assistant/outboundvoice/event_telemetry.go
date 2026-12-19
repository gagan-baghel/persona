package outboundvoice

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

const (
	// OutboundEventIDPrefix prefixes opaque zero-PII outbound correlation tokens ("obe_" + 32 lowercase hex chars).
	OutboundEventIDPrefix = "obe_"
	outboundEventIDBytes  = 16
	outboundEventIDLen    = len(OutboundEventIDPrefix) + outboundEventIDBytes*2

	// Closed checker_status values written into sent_as_user.let_through to distinguish NULL lint_hits rows.
	CheckerStatusChecked              = "checked"
	CheckerStatusSkippedBotIdentity   = "skipped_bot_identity"
	CheckerStatusSkippedOwnerAuthored = "skipped_owner_authored"
	CheckerStatusSkippedEmpty         = "skipped_empty"
	CheckerStatusObservationsOnly     = "observations_only"

	letThroughEventIDKey          = "outbound_event_id"
	letThroughCheckerStatusKey    = "checker_status"
	letThroughObservationCountKey = "observation_count"
	letThroughObservationCodesKey = "observation_codes"
)

type connectorVisibleMetaReader interface {
	ConnectorVisibleMeta(connectorID string) (handlePrefixes, autolinks []string)
}

// AuditedRowMeta summarizes the strictly anonymous checker telemetry stamped onto a SentAsUser row.
// All fields are unexported to preserve the library boundary.
type AuditedRowMeta struct {
	eventID          string
	checkerStatus    string
	isBot            bool
	observationCount int
	observationCodes []string
}

// NewAuditedRowMeta constructs an immutable AuditedRowMeta with normalized event ID and cloned codes.
func NewAuditedRowMeta(eventID, checkerStatus string, isBot bool, observationCount int, observationCodes []string) AuditedRowMeta {
	if observationCount < 0 {
		observationCount = 0
	}
	return AuditedRowMeta{
		eventID:          NormalizeOutboundEventID(eventID),
		checkerStatus:    strings.TrimSpace(checkerStatus),
		isBot:            isBot,
		observationCount: observationCount,
		observationCodes: slices.Clone(observationCodes),
	}
}

func (m AuditedRowMeta) EventID() string            { return m.eventID }
func (m AuditedRowMeta) CheckerStatus() string      { return m.checkerStatus }
func (m AuditedRowMeta) IsBot() bool                { return m.isBot }
func (m AuditedRowMeta) ObservationCount() int      { return m.observationCount }
func (m AuditedRowMeta) ObservationCodes() []string { return slices.Clone(m.observationCodes) }

// NewOutboundEventID generates an opaque zero-PII outbound correlation token ("obe_" + 32 lowercase hex chars).
func NewOutboundEventID() string {
	var buf [outboundEventIDBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return ""
	}
	return OutboundEventIDPrefix + hex.EncodeToString(buf[:])
}

// NormalizeOutboundEventID trims s and returns the canonical lowercase token when s matches
// "obe_" followed by 32 ASCII hex characters; otherwise it returns "".
func NormalizeOutboundEventID(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) != outboundEventIDLen || !strings.HasPrefix(trimmed, OutboundEventIDPrefix) {
		return ""
	}
	for i := len(OutboundEventIDPrefix); i < len(trimmed); i++ {
		c := trimmed[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	return strings.ToLower(trimmed)
}

// EnsureEventIDInMap preserves an existing valid outbound_event_id in m, otherwise stores preferred
// when valid, or generates a fresh token. It returns the resulting token.
func EnsureEventIDInMap(m map[string]any, preferred string) string {
	if m == nil {
		if norm := NormalizeOutboundEventID(preferred); norm != "" {
			return norm
		}
		return NewOutboundEventID()
	}
	if existing, ok := m[letThroughEventIDKey].(string); ok {
		if norm := NormalizeOutboundEventID(existing); norm != "" {
			if norm != existing {
				m[letThroughEventIDKey] = norm
			}
			return norm
		}
	}
	id := NormalizeOutboundEventID(preferred)
	if id == "" {
		id = NewOutboundEventID()
	}
	if id != "" {
		m[letThroughEventIDKey] = id
	}
	return id
}

// EnsureLetThroughEventID merges outbound_event_id into a JSON object let_through payload without
// overwriting an existing valid token or any unrelated keys.
func EnsureLetThroughEventID(raw json.RawMessage, preferred string) (json.RawMessage, string) {
	var eventID string
	updated := updateLetThroughMap(raw, func(m map[string]any) {
		eventID = EnsureEventIDInMap(m, preferred)
	})
	return updated, eventID
}

// SummarizeObservations returns the total count of positive, valid entity observations and their
// sorted unique closed observation codes (nil when empty).
func SummarizeObservations(obs []proto.VoiceLintObservation) (int, []string) {
	if len(obs) == 0 {
		return 0, nil
	}
	seen := make(map[string]struct{}, len(obs))
	total := 0
	for _, item := range obs {
		if !item.Code.Valid() || item.Count <= 0 {
			continue
		}
		total += item.Count
		seen[string(item.Code)] = struct{}{}
	}
	if total == 0 || len(seen) == 0 {
		return 0, nil
	}
	codes := make([]string, 0, len(seen))
	for code := range seen {
		codes = append(codes, code)
	}
	slices.SortFunc(codes, cmp.Compare)
	return total, codes
}

// LookupConnectorVisibleMeta resolves connector-declared HandlePrefixes and Autolinks from an
// optional reader without requiring callers to widen their static extension interface.
func LookupConnectorVisibleMeta(source any, connectorID string) (handlePrefixes, autolinks []string) {
	connID := strings.TrimSpace(connectorID)
	if source == nil || connID == "" {
		return nil, nil
	}
	reader, ok := source.(connectorVisibleMetaReader)
	if !ok || reader == nil {
		return nil, nil
	}
	prefixes, links := reader.ConnectorVisibleMeta(connID)
	return slices.Clone(prefixes), slices.Clone(links)
}

// BuildAuditedSentRow builds and stamps a complete SentAsUser audit row for an audited outbound write,
// keeping im_bot style-learning isolation intact while stamping outbound_event_id and anonymous checker
// telemetry into let_through.
func BuildAuditedSentRow(
	source, target, text, summary string,
	maxTextBytes int,
	metaSource any,
	eventID, id, kind, surface, scenario, identity, machine, session, thread, editedFrom, selectedSender, decision, todo, replyTo, recipient, draft string,
	replyInThread bool,
	originKind connectorwire.SentOriginKind,
	voiceTier connectorwire.VoiceTier,
	lintHits *proto.VoiceLintReport,
	editReason proto.VoiceLintEditReason,
	toneCard proto.ToneCardRef,
	draftHash, approvedHash, sentHash string,
	unresolvedEntities int,
) (connectorwire.SentAsUser, AuditedRowMeta) {
	marshal := func(v any) json.RawMessage { raw, _ := json.Marshal(v); return raw }
	through := AuditThrough(kind, id, surface, scenario, selectedSender, AuditText(editedFrom, maxTextBytes), decision, todo)
	targetMeta := AuditTarget(source, target, identity, recipient, thread, selectedSender, replyTo, replyInThread)
	row := connectorwire.SentAsUser{
		Connector:  source,
		Action:     "message_send",
		Text:       AuditText(text, maxTextBytes),
		Summary:    summary,
		Target:     marshal(targetMeta),
		Origin:     marshal(map[string]string{"machine_id": machine, "session_id": session}),
		LetThrough: marshal(through),
	}
	if StampThroughTelemetry(through, identity, &row, draftHash, approvedHash, sentHash, unresolvedEntities) {
		row.LetThrough = marshal(through)
	}
	var resolvedEventID string
	row.LetThrough, resolvedEventID = EnsureLetThroughEventID(row.LetThrough, eventID)
	prefixes, autolinks := LookupConnectorVisibleMeta(metaSource, source)
	StampSentVoiceMetaWithMeta(&row, identity, originKind, machine, voiceTier, lintHits, editReason, prefixes, autolinks)
	StampSentAuthorshipWithMeta(&row, identity, kind, surface, text, toneCard, prefixes, autolinks, draft, editedFrom)
	status, obsCount, obsCodes := readLetThroughChecker(row.LetThrough)
	return row, AuditedRowMeta{
		eventID:          resolvedEventID,
		checkerStatus:    status,
		isBot:            IsBotIdentity(identity, &row),
		observationCount: obsCount,
		observationCodes: obsCodes,
	}
}

func scanBotObservations(connector, text string, handlePrefixes, autolinks []string) (string, bool, []proto.VoiceLintObservation) {
	if strings.TrimSpace(text) == "" {
		return CheckerStatusSkippedEmpty, false, nil
	}
	obs := voicelint.ScanEntityIDs(text, EntityOptionsForConnector(connector, handlePrefixes, autolinks)...)
	return CheckerStatusObservationsOnly, true, obs
}

func stampLetThroughChecker(row *connectorwire.SentAsUser, status string, includeObs bool, obs []proto.VoiceLintObservation) {
	if row == nil {
		return
	}
	row.LetThrough = updateLetThroughMap(row.LetThrough, func(m map[string]any) {
		EnsureEventIDInMap(m, "")
		if status != "" {
			m[letThroughCheckerStatusKey] = status
		}
		if includeObs {
			count, codes := SummarizeObservations(obs)
			m[letThroughObservationCountKey] = count
			if len(codes) > 0 {
				m[letThroughObservationCodesKey] = codes
			} else {
				delete(m, letThroughObservationCodesKey)
			}
		} else {
			delete(m, letThroughObservationCountKey)
			delete(m, letThroughObservationCodesKey)
		}
	})
}

func readLetThroughChecker(raw json.RawMessage) (status string, count int, codes []string) {
	var parsed struct {
		Status string   `json:"checker_status"`
		Count  int      `json:"observation_count"`
		Codes  []string `json:"observation_codes"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &parsed) != nil {
		return "", 0, nil
	}
	if parsed.Count < 0 {
		parsed.Count = 0
	}
	return strings.TrimSpace(parsed.Status), parsed.Count, slices.Clone(parsed.Codes)
}

func updateLetThroughMap(raw json.RawMessage, fn func(m map[string]any)) json.RawMessage {
	m := map[string]any{}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) > 0 && trimmed[0] == '{' {
		_ = json.Unmarshal(trimmed, &m)
		if m == nil {
			m = map[string]any{}
		}
	}
	fn(m)
	encoded, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return encoded
}
