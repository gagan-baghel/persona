package webpublishadapt

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const externalAgentOriginsSettingKey = "assistant.external_agent_origins"

type externalAgentOriginEntry struct {
	SessionID  string                                `json:"session_id"`
	MachineID  string                                `json:"machine_id"`
	Role       assistantwire.AgentExternalOriginRole `json:"role"`
	Ext        string                                `json:"ext,omitempty"`
	CreatorExt string                                `json:"creator_ext,omitempty"`
	Origin     string                                `json:"origin,omitempty"`
	OriginRef  string                                `json:"origin_ref,omitempty"`
	At         time.Time                             `json:"at"`
}

func (o *externalAgentOriginEntry) creatorExt() string {
	if o == nil {
		return ""
	}
	if o.CreatorExt != "" {
		return o.CreatorExt
	}
	if o.Origin != "" {
		return cmp.Or(o.OriginRef, o.Ext)
	}
	return ""
}

// ExternalOriginSettingStore is the minimal settings persistence seam for external Agent origins.
type ExternalOriginSettingStore interface {
	Setting(ctx context.Context, key string, dst any) (bool, error)
	PutSetting(ctx context.Context, key string, value any) error
}

// ExternalAgentOriginStore tracks non-assistant Agent sessions started by non-owner credentials
// (extensions or scoped tokens) under assistant.external_agent_origins. Zero value is ready to use.
// Failed store writes are held in pending so Lookup fails closed for web_publish exclusion without
// granting opener/promote authority from uncommitted records.
type ExternalAgentOriginStore struct {
	mu      sync.Mutex
	loaded  bool
	entries map[string]*externalAgentOriginEntry
	pending map[string]*externalAgentOriginEntry
}

func externalAgentOriginKey(machine, session string) string {
	// PostgreSQL jsonb cannot store a NUL separator in object keys.
	return strconv.Itoa(len(machine)) + ":" + machine + session
}

func (s *ExternalAgentOriginStore) loadLocked(ctx context.Context, st ExternalOriginSettingStore, logf func(string, ...any)) error {
	if s.loaded {
		return nil
	}
	m := map[string]*externalAgentOriginEntry{}
	if st != nil {
		if _, err := st.Setting(ctx, externalAgentOriginsSettingKey, &m); err != nil {
			if logf != nil {
				logf("load external agent origins: %v", err)
			}
			return err
		}
	}
	if m == nil {
		m = map[string]*externalAgentOriginEntry{}
	}
	s.entries = m
	s.loaded = true
	return nil
}

func (o *externalAgentOriginEntry) provenanceResult() assistantwire.AgentExternalOriginResult {
	if o == nil {
		return assistantwire.AgentExternalOriginResult{}
	}
	// Only return authoritative OpenedBy when immutable creator attribution is explicitly recorded
	// (CreatorExt or Origin); ambiguous legacy records remain valid for web_publish exclusion only.
	opener := o.creatorExt()
	if o.Origin == "" {
		if opener != "" && o.Role == assistantwire.AgentExternalRoleExtension {
			return assistantwire.AgentExternalOriginResult{OpenedBy: opener}
		}
		return assistantwire.AgentExternalOriginResult{}
	}
	return assistantwire.AgentExternalOriginResult{
		Origin:    o.Origin,
		OriginRef: cmp.Or(o.OriginRef, opener),
		OpenedBy:  opener,
	}
}

// Record persists an externally initiated Agent session under (canonMachine, session).
func (s *ExternalAgentOriginStore) Record(
	ctx context.Context,
	st ExternalOriginSettingStore,
	logf func(string, ...any),
	canonMachine string,
	p assistantwire.AgentExternalOriginParams,
) error {
	_, err := s.RecordWithResult(ctx, st, logf, canonMachine, p)
	return err
}

// RecordWithResult persists an externally initiated Agent session under (canonMachine, session)
// and returns the authoritative persisted creation provenance. Resuming a non-external session
// creates no provenance record, and resuming or replaying an existing session never overwrites
// its immutable creation role, creator extension, origin, or origin_ref. Active records are never
// evicted by age so fail-closed web_publish exclusion survives for the full lifetime of a session.
func (s *ExternalAgentOriginStore) RecordWithResult(
	ctx context.Context,
	st ExternalOriginSettingStore,
	logf func(string, ...any),
	canonMachine string,
	p assistantwire.AgentExternalOriginParams,
) (assistantwire.AgentExternalOriginResult, error) {
	machine := strings.TrimSpace(canonMachine)
	session := strings.TrimSpace(string(p.SessionID))
	if machine == "" || session == "" || !p.Role.Valid() {
		return assistantwire.AgentExternalOriginResult{}, errors.New("invalid external agent origin")
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(ctx, st, logf); err != nil {
		return assistantwire.AgentExternalOriginResult{}, err
	}
	key := externalAgentOriginKey(machine, session)
	if prev := s.entries[key]; prev != nil {
		// Creation provenance is immutable once recorded; resumes and session-ID replays cannot overwrite it.
		return prev.provenanceResult(), nil
	}
	if p.Resume {
		// Resuming a pre-existing owner/unrecorded session must never fabricate external creation provenance.
		return assistantwire.AgentExternalOriginResult{}, nil
	}
	ext := strings.TrimSpace(string(p.Extension))
	origin := strings.TrimSpace(p.Origin)
	originRef := strings.TrimSpace(p.OriginRef)
	// Explicit creation intent (p.Create or verified direct-session origin from a current Hub)
	// grants immutable creator attribution. Older Hubs omitting both Create and Resume still record
	// a fail-closed web_publish exclusion entry without fabricating CreatorExt/OpenedBy authority.
	explicitCreate := p.Create || origin != ""
	creatorExt := ""
	if explicitCreate && p.Role == assistantwire.AgentExternalRoleExtension && ext != "" {
		creatorExt = ext
	}
	if origin != "" && originRef == "" {
		originRef = cmp.Or(creatorExt, ext)
	}
	entry := &externalAgentOriginEntry{
		MachineID:  machine,
		SessionID:  session,
		Role:       p.Role,
		Ext:        ext,
		CreatorExt: creatorExt,
		Origin:     origin,
		OriginRef:  originRef,
		At:         now,
	}
	next := make(map[string]*externalAgentOriginEntry, len(s.entries)+len(s.pending)+1)
	for k, v := range s.entries {
		next[k] = v
	}
	for k, v := range s.pending {
		if _, exists := next[k]; !exists {
			next[k] = v
		}
	}
	next[key] = entry
	if st != nil {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := st.PutSetting(wctx, externalAgentOriginsSettingKey, next); err != nil {
			if logf != nil {
				logf("save external agent origins: %v", err)
			}
			// Fail closed in memory for web_publish exclusion without committing opener authority.
			if s.pending == nil {
				s.pending = map[string]*externalAgentOriginEntry{}
			}
			if _, exists := s.pending[key]; !exists {
				s.pending[key] = entry
			}
			return assistantwire.AgentExternalOriginResult{}, err
		}
	}
	s.entries = next
	s.pending = nil
	return entry.provenanceResult(), nil
}

func lookupExternalMap(m map[string]*externalAgentOriginEntry, canon, session string, sameMachine func(a, b string) bool) (string, string, bool) {
	if len(m) == 0 {
		return "", "", false
	}
	if canon != "" {
		if o := m[externalAgentOriginKey(canon, session)]; o != nil {
			return string(o.Role), cmp.Or(o.creatorExt(), o.Ext), true
		}
	}
	suffix := "\x00" + session
	for k, o := range m {
		if o == nil || (o.SessionID != session && !(o.SessionID == "" && strings.HasSuffix(k, suffix))) {
			continue
		}
		if canon == "" || o.MachineID == "" || (sameMachine != nil && sameMachine(canon, o.MachineID)) || canon == o.MachineID {
			return string(o.Role), cmp.Or(o.creatorExt(), o.Ext), true
		}
	}
	return "", "", false
}

// Lookup reports whether (canonMachine, session) was started by a non-owner credential.
// Returns an error when the backing store cannot be read so callers fail closed, and consults
// pending fail-closed entries whose store write failed so web_publish exclusion is never lost.
func (s *ExternalAgentOriginStore) Lookup(
	ctx context.Context,
	st ExternalOriginSettingStore,
	logf func(string, ...any),
	canonMachine, session string,
	sameMachine func(a, b string) bool,
) (role, ext string, external bool, err error) {
	if session == "" {
		return "", "", false, nil
	}
	canon := strings.TrimSpace(canonMachine)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(ctx, st, logf); err != nil {
		return "", "", false, err
	}
	if role, ext, ok := lookupExternalMap(s.entries, canon, session, sameMachine); ok {
		return role, ext, true, nil
	}
	if role, ext, ok := lookupExternalMap(s.pending, canon, session, sameMachine); ok {
		return role, ext, true, nil
	}
	return "", "", false, nil
}

// OverlaySessionViews projects committed external direct-session origins onto SessionViews without
// adding entries to assistant.origins (which would reclassify direct sessions as assistant chats).
// Machine identity is matched strictly before overlaying onto any existing view, and cross-machine
// session-ID collisions are refused so an opener on machine B can never bind to machine A's view.
func (s *ExternalAgentOriginStore) OverlaySessionViews(
	ctx context.Context,
	st ExternalOriginSettingStore,
	logf func(string, ...any),
	views map[string]*assistantwire.SessionView,
	sameMachine func(a, b string) bool,
) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(ctx, st, logf); err != nil {
		return false
	}
	same := func(a, b string) bool {
		if a == "" || b == "" {
			return false
		}
		if a == b {
			return true
		}
		return sameMachine != nil && sameMachine(a, b)
	}
	seenMachine := make(map[string]string, len(s.entries))
	ambiguous := map[string]bool{}
	for _, o := range s.entries {
		if o == nil || o.SessionID == "" || o.Origin == "" || o.MachineID == "" {
			continue
		}
		if prev, ok := seenMachine[o.SessionID]; ok && !same(prev, o.MachineID) {
			ambiguous[o.SessionID] = true
		} else {
			seenMachine[o.SessionID] = o.MachineID
		}
	}
	for _, o := range s.entries {
		if o == nil || o.SessionID == "" || o.Origin == "" || o.MachineID == "" || ambiguous[o.SessionID] {
			continue
		}
		opener := o.creatorExt()
		v := views[o.SessionID]
		if v != nil {
			if !same(v.MachineID, o.MachineID) {
				continue
			}
		} else {
			v = &assistantwire.SessionView{MachineID: o.MachineID, SessionID: o.SessionID}
			views[o.SessionID] = v
		}
		if v.Origin == "" {
			v.Origin = o.Origin
			v.OriginRef = cmp.Or(o.OriginRef, opener)
			if v.OpenedBy == "" && opener != "" {
				v.OpenedBy = opener
			}
		}
	}
	return true
}
