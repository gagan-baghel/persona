package autocompact

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/maincompact"
	"github.com/nwverse/persona/server/internal/assistant/matter/truth"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

type auditHost interface {
	AuditConversation(context.Context, string, string) (*db.LogicalConversation, error)
	AuditRead(context.Context, string, string, any, any) error
	AuditWaits(context.Context, string, string, string)
}

type auditStore interface {
	UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
}

// The ordinary logical handoff can fall back to the previous segment.
// Pin both reads to the same active segment and reject rotation races.
func auditSource(ctx context.Context, h auditHost, ref maincompact.Ref) (maincompact.Ref, int64, bool) {
	// AuditConversation resolves machine aliases and rejects ambiguous roots.
	row, err := h.AuditConversation(ctx, ref.Machine(), ref.Session())
	if err != nil {
		return ref, 0, false
	}
	if row == nil {
		return ref, 0, true
	}
	segment, ok := row.Active()
	if !ok || row.Switch != nil || row.Deleted || row.MachineID == "" || row.SessionID != ref.Session() || segment.SessionID == "" || segment.MachineID == "" {
		return ref, 0, false
	}
	return maincompact.NewRef(segment.MachineID, segment.SessionID), row.Epoch, true
}

// A transcript notice is only a boundary. The runtime may deliberately
// replace summary text with a fixed notice. Read only its handoff summary.
func (c *Component) audit(ctx context.Context, ref maincompact.Ref, h auditHost, since time.Time) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	source, epoch, ok := auditSource(ctx, h, ref)
	if !ok {
		return
	}
	items, err := probeItems(ctx, source, maincompact.ItemsLimit, h.AuditRead)
	if err != nil || !maincompact.HasBoundary(items, since) {
		return
	}
	var answer struct {
		Summary string `json:"summary"`
		Partial bool   `json:"partial"`
	}
	if h.AuditRead(ctx, source.Machine(), assistantwire.DeviceAssistantHandoff, map[string]any{"session_id": source.Session(), "skip_background": true}, &answer) != nil || ctx.Err() != nil || answer.Partial || !truth.ClaimsWait(answer.Summary) {
		return
	}
	if current, revision, ok := auditSource(ctx, h, ref); ok && source == current && epoch == revision {
		session, available := c.host.ReadSession(ctx, ref.Machine(), ref.Session())
		if !available || session.Archived || truth.Pending(session) || c.HasPendingInteraction(ref.Machine(), ref.Session()) || source != ref && c.HasPendingInteraction(source.Machine(), source.Session()) || ctx.Err() != nil {
			return
		}
		h.AuditWaits(ctx, ref.Machine(), ref.Session(), answer.Summary)
	}
}

// Correct reserves the digest under a row lock across concurrent probes and
// restarts. Release only our own reservation on a failed relay admission.
func Correct(ctx context.Context, store any, waits truth.Projection, machine, sid, summary, language string, queue func(string, string) error) {
	st, ok := store.(auditStore)
	if !ok || ctx.Err() != nil || !waits.Unsupported(summary) {
		return
	}
	scope := fmt.Sprintf("assistant.compact_wait.%x", sha256.Sum256([]byte(machine+"/"+sid)))
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(scope+truth.WaitClaim(summary))))
	claimed := false
	_, err := st.UpdateSetting(ctx, scope, func(current json.RawMessage) (json.RawMessage, error) {
		keys, err := auditKeys(current)
		claimed = err == nil && !slices.Contains(keys, key)
		if !claimed {
			return nil, err
		}
		keys = append(keys, key)
		return json.Marshal(keys[max(0, len(keys)-32):])
	})
	if err != nil || !claimed {
		return
	}
	if ctx.Err() == nil && queue(key, prompts.RenderWaitCorrection(language)) == nil {
		return
	}
	retry, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, _ = st.UpdateSetting(retry, scope, func(current json.RawMessage) (json.RawMessage, error) {
		keys, err := auditKeys(current)
		if err != nil {
			return nil, err
		}
		i := slices.Index(keys, key)
		if i < 0 {
			return nil, nil
		}
		return json.Marshal(slices.Delete(keys, i, i+1))
	})
}

// Older managers stored one digest. Never treat malformed history as empty.
func auditKeys(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var keys []string
	if err := json.Unmarshal(raw, &keys); err != nil {
		var previous string
		if json.Unmarshal(raw, &previous) != nil {
			return nil, err
		}
		return []string{previous}, nil
	}
	return keys, nil
}
