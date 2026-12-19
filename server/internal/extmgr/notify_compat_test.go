package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestLiveRuntimeInfo(test *testing.T) {
	manager := newTestManager(test)
	zone, lang := "", i18n.En
	manager.opts.Timezone = func() string { return zone }
	manager.opts.Lang = func() i18n.Lang { return lang }
	spec := kbExtensionSpec(test, manager, "sample-clock", extension.Permissions{})
	for _, name := range []string{"", "Invalid/Zone", "Local", "America/New_York"} {
		zone = name
		want := ""
		if name == "America/New_York" {
			want = name
		}
		init, err := spec.Init(test.Context())
		if err != nil || init.Hub.Timezone != want || init.Hub.Locale != "en" {
			test.Fatalf("%q: zone=%q locale=%q err=%v", name, init.Hub.Timezone, init.Hub.Locale, err)
		}
		ctxRes, err := spec.Handle(test.Context(), "hub.context", nil)
		ctxInfo, ok := ctxRes.(extension.HubInfo)
		if err != nil || !ok || ctxInfo.Timezone != want || ctxInfo.Locale != "en" {
			test.Fatalf("%q hub.context: info=%+v ok=%v err=%v", name, ctxInfo, ok, err)
		}
	}
	zone, lang = "Asia/Tokyo", i18n.Ja
	manager.Hello(json.RawMessage(`{"notify_occurrences":true}`))
	result, err := spec.Handle(test.Context(), "hub.context", nil)
	info, ok := result.(extension.HubInfo)
	if err != nil || !ok || info.Timezone != zone || info.Locale != "ja" || info.Token != "" || !slices.Equal(info.Capabilities, []string{"notify_occurrences"}) {
		test.Fatalf("live regional settings or capabilities missing: %v", err)
	}
}

type legacyNotifyBus struct {
	Host
	requests []assistantwire.Notification
}

func (legacy *legacyNotifyBus) Call(ctx context.Context, method string, params, out any) error {
	if method != assistantwire.MethodNotify {
		return legacy.Host.Call(ctx, method, params, out)
	}
	legacy.requests = append(legacy.requests, params.(assistantwire.NotifyRequest).Notification)
	if len(legacy.requests) == 1 {
		return context.DeadlineExceeded
	}
	out.(*assistantwire.NotifyResult).OK = true
	return nil
}

func TestLegacyOccurrenceUsesTrustedInstallation(test *testing.T) {
	manager := newTestManager(test)
	legacy := &legacyNotifyBus{Host: manager.opts.Hub}
	manager.opts.Hub = legacy
	manager.Hello(json.RawMessage(`{}`))
	ctx := test.Context()
	start := func(id string, grants extension.Permissions) host.Spec {
		test.Helper()
		kbExtensionSpec(test, manager, id, grants)
		entry := manager.extensions.reg.GetExact(id)
		entry.Record.InstalledAt, entry.Record.Source = time.Now(), extension.SourceInstalled
		spec, err := manager.extensions.specOf(ctx, entry, &hubExtension{id: id})
		if err != nil {
			test.Fatal(err)
		}
		init, err := spec.Init(ctx)
		if err != nil || !slices.Contains(init.Hub.Capabilities, "notify_compat") || slices.Contains(init.Hub.Capabilities, "notify_occurrences") {
			test.Fatalf("legacy hello: %v", err)
		}
		return spec
	}
	const valid = `{"title":"Ready","body":"Open","push_level":"P2","occurrence_key":"ready:2026-W53","destination":{"review":"2026-W53"}}`
	denied := func(spec host.Spec, body string) {
		test.Helper()
		before := len(legacy.requests)
		if _, err := spec.Handle(ctx, "notify.compat", json.RawMessage(body)); err == nil || len(legacy.requests) != before {
			test.Fatalf("unsafe compatibility send: %s", body)
		}
	}
	denied(start("sample-blanket", extension.Permissions{HubAPI: true}), valid)
	denied(start("sample-reader", extension.Permissions{Hub: []string{extension.ScopeTodosRead}}), valid)
	grants := extension.Permissions{Hub: []string{extension.ScopeNotify}}
	spec := start("sample-alerts", grants)
	for _, body := range []string{
		`{"title":"Alert","occurrence_key":"one","destination":{"review":"../other"}}`,
		`{"title":"Alert","occurrence_key":"one","destination":{"review":"2026-W53"},"link":"/other"}`,
		`{"title":"Alert","occurrence_key":"one","destination":{"review":"2026-W53"},"route":"/other"}`,
		`{"title":"Alert","destination":{"review":"2026-W53"}}`,
		`{"title":"Alert","occurrence_key":"one","destination":{"review":"2026-W53"},"category":"muted"}`,
	} {
		denied(spec, body)
	}
	if _, err := spec.Handle(ctx, "notify.compat", json.RawMessage(valid)); !errors.Is(err, context.DeadlineExceeded) || len(legacy.requests) != 1 {
		test.Fatalf("lost response: %v", err)
	}
	first := legacy.requests[0]
	if first.Kind != assistantwire.NotifyPush || first.ID == "" || first.RelatedKey != first.ID || first.Link != "/reviews/2026-W53" || first.Level != "P2" || first.Subtitle != "Example" {
		test.Fatalf("wrong projection: %+v", first)
	}
	if spec.Release != nil {
		spec.Release()
	}
	denied(spec, valid)
	if _, err := spec.Init(ctx); err != nil {
		test.Fatal(err)
	}
	if _, err := spec.Handle(ctx, "notify.compat", json.RawMessage(valid)); err != nil || len(legacy.requests) != 2 || legacy.requests[1].ID != first.ID {
		test.Fatalf("retry lost identity: %v", err)
	}
	other := start("other-alerts", grants)
	if _, err := other.Handle(ctx, "notify.compat", json.RawMessage(valid)); err != nil || len(legacy.requests) != 3 || legacy.requests[2].ID == first.ID {
		test.Fatalf("shared installation namespace: %v", err)
	}
	manager.Hello(json.RawMessage(`{"notify_occurrences":true}`))
	denied(spec, valid)
	manager.Hello(json.RawMessage(`{}`))
	manager.extensions.reg.GetExact("sample-alerts").Record.Granted.Hub = nil
	denied(spec, valid)
}
