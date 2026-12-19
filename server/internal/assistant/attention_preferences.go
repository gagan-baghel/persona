package assistant

import (
	"context"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// The first workspace save makes the digest row authoritative. Older clients can still edit it through their
// settings route. Until then, they read and write their existing setting.
func (v *Settings) setAttentionDigest(minutes int, workspaceSave bool) {
	if workspaceSave || v.attentionDigest != nil {
		v.attentionDigest = &minutes
		return
	}
	v.TodosV2DigestWindowMinutes = &minutes
}

func saveSettingsWithAttentionDigest(ctx context.Context, w settings.ProfileEdit, profile storedSettings) error {
	return w.PutWithDigest(ctx, map[string]any{settingsKey: profile}, profile.Value().attentionDigest)
}

func (s *Service) updateAttentionDigest(ctx context.Context, minutes int, workspaceSave bool, expected *int) (Settings, error) {
	sideOnly := func(v Settings) bool { return v.attentionDigest != nil }
	edit := profileEditOptions{sideRowOnly: sideOnly, save: func(ctx context.Context, w settings.ProfileEdit, profile storedSettings) error {
		v := profile.Value()
		if sideOnly(v) {
			// Standalone preferences change only the digest row. The legacy profile value stays intact.
			return w.PutWithDigest(ctx, nil, v.attentionDigest)
		}
		return w.Put(ctx, map[string]any{settingsKey: profile})
	}, check: func(v Settings) error {
		if expected != nil && v.todosV2DigestWindowMinutes() != *expected {
			return approvalops.ErrStale
		}
		return nil
	}}
	return s.updateSettingsSaveChecked(ctx, func(v *Settings) error {
		v.setAttentionDigest(minutes, workspaceSave)
		return nil
	}, edit)
}
