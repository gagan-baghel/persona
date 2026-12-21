package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/i18n"
)

// RecordingDayAudioUploadKey is whether compatible phones may stage all-day recording audio on this hub. It is one
// independent settings-table row (like KBRewritePacingKey), not a field of the assistant profile: the recording
// module reads the same row through its SettingsPort. The default is false.
const RecordingDayAudioUploadKey = "assistant.recording_day_audio_upload"

// RecordingDayAudioUpload reads the switch. A missing row and a nil store both mean false.
func RecordingDayAudioUpload(ctx context.Context, st platform.Store) (bool, error) {
	if st == nil {
		return false, nil
	}
	var enabled bool
	if _, err := st.Setting(ctx, RecordingDayAudioUploadKey, &enabled); err != nil {
		return false, err
	}
	return enabled, nil
}

// SetRecordingDayAudioUpload prepares a change to the switch. raw must be exactly a JSON boolean. onChanged, when
// supplied, runs only after a changed row was saved; the root uses it to publish assistant_settings_changed.
func SetRecordingDayAudioUpload(ctx context.Context, raw json.RawMessage, st platform.Store, onChanged ...func(context.Context)) (summary string, cardText func(i18n.Lang) string, apply func(context.Context) (string, error), err error) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.Equal(trimmed, []byte("true")) && !bytes.Equal(trimmed, []byte("false")) {
		return "", nil, nil, errors.New("recording_day_audio_upload must be true or false")
	}
	next, _ := strconv.ParseBool(string(trimmed))
	before, err := RecordingDayAudioUpload(ctx, st)
	if err != nil {
		return "", nil, nil, err
	}
	if before == next {
		return RecordingDayAudioUploadKey + " is unchanged", nil, nil, nil
	}
	if st == nil {
		return "", nil, nil, errors.New("no database on this hub")
	}
	cardText = func(lang i18n.Lang) string {
		return i18n.T(lang, "assistant-settings_tool.change_recording_day_audio_upload", i18n.Args{
			"before": strconv.FormatBool(before), "after": strconv.FormatBool(next),
		})
	}
	apply = func(ctx context.Context) (string, error) {
		if err := st.PutSetting(ctx, RecordingDayAudioUploadKey, next); err != nil {
			return "", err
		}
		for _, changed := range onChanged {
			if changed != nil {
				changed(ctx)
				break
			}
		}
		return RecordingDayAudioUploadKey + " saved.", nil
	}
	return "", cardText, apply, nil
}

// RecordingDayAudioUploadGet is persona_settings' get over the store store returns.
func RecordingDayAudioUploadGet(store func() platform.Store) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		enabled, err := RecordingDayAudioUpload(ctx, store())
		return strconv.FormatBool(enabled), err
	}
}

// RecordingDayAudioUploadSet is persona_settings' set over the store store returns, adapted by the root. The optional
// onChanged callback runs after a successful save.
func RecordingDayAudioUploadSet[C any](store func() platform.Store, adapt func(string, func(i18n.Lang) string, func(context.Context) (string, error), error) (C, error), onChanged ...func(context.Context)) func(context.Context, json.RawMessage) (C, error) {
	return func(ctx context.Context, raw json.RawMessage) (C, error) {
		return adapt(SetRecordingDayAudioUpload(ctx, raw, store(), onChanged...))
	}
}
