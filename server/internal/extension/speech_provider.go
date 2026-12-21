package extension

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension/egress"
	"github.com/nwverse/persona/server/internal/i18n"
)

const meetingSwitch = "meetings"

func (permissions Permissions) speechGrant() bool {
	allowed := Permissions{Hub: []string{ScopeSpeechProvide}, Network: permissions.Network}
	return !permissions.HubAPI && slices.Equal(permissions.Hub, allowed.Hub) && allowed.Covers(permissions) &&
		len(permissions.Network) > 0 && !slices.ContainsFunc(permissions.Network, func(host string) bool {
		return !hostPattern.MatchString(host) || len(host) > 253 || strings.HasPrefix(host, "*.") ||
			egress.IsLoopbackHost(host) || host == egress.HubHost
	})
}

func (manifest *Manifest) checkSpeechProvider(schema *Schema) error {
	if schema == nil || schema.speech == nil {
		if slices.Contains(manifest.Permissions.Hub, ScopeSpeechProvide) {
			return errors.New("speech.provide requires configuration.x-speech-provider")
		}
		return nil
	}
	provider := schema.speech
	switch {
	case !manifest.Permissions.speechGrant():
		return errors.New("x-speech-provider requires only speech.provide in permissions.hub and explicit network hosts")
	case !manifest.Runtime.SpeaksRPC() || !manifest.Runtime.HTTP || manifest.Node != nil:
		return errors.New("x-speech-provider requires a local HTTP and RPC program, without a node program")
	case len(manifest.Secrets) != 1 || manifest.Secrets[0].Name != provider.Credential || manifest.Secrets[0].Required || len(schema.EntryListFields()) != 0:
		return errors.New("x-speech-provider.credential must name the single optional fixed secret so setup can run before the first save")
	case len(manifest.Items("speech"))+len(manifest.Items("transcription")) == 0:
		return errors.New("x-speech-provider requires a speech or transcription contribution")
	case provider.MeetingTranscription != "" && !slices.Contains(manifest.Items("transcription"), provider.MeetingTranscription):
		return errors.New("x-speech-provider.meeting_transcription must name a transcription contribution")
	case slices.ContainsFunc(schema.Fields, func(field Field) bool {
		return field.Name == provider.Credential || field.Name == meetingSwitch && provider.MeetingTranscription != ""
	}):
		return errors.New("a speech credential and the host meeting switch are not configuration properties")
	}
	return nil
}

func (program *Extension) SpeechProvider() *wire.SpeechProvider {
	if program.Schema == nil {
		return nil
	}
	return program.Schema.speech
}

func (program *Extension) sameProvider(other *Extension) bool {
	return program.Full == other.Full && program.Record.StorageKey() == other.Record.StorageKey() &&
		program.Record.InstalledAt.Equal(other.Record.InstalledAt)
}

func (registry *Registry) SetSpeechCredential(ctx context.Context, program *Extension, value, actor string) error {
	if program.PendingSpeechPermission() {
		return ErrPendingPermissions
	}
	if program == nil || program.SpeechProvider() == nil || !program.SpeechAllowed() {
		return ErrSettingsMoved
	}
	return registry.setPlainSecret(ctx, program.Record.ID, program.SpeechProvider().Credential, value, actor, program)
}

// PendingSpeechPermission reports whether a built-in upgrade is waiting for the owner to approve speech.provide.
func (program *Extension) PendingSpeechPermission() bool {
	return program != nil && program.PendingBuiltin != nil &&
		slices.Contains(program.PendingBuiltin.Permissions.Hub, ScopeSpeechProvide)
}

func (program *Extension) SpeechAllowed() bool {
	if program.PendingSpeechPermission() {
		return false
	}
	if program.SpeechProvider() == nil {
		return !slices.Contains(program.Record.Granted.Hub, ScopeSpeechProvide)
	}
	row := program.Record
	return row.UsesPublicRuntime() && row.Remote == nil && !row.InstalledAt.IsZero() && row.Enabled && program.Problem == "" &&
		row.Granted.speechGrant() && program.Manifest.Permissions.speechGrant() &&
		row.Granted.Covers(program.Manifest.Permissions) && program.Manifest.Permissions.Covers(row.Granted) &&
		len(program.Manifest.Items("speech"))+len(program.Manifest.Items("transcription")) > 0
}

// HasMeetingSwitch reports whether configuration includes the host-owned meeting consent switch.
func (schema *Schema) HasMeetingSwitch() bool {
	return schema != nil && schema.speech != nil && schema.speech.MeetingTranscription != ""
}

func (schema *Schema) meetingForm(lang i18n.Lang) *Schema {
	if !schema.HasMeetingSwitch() {
		return schema
	}
	field := Field{Name: meetingSwitch, Type: "boolean", Title: permissionText(lang, "speech_meetings"), Confirm: permissionText(lang, "speech_meetings_confirm")}
	return &Schema{Fields: append([]Field{field}, schema.Fields...)}
}

func (registry *Registry) meetingConfig(program *Extension, raw json.RawMessage) json.RawMessage {
	if !program.Schema.HasMeetingSwitch() || registry.MeetingTranscription == nil {
		return raw
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	on, err := registry.MeetingTranscription(ctx, program, nil)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return raw
	}
	fields[meetingSwitch], _ = json.Marshal(on)
	config, _ := json.Marshal(fields)
	return config
}

func meetingDraft(raw json.RawMessage) (json.RawMessage, *bool, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields[meetingSwitch] == nil {
		return raw, nil, nil
	}
	var want *bool
	if json.Unmarshal(fields[meetingSwitch], &want) != nil || want == nil {
		return nil, nil, fieldError(meetingSwitch, i18n.Err("extension-status.schema_boolean"))
	}
	delete(fields, meetingSwitch)
	rest, err := json.Marshal(fields)
	return rest, want, err
}
