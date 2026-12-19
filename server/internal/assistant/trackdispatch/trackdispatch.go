// Package trackdispatch owns built-in track dispatch overrides and track override helpers.
//
// Built-in Health tracks allow editing only config_override.dispatch (conversation execution subset)
// with optimistic revision concurrency while keeping all metadata, categories, templates, and
// privacy isolation rules immutable.
//
//persona:layer application
package trackdispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// BuiltinOverridesKey is the Hub setting key storing allowlisted overrides for built-in tracks.
	BuiltinOverridesKey = "assistant.track_builtin_overrides"
	// MaxOverrideBytes caps config_override JSON payloads.
	MaxOverrideBytes = 16 << 10
	maxFieldLen      = 128
)

// SettingStore reads and writes Hub settings.
type SettingStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

type builtinOverride struct {
	Dispatch *assistantwire.TrackDispatchDefaults `json:"dispatch,omitempty"`
	Revision int64                                `json:"revision"`
}

type builtinOverridesDoc struct {
	Tracks map[string]builtinOverride `json:"tracks,omitempty"`
}

// conversationDispatch is the strict conversation execution subset allowed on the built-in health track.
type conversationDispatch struct {
	Runtime  string `json:"runtime,omitempty"`
	Channel  string `json:"channel,omitempty"`
	Launcher string `json:"launcher,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

var writeMu sync.Mutex

// Editable reports whether a track's dispatch defaults may be edited through PUT /api/v1/assistant/tracks/{slug}.
func Editable(slug string, builtin, archived bool) bool {
	if archived {
		return false
	}
	return !builtin || slug == identity.SpaceHealth
}

// NormalOverride normalizes config_override to its stored JSON form ("{}" for none).
func NormalOverride(raw json.RawMessage) ([]byte, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []byte("{}"), nil
	}
	if len(trimmed) > MaxOverrideBytes {
		return nil, fmt.Errorf("config_override: larger than %d bytes", MaxOverrideBytes)
	}
	if !strings.HasPrefix(trimmed, "{") || !json.Valid([]byte(trimmed)) {
		return nil, errors.New("config_override: not a JSON object")
	}
	return []byte(trimmed), nil
}

// RhythmsUnchanged ensures a track does not mutate rhythms after creation.
func RhythmsUnchanged(before, after []byte) error {
	pick := func(raw []byte) string {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		var v any
		if r, ok := fields["rhythms"]; ok && json.Unmarshal(r, &v) == nil {
			b, _ := json.Marshal(v)
			return string(b)
		}
		return ""
	}
	if pick(before) != pick(after) {
		return errors.New("config_override.rhythms: set only when the track is created; change its scheduled tasks instead")
	}
	return nil
}

// LaunchDefaults converts a track's dispatch defaults into a LaunchDefaultsInput.
func LaunchDefaults(dp *assistantwire.TrackDispatchDefaults) assistantwire.LaunchDefaultsInput {
	if dp == nil {
		return assistantwire.LaunchDefaultsInput{}
	}
	return assistantwire.LaunchDefaultsInput{
		Machine: dp.Machine, Pool: dp.Pool, Workdir: dp.Workdir, Host: dp.Host,
		Runtime: dp.Runtime, Channel: dp.Channel, Launcher: dp.Launcher,
		Model: dp.Model, Effort: dp.Effort, Speed: dp.Speed, Capability: dp.Capability,
	}
}

// IsClaudeStart reports whether a Health start using dp (or fallback launcher) targets a Claude agent.
// When dp specifies a Runtime or Channel, project (if non-nil) resolves the route the same way
// conversation start does before falling back to channel and launcher heuristics.
func IsClaudeStart(
	dp *assistantwire.TrackDispatchDefaults,
	project func(assistantwire.StartParams) (assistantwire.StartParams, error),
	launcherAgent func(string) string,
	fallbackLauncher func() string,
) bool {
	agentOf := func(l string) string {
		if launcherAgent == nil {
			return ""
		}
		return strings.TrimSpace(launcherAgent(l))
	}
	if dp != nil {
		rt := strings.TrimSpace(dp.Runtime)
		ch := strings.TrimSpace(dp.Channel)
		l := strings.TrimSpace(dp.Launcher)
		if rt != "" || ch != "" {
			if project != nil {
				if projected, err := project(assistantwire.StartParams{
					Launcher: l, Runtime: rt, Channel: ch,
					Model: strings.TrimSpace(dp.Model), Effort: strings.TrimSpace(dp.Effort),
				}); err == nil {
					if prt := strings.TrimSpace(projected.Runtime); prt != "" {
						return prt == "claude"
					}
					if pl := strings.TrimSpace(projected.Launcher); pl != "" {
						return agentOf(pl) == "claude"
					}
				}
			}
			if rt != "" {
				return rt == "claude"
			}
			if nativeRt, ok := proto.NativeChannelRuntime(ch); ok {
				return nativeRt == "claude"
			}
			if shellLauncher, ok := proto.ShellChannelLauncher(ch); ok {
				return agentOf(shellLauncher) == "claude"
			}
			if agent := agentOf(ch); agent != "" {
				return agent == "claude"
			}
			if l != "" {
				return agentOf(l) == "claude"
			}
			return false
		}
		if l != "" {
			return agentOf(l) == "claude"
		}
	}
	if fallbackLauncher == nil {
		return false
	}
	l := strings.TrimSpace(fallbackLauncher())
	return l != "" && agentOf(l) == "claude"
}

// IsClaudeHealthStart reports whether a Health start on machine using dp (or the global assistant binding)
// targets a Claude agent.
func IsClaudeHealthStart(ctx context.Context, m *models.Component, machine string, dp *assistantwire.TrackDispatchDefaults) bool {
	if m == nil {
		return IsClaudeStart(dp, nil, nil, nil)
	}
	return IsClaudeStart(dp, func(p assistantwire.StartParams) (assistantwire.StartParams, error) {
		return m.ProjectConversationStart(ctx, machine, p)
	}, func(launcher string) string {
		return m.LauncherAgent(ctx, machine, launcher)
	}, func() string {
		if b, err := m.ResolveModel(ctx, "assistant"); err == nil {
			return strings.TrimPrefix(b.Provider, "launcher.")
		}
		return ""
	})
}

// ReadBuiltin loads the persisted dispatch override and revision for a built-in track slug.
// When unset or unavailable, it returns (nil, 1, err).
func ReadBuiltin(ctx context.Context, st SettingStore, slug string) (*assistantwire.TrackDispatchDefaults, int64, error) {
	if st == nil || slug != identity.SpaceHealth {
		return nil, 1, nil
	}
	var doc builtinOverridesDoc
	ok, err := st.Setting(ctx, BuiltinOverridesKey, &doc)
	if err != nil {
		return nil, 1, err
	}
	if !ok || doc.Tracks == nil {
		return nil, 1, nil
	}
	entry, found := doc.Tracks[slug]
	if !found {
		return nil, 1, nil
	}
	rev := entry.Revision
	if rev < 1 {
		rev = 1
	}
	return sanitizeStoredDispatch(entry.Dispatch), rev, nil
}

// UpdateBuiltin validates and persists an allowlisted built-in track update.
// Only the built-in health track's config_override.dispatch is editable; all other fields return 403.
func UpdateBuiltin(ctx context.Context, st SettingStore, slug string, currentRev int64, in assistantwire.TrackChange) (int, error) {
	if slug != identity.SpaceHealth {
		return http.StatusForbidden, errors.New("a built-in track is not changed")
	}
	if in.Title != nil || in.Icon != nil || in.Description != nil ||
		in.DefaultCategories != nil || in.Template != nil || in.Archived != nil {
		return http.StatusForbidden, errors.New("built-in health track only allows editing config_override.dispatch")
	}
	hasDispatch, nextDispatch, status, err := parseHealthOverride(in.ConfigOverride)
	if err != nil {
		return status, err
	}

	writeMu.Lock()
	defer writeMu.Unlock()

	if st == nil {
		if in.Revision != currentRev {
			return http.StatusConflict, db.ErrTrackRevision
		}
		if !hasDispatch {
			return 0, nil
		}
		return http.StatusServiceUnavailable, errors.New("track store unavailable")
	}

	var doc builtinOverridesDoc
	if _, err := st.Setting(ctx, BuiltinOverridesKey, &doc); err != nil {
		return http.StatusInternalServerError, err
	}
	storedRev := int64(1)
	if doc.Tracks != nil {
		if entry, ok := doc.Tracks[slug]; ok && entry.Revision >= 1 {
			storedRev = entry.Revision
		}
	}
	if in.Revision != storedRev || in.Revision != currentRev {
		return http.StatusConflict, db.ErrTrackRevision
	}
	if !hasDispatch {
		return 0, nil
	}
	if doc.Tracks == nil {
		doc.Tracks = map[string]builtinOverride{}
	}
	doc.Tracks[slug] = builtinOverride{
		Dispatch: nextDispatch,
		Revision: storedRev + 1,
	}
	if err := st.PutSetting(ctx, BuiltinOverridesKey, doc); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}

func parseHealthOverride(raw json.RawMessage) (bool, *assistantwire.TrackDispatchDefaults, int, error) {
	norm, err := NormalOverride(raw)
	if err != nil {
		return false, nil, http.StatusBadRequest, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(norm, &fields); err != nil {
		return false, nil, http.StatusBadRequest, fmt.Errorf("config_override: %w", err)
	}
	if len(fields) == 0 {
		return false, nil, 0, nil
	}
	for k := range fields {
		if k != "dispatch" {
			return false, nil, http.StatusForbidden, fmt.Errorf("built-in health track cannot override config_override.%s", k)
		}
	}
	dp, err := parseConversationDispatch(fields["dispatch"])
	if err != nil {
		return false, nil, http.StatusBadRequest, err
	}
	return true, dp, 0, nil
}

func parseConversationDispatch(raw json.RawMessage) (*assistantwire.TrackDispatchDefaults, error) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("config_override.dispatch: must be a JSON object or null")
	}
	var in conversationDispatch
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("config_override.dispatch: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("config_override.dispatch: trailing data after JSON object")
	}
	in.Runtime = strings.TrimSpace(in.Runtime)
	in.Channel = strings.TrimSpace(in.Channel)
	in.Launcher = strings.TrimSpace(in.Launcher)
	in.Model = strings.TrimSpace(in.Model)
	in.Effort = strings.TrimSpace(in.Effort)

	for _, f := range []struct {
		name, val string
	}{
		{"runtime", in.Runtime},
		{"channel", in.Channel},
		{"launcher", in.Launcher},
	} {
		if err := checkShortToken(f.name, f.val); err != nil {
			return nil, err
		}
	}
	if proto.IsExternalLauncher(in.Launcher) {
		return nil, errors.New("config_override.dispatch.launcher: external adapters are not allowed in the health space")
	}
	if err := models.CheckModelID(in.Model); err != nil {
		return nil, fmt.Errorf("config_override.dispatch.model: %w", err)
	}
	if in.Effort != "" && !models.ValidPickEffort(in.Effort) {
		return nil, fmt.Errorf("config_override.dispatch.effort: %q is not a supported effort", in.Effort)
	}
	if in.Runtime == "" && in.Channel == "" && in.Launcher == "" && in.Model == "" && in.Effort == "" {
		return nil, nil
	}
	return &assistantwire.TrackDispatchDefaults{
		Runtime:  in.Runtime,
		Channel:  in.Channel,
		Launcher: in.Launcher,
		Model:    in.Model,
		Effort:   in.Effort,
	}, nil
}

func checkShortToken(name, val string) error {
	if val == "" {
		return nil
	}
	if len(val) > maxFieldLen {
		return fmt.Errorf("config_override.dispatch.%s: longer than %d bytes", name, maxFieldLen)
	}
	for _, r := range val {
		if unicode.IsControl(r) {
			return fmt.Errorf("config_override.dispatch.%s: contains control characters", name)
		}
	}
	return nil
}

func sanitizeStoredDispatch(dp *assistantwire.TrackDispatchDefaults) *assistantwire.TrackDispatchDefaults {
	if dp == nil {
		return nil
	}
	rt := strings.TrimSpace(dp.Runtime)
	ch := strings.TrimSpace(dp.Channel)
	l := strings.TrimSpace(dp.Launcher)
	m := strings.TrimSpace(dp.Model)
	ef := strings.TrimSpace(dp.Effort)
	if proto.IsExternalLauncher(l) {
		l = ""
	}
	if models.CheckModelID(m) != nil {
		m = ""
	}
	if ef != "" && !models.ValidPickEffort(ef) {
		ef = ""
	}
	if rt == "" && ch == "" && l == "" && m == "" && ef == "" {
		return nil
	}
	return &assistantwire.TrackDispatchDefaults{
		Runtime:  rt,
		Channel:  ch,
		Launcher: l,
		Model:    m,
		Effort:   ef,
	}
}
