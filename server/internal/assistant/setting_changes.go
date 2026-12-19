package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	settingChangesDefaultLimit = 50
	settingChangesMaxLimit     = 100
)

var (
	errSettingChangeChanged          = errors.New("setting changed after this item was applied; review the current value before reverting")
	errSettingChangeUnverifiable     = errors.New("the current setting value cannot be verified for revert")
	errInvalidSettingChangeCursor    = errors.New("invalid setting changes cursor")
	errInvalidSettingChangeSelection = settings.ErrInvalidChangeSelection
)

// settingChangeStore is the optional durable ledger surface. Keeping it as a
// local interface avoids widening platform.Store (and every test fake).
type settingChangeStore interface {
	InsertSettingChange(context.Context, db.SettingChangeItem) error
	SettingChange(context.Context, string) (*db.SettingChangeItem, error)
	ListSettingChanges(context.Context, int, *time.Time, string) ([]db.SettingChangeItem, bool, error)
	settingChangeRevertStore
}

type settingActorDeviceContextKey struct{}

func withSettingActorDevice(ctx context.Context, device string) context.Context {
	return context.WithValue(ctx, settingActorDeviceContextKey{}, strings.TrimSpace(device))
}

func settingActorDevice(ctx context.Context) string {
	device, _ := ctx.Value(settingActorDeviceContextKey{}).(string)
	return device
}

func (s *Service) settingChangesStore() (settingChangeStore, bool) {
	st, ok := s.store().(settingChangeStore)
	return st, ok && st != nil
}

func (s *Service) serveListSettingChanges(w http.ResponseWriter, r *http.Request) {
	if !fullRole(r) {
		apierr.Write(w, http.StatusForbidden, errors.New("owner access required"))
		return
	}
	st, ok := s.settingChangesStore()
	if !ok {
		apierr.Write(w, http.StatusServiceUnavailable, errors.New("setting change ledger unavailable"))
		return
	}
	limit := settingChangesDefaultLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > settingChangesMaxLimit {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("limit must be between 1 and %d", settingChangesMaxLimit))
			return
		}
		limit = n
	}
	var (
		beforeAt *time.Time
		beforeID string
	)
	if raw := strings.TrimSpace(r.URL.Query().Get("before")); raw != "" {
		at, id, err := decodeSettingChangeCursor(raw)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		beforeAt, beforeID = &at, id
	}
	items, hasMore, err := st.ListSettingChanges(r.Context(), limit, beforeAt, beforeID)
	if err != nil {
		apierr.Call(w, err)
		return
	}
	if items == nil {
		items = []db.SettingChangeItem{}
	}
	nextCursor := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = encodeSettingChangeCursor(last.CreatedAt, last.ID)
	}
	apierr.WriteJSON(w, map[string]any{"items": items, "next_cursor": nextCursor})
}

func encodeSettingChangeCursor(at time.Time, id string) string {
	raw := at.UTC().Format(time.RFC3339Nano) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeSettingChangeCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", errInvalidSettingChangeCursor
	}
	atText, id, ok := strings.Cut(string(raw), "|")
	if !ok || strings.TrimSpace(id) == "" {
		return time.Time{}, "", errInvalidSettingChangeCursor
	}
	at, err := time.Parse(time.RFC3339Nano, atText)
	if err != nil {
		return time.Time{}, "", errInvalidSettingChangeCursor
	}
	return at, id, nil
}

func (s *Service) serveRevertSettingChange(w http.ResponseWriter, r *http.Request) {
	if !fullRole(r) {
		apierr.Write(w, http.StatusForbidden, errors.New("owner access required"))
		return
	}
	st, ok := s.settingChangesStore()
	if !ok {
		apierr.Write(w, http.StatusServiceUnavailable, errors.New("setting change ledger unavailable"))
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		apierr.Write(w, http.StatusBadRequest, errors.New("change id is required"))
		return
	}
	ctx := withSettingActorDevice(r.Context(), r.Header.Get(assistantwire.DeviceIDHeader))
	now := time.Now().UTC()
	reverted, _, err := revertClaimedSettingChange(ctx, st, id, now,
		func(applyCtx context.Context, item *db.SettingChangeItem) error {
			return s.applySettingChangeRevert(applyCtx, item)
		},
		func(item *db.SettingChangeItem) db.SettingChangeItem {
			return db.SettingChangeItem{
				ID:              "sc_" + randomHex(12),
				BatchID:         item.BatchID,
				Actor:           db.SettingActorUser,
				Scope:           item.Scope,
				Key:             item.Key,
				Title:           item.Title,
				Before:          item.After,
				After:           item.Before,
				Status:          db.SettingChangeApplied,
				Revertible:      false,
				MachineID:       item.MachineID,
				SourceSessionID: item.SourceSessionID,
				ActorDevice:     settingActorDevice(ctx),
				RevertOfID:      item.ID,
				CreatedAt:       now,
				AppliedAt:       &now,
			}
		})
	if err != nil {
		s.writeSettingChangeRevertError(w, err)
		return
	}
	apierr.WriteJSON(w, map[string]any{"item": reverted})
}

type settingChangeRevertStore interface {
	ClaimSettingChangeRevert(context.Context, string, time.Time) (*db.SettingChangeItem, bool, error)
	ReleaseSettingChangeRevert(context.Context, string) error
	CompleteSettingChangeRevert(context.Context, string, db.SettingChangeItem, time.Time) (*db.SettingChangeItem, error)
}

// revertClaimedSettingChange serializes the read-check-write step across
// manager processes. Concurrent claimants get ErrSettingChangeRevertInProgress;
// a later repeat after completion is idempotent.
func revertClaimedSettingChange(
	ctx context.Context,
	st settingChangeRevertStore,
	id string,
	now time.Time,
	apply func(context.Context, *db.SettingChangeItem) error,
	auditFor func(*db.SettingChangeItem) db.SettingChangeItem,
) (*db.SettingChangeItem, bool, error) {
	item, alreadyReverted, err := st.ClaimSettingChangeRevert(ctx, id, now)
	if err != nil || alreadyReverted {
		return item, alreadyReverted, err
	}
	if err := apply(ctx, item); err != nil {
		_ = st.ReleaseSettingChangeRevert(context.WithoutCancel(ctx), id)
		return nil, false, err
	}
	reverted, err := st.CompleteSettingChangeRevert(ctx, id, auditFor(item), now)
	if err != nil {
		_ = st.ReleaseSettingChangeRevert(context.WithoutCancel(ctx), id)
		return nil, false, err
	}
	return reverted, false, nil
}

func (s *Service) writeSettingChangeRevertError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrSettingChangeNotFound):
		apierr.Write(w, http.StatusNotFound, err)
	case errors.Is(err, db.ErrSettingChangeRevertInProgress):
		apierr.WriteCode(w, http.StatusConflict, "revert_in_progress", err)
	case errors.Is(err, errSettingChangeChanged), errors.Is(err, errSettingChangeUnverifiable):
		apierr.WriteCode(w, http.StatusConflict, "setting_changed", err)
	case errors.Is(err, db.ErrSettingChangeNotRevertible):
		apierr.WriteCode(w, http.StatusConflict, "not_revertible", err)
	default:
		apierr.Call(w, err)
	}
}

// applySettingChangeRevert re-prepares the stored restore action through the
// same owner setter used by the original approval. The fresh before-image is
// the current value; it must equal the original after-image.
func (s *Service) applySettingChangeRevert(ctx context.Context, item *db.SettingChangeItem) error {
	if item == nil || !item.Revertible || len(item.Restore) == 0 {
		return db.ErrSettingChangeNotRevertible
	}
	var restore personaSettingsInput
	if err := json.Unmarshal(item.Restore, &restore); err != nil {
		return fmt.Errorf("%w: invalid restore descriptor", errSettingChangeUnverifiable)
	}
	if restore.Key != item.Key || restore.Key == "" {
		return fmt.Errorf("%w: restore target does not match the item", errSettingChangeUnverifiable)
	}
	if restore.Action == "remove" && len(bytes.TrimSpace(restore.Value)) == 0 && restore.ID != "" {
		restore.Value, _ = json.Marshal(restore.ID)
	}
	o, found, err := s.lookupManagedOwnSetting(ctx, restore.Key)
	if err != nil || !found {
		return fmt.Errorf("%w: setting is unavailable", errSettingChangeUnverifiable)
	}
	change, err := s.prepareOwnSettingAction(ctx, o, restore.Action, restore.Value)
	if err != nil || change == nil || change.apply == nil {
		return fmt.Errorf("%w: restore cannot be prepared: %v", errSettingChangeUnverifiable, err)
	}
	current := ownChangeCurrentRaw(ctx, s, change)
	if len(current) == 0 {
		return errSettingChangeUnverifiable
	}
	equal, err := equalSettingJSON(current, item.After)
	if err != nil {
		return fmt.Errorf("%w: %v", errSettingChangeUnverifiable, err)
	}
	if !equal {
		return errSettingChangeChanged
	}
	_, err = change.apply(ctx)
	return err
}

func ownChangeCurrentRaw(ctx context.Context, s *Service, change *ownChange) json.RawMessage {
	if change == nil || change.reversible == nil {
		return nil
	}
	r := change.reversible
	if len(r.checkRaw) > 0 {
		return r.checkRaw
	}
	if r.current != nil {
		return r.current(s.settings(ctx))
	}
	return nil
}

func equalSettingJSON(a, b json.RawMessage) (bool, error) {
	canonical := func(raw json.RawMessage) (string, error) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var value any
		if err := dec.Decode(&value); err != nil {
			return "", err
		}
		out, err := json.Marshal(value)
		return string(out), err
	}
	ca, err := canonical(a)
	if err != nil {
		return false, err
	}
	cb, err := canonical(b)
	if err != nil {
		return false, err
	}
	return ca == cb, nil
}

// settingChangeDetail extracts structured images and a conservative restore
// descriptor. Only non-sensitive manager setters with an exact same-key
// persona_settings restore action are revertible in this first version.
func (s *Service) settingChangeDetail(ctx context.Context, o ownSetting, action string, change *ownChange, sensitive bool) (string, json.RawMessage, json.RawMessage, json.RawMessage, *int64) {
	scope := "manager"
	if sensitive {
		redacted, _ := json.Marshal(proto.Redacted)
		return scope, redacted, redacted, nil, nil
	}
	var before, after json.RawMessage
	if change != nil && change.reversible != nil {
		before = change.reversible.before
		after = change.reversible.after
		if len(before) == 0 {
			before = change.reversible.checkRaw
		}
	}
	if change != nil && change.preview != nil {
		if len(before) == 0 && change.preview.before != "" {
			before, _ = json.Marshal(change.preview.before)
		}
		if len(after) == 0 && change.preview.after != "" {
			after, _ = json.Marshal(change.preview.after)
		}
	}
	var restore json.RawMessage
	if change != nil && change.reversible != nil {
		r := change.reversible
		restore = r.restoreArgs
		if len(restore) == 0 && action == "set" && slices.Contains(o.Actions, "set") &&
			r.assign != nil && r.current != nil && r.customSave == nil && len(before) > 0 {
			restore, _ = json.Marshal(personaSettingsInput{Action: "set", Key: o.Key, Value: before})
		}
		if r.restoreTool != "" && r.restoreTool != settings.ToolName {
			restore = nil
		}
	}
	if !validSettingRestoreDescriptor(restore, o.Key) || len(after) == 0 || !json.Valid(after) ||
		len(ownChangeCurrentRaw(ctx, s, change)) == 0 {
		restore = nil
	}
	return scope, before, after, restore, nil
}

func validSettingRestoreDescriptor(raw json.RawMessage, key string) bool {
	if len(raw) == 0 || !json.Valid(raw) {
		return false
	}
	var in personaSettingsInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return false
	}
	if in.Key != key || (in.Action != "set" && in.Action != "add" && in.Action != "remove") {
		return false
	}
	return len(bytes.TrimSpace(in.Value)) > 0 || in.ID != ""
}

func (s *Service) persistSettingChange(ctx context.Context, call ToolCall, rec settings.ChangeRecord) {
	st, ok := s.settingChangesStore()
	if !ok {
		return
	}
	actor := db.SettingActorUser
	if rec.AnsweredBy == proto.AnsweredByAssistant {
		actor = db.SettingActorAssistant
	}
	if s.autonomousOrchestration(ctx) {
		actor = db.SettingActorAutonomous
	}
	now := time.Now().UTC()
	status := rec.Status
	if status != db.SettingChangeFailed && status != db.SettingChangeReverted {
		status = db.SettingChangeApplied
	}
	var errText *string
	if rec.Error != "" {
		message := rec.Error
		if status == db.SettingChangeFailed && rec.Sensitive {
			message = "setting change failed; details redacted"
		}
		if len(message) > 4000 {
			message = message[:4000]
		}
		errText = &message
	}
	revertible := status == db.SettingChangeApplied && len(rec.Restore) > 0
	restore := rec.Restore
	if !revertible {
		restore = nil
	}
	item := db.SettingChangeItem{
		ID:               "sc_" + randomHex(12),
		BatchID:          rec.InteractionID,
		InteractionID:    rec.InteractionID,
		ProposalID:       rec.ChangeID,
		Actor:            actor,
		Scope:            rec.Scope,
		Key:              rec.Key,
		Title:            rec.Title,
		Before:           rec.Before,
		After:            rec.After,
		Status:           status,
		Revertible:       revertible,
		Error:            errText,
		Restore:          restore,
		ExpectedRevision: rec.ExpectedRevision,
		MachineID:        call.MachineID,
		SourceSessionID:  call.SessionID,
		ActorDevice:      settingActorDevice(ctx),
		CreatedAt:        now,
	}
	if status == db.SettingChangeApplied {
		item.AppliedAt = &now
	}
	if item.Scope == "" {
		item.Scope = "manager"
	}
	if item.Before == nil {
		item.Before = json.RawMessage("null")
	}
	if item.After == nil {
		item.After = json.RawMessage("null")
	}
	if err := st.InsertSettingChange(ctx, item); err != nil {
		s.logf("setting changes: record %s for %s: %v", status, rec.Key, err)
	}
}

func (s *Service) recordOwnSettingChange(ctx context.Context, call ToolCall, interactionID, answeredBy string,
	o ownSetting, action, title string, sensitive bool, change *ownChange, status string, runErr error) {
	if change == nil {
		return
	}
	scope, before, after, restore, revision := s.settingChangeDetail(ctx, o, action, change, sensitive)
	errText := ""
	if runErr != nil {
		errText = runErr.Error()
	}
	s.persistSettingChange(ctx, call, settings.ChangeRecord{
		InteractionID:    interactionID,
		AnsweredBy:       answeredBy,
		Key:              o.Key,
		Title:            title,
		Scope:            scope,
		Action:           action,
		Before:           before,
		After:            after,
		Restore:          restore,
		ExpectedRevision: revision,
		Status:           status,
		Error:            errText,
		Sensitive:        sensitive,
	})
}
