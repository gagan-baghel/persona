package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/i18n"
)

func sandboxProfile(program *extension.Extension) *extension.Extension {
	if program.SpeechProvider() == nil {
		return program
	}
	profile := *program
	profile.Record.Source, profile.Record.MarketKey = extension.SourceInstalled, ""
	profile.Record.Granted.Hub = nil
	return &profile
}

func (ps *extensions) restrictSpeechEgress(id string, spec *host.Spec) error {
	wrap := spec.Wrap
	proxy := ps.sandboxes.proxyIfStarted()
	if wrap == nil || proxy == nil {
		return i18n.Err("extension-status.sandbox_unavailable")
	}
	spec.Wrap = func(command string, args []string) (string, []string, []string, error) {
		name, argv, env, err := wrap(command, args)
		if err == nil && !proxy.RestrictToHosts(id) {
			return "", nil, nil, extension.ErrSettingsMoved
		}
		return name, argv, env, err
	}
	return nil
}

func (ps *extensions) speechProviderView(ctx context.Context, program *extension.Extension, view *ExtensionView) {
	provider := program.SpeechProvider()
	if provider == nil || !program.Record.Enabled || view.Status == host.StateError || view.Status == extensionIncompatible ||
		view.Status == extensionNeedsSetup || ps.reg.SecretsSet(ctx, program)[provider.Credential] {
		return
	}
	secret := program.L10n.Secret(ps.h.contextLang(ctx), program.Full.Secrets[0])
	view.Status, view.NeedsSetup = extensionNeedsSetup, append(view.NeedsSetup, secret.Title)
}

func (ps *extensions) meetingTranscription(ctx context.Context, program *extension.Extension, want *bool) (bool, error) {
	cid := program.SpeechProvider().MeetingTranscription
	ref := program.Record.ID + "/" + cid
	caller := assistantCaller(ps.h.callAssistant)
	current, err := buswire.Call(ctx, caller, assistantwire.MeetingTranscriptionChoiceMethod, assistantwire.MeetingTranscriptionChoose{})
	on := current.Extension == ref
	if err != nil || want == nil || on == *want {
		return on, err
	}
	live, epoch := ps.reg.SnapshotExactWithSettingsEpoch(program.Record.ID)
	who := principalOf(ctx)
	if who.Role != roleFull || who.Extension != "" || live == nil || epoch%2 != 0 || !live.SpeechAllowed() ||
		live.Full != program.Full || live.Record.StorageKey() != program.Record.StorageKey() || !live.Record.InstalledAt.Equal(program.Record.InstalledAt) ||
		*want && !slices.Contains(live.Manifest.Items(transcriptionPoint), cid) {
		return false, extension.ErrSettingsMoved
	}
	choice, err := buswire.Call(ctx, caller, assistantwire.MeetingTranscriptionChoiceMethod,
		assistantwire.MeetingTranscriptionChoose{Set: true, Use: *want, Extension: ref})
	return choice.Extension == ref, err
}

func (ps *extensions) currentSpeechProvider(program *extension.Extension, runtime *hubExtension) bool {
	live, epoch := ps.reg.SnapshotExactWithSettingsEpoch(program.Record.ID)
	return runtime != nil && runtime.settingsEpoch != nil && epoch%2 == 0 && epoch == *runtime.settingsEpoch &&
		sameExtensionRevision(live, program) && live.Record.StorageKey() == program.Record.StorageKey() && live.SpeechAllowed() &&
		ps.runtimeAt(program.Record.ID) == runtime
}

func (ps *extensions) bindSpeechProvider(program *extension.Extension, runtime *hubExtension, spec *host.Spec, published <-chan struct{}) {
	initialize := spec.Init
	spec.PrivateOutput = true
	spec.Init = func(ctx context.Context) (extension.InitializeParams, error) {
		select {
		case <-published:
		case <-ctx.Done():
			return extension.InitializeParams{}, ctx.Err()
		}
		if !ps.currentSpeechProvider(program, runtime) {
			return extension.InitializeParams{}, extension.ErrSettingsMoved
		}
		params, err := initialize(ctx)
		if !ps.currentSpeechProvider(program, runtime) {
			return extension.InitializeParams{}, extension.ErrSettingsMoved
		}
		runtime.speechReady.Store(err == nil && params.Secrets[program.SpeechProvider().Credential] != "")
		return params, err
	}
}

func (ps *extensions) checkProviderSettings(ctx context.Context, program *extension.Extension, config json.RawMessage, secrets map[string]string) error {
	if program.SpeechProvider() == nil {
		return ps.settingsCheck(ctx, program, config, secrets)
	}
	defer ps.lockRuntime(program.Record.ID)()
	runtime := ps.runtimeAt(program.Record.ID)
	if !ps.currentSpeechProvider(program, runtime) || runtime.proc == nil {
		return extension.ErrSettingsMoved
	}
	err := ps.settingsCheck(ctx, program, config, secrets)
	if !ps.currentSpeechProvider(program, runtime) {
		return extension.ErrSettingsMoved
	}
	var refused settingsCheckFailed
	if errors.As(err, &refused) {
		return settingsCheckFailed{i18n.T(ps.h.contextLang(ctx), "hub-extension_settings.check_failed_plain")}
	}
	return err
}

type speechTransport struct {
	*http.Transport
	point   string
	program *extension.Extension
	runtime *hubExtension
	host    *extensions
}

func (ps *extensions) fenceSpeechHTTP(program *extension.Extension, runtime *hubExtension) {
	runtime.client.Transport = speechTransport{runtime.client.Transport.(*http.Transport), transcriptionPoint, program, runtime, ps}
	runtime.proxy.Transport = speechTransport{runtime.proxyTransport, "speech", program, runtime, ps}
}

func (transport speechTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	deny := func(status int) (*http.Response, error) {
		if request.Body != nil {
			request.Body.Close()
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: make(http.Header), Body: http.NoBody, Request: request}, nil
	}
	parts := strings.Split(request.URL.Path, "/")
	if request.URL.Host != "plugin" || len(parts) != 4 || parts[0] != "" || parts[1] != transport.point || !slices.Contains(transport.program.Manifest.Items(transport.point), parts[2]) {
		return deny(http.StatusNotFound)
	}
	info := parts[3] == "info" && request.Method == http.MethodGet
	if transport.point == transcriptionPoint {
		if !info && (parts[3] != "ws" || request.Method != http.MethodGet) {
			return deny(http.StatusNotFound)
		}
	} else {
		who := principalOf(request.Context())
		if who.Role != roleFull || who.Extension != "" {
			return deny(http.StatusForbidden)
		}
		if !info {
			if parts[3] != "speak" || request.Method != http.MethodPost {
				return deny(http.StatusNotFound)
			}
			if request.Body == nil {
				return deny(http.StatusBadRequest)
			}
			body, err := io.ReadAll(io.LimitReader(request.Body, (64<<10)+1))
			if len(body) > 64<<10 {
				return deny(http.StatusRequestEntityTooLarge)
			}
			if err != nil || wire.ValidateJSON("SpeechSpeakParams", body) != nil {
				return deny(http.StatusBadRequest)
			}
			request.Body.Close()
			request = request.Clone(request.Context())
			request.Body = io.NopCloser(bytes.NewReader(body))
		}
	}
	generation := transport.runtime.proc.Generation()
	if generation == 0 || !transport.host.currentSpeechProvider(transport.program, transport.runtime) ||
		!info && !transport.runtime.speechReady.Load() {
		return deny(http.StatusServiceUnavailable)
	}
	response, err := transport.Transport.RoundTrip(request)
	if err == nil && (generation != transport.runtime.proc.Generation() || !transport.host.currentSpeechProvider(transport.program, transport.runtime)) {
		response.Body.Close()
		return nil, extension.ErrSettingsMoved
	}
	return response, err
}
