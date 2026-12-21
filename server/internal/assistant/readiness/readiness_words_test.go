package readiness

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// The readiness's words and bounds, which need no Host: the probe's bound the clients wait past, and the steps the
// turn errors that are nobody's setup to fix give (each in every language, none holding the main conversation in
// setup).

// What a probe may take on the hub, which the clients wait past: web/src/lib/readiness.ts PROBE_HUB_MS and the probe's
// line in docs/protocol/protocol.md ("Main chat readiness") say 202 s. A change here needs them changed too.
func TestReadinessProbeBoundIsWhatClientsWait(t *testing.T) {
	if got := readinessTargetWait + models.HealthCheckTimeout + WaitGet; got != 202*time.Second {
		t.Fatalf("a probe takes up to %v on the hub: change PROBE_HUB_MS and the protocol doc to match", got)
	}
}

func TestImageLimitReadinessDoesNotBlock(t *testing.T) {
	if Blocks(ReadinessStep{State: StepProblem, Code: proto.TurnErrorImagesTooLarge}) {
		t.Fatal("images_too_large must not hold the main conversation in setup mode")
	}
	s := New(nil)
	titles := map[string]bool{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		st := s.readinessStep(lang, StepModel, StepProblem, proto.TurnErrorImagesTooLarge, "mac", "gw", "")
		if st.Title == "" || strings.Contains(st.Title, "images_too_large") || st.Detail == "" || strings.Contains(st.Detail, "images_too_large") {
			t.Errorf("%s: missing localization: %q / %q", lang, st.Title, st.Detail)
		}
		if st.Action != nil {
			t.Errorf("%s: unexpected model-setup action %+v", lang, st.Action)
		}
		titles[st.Title] = true
	}
	if len(titles) != 3 {
		t.Errorf("expected distinct localized titles in en/zh-Hans/ja, got %v", titles)
	}
}

func TestMediaBudgetExceededReadinessDoesNotBlock(t *testing.T) {
	checkChatRecovery(t, proto.TurnErrorMediaBudgetExceeded)
}

func TestContextStalledReadinessDoesNotBlock(t *testing.T) {
	checkChatRecovery(t, proto.TurnErrorContextStalled)
}

func checkChatRecovery(t *testing.T, code string) {
	t.Helper()
	if Blocks(ReadinessStep{State: StepProblem, Code: code}) {
		t.Fatalf("%s must not hold the main conversation in setup mode", code)
	}
	s := New(nil)
	titles := map[string]bool{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		st := s.readinessStep(lang, StepModel, StepProblem, code, "mac", "agy", "")
		if st.Title == "" || strings.Contains(st.Title, code) || st.Detail == "" || strings.Contains(st.Detail, code) {
			t.Errorf("%s: missing localization: %q / %q", lang, st.Title, st.Detail)
		}
		if st.Action != nil {
			t.Errorf("%s: unexpected model-setup action %+v", lang, st.Action)
		}
		titles[st.Title] = true
	}
	if len(titles) != 3 {
		t.Errorf("expected distinct localized titles in en/zh-Hans/ja, got %v", titles)
	}
}

// context_too_long mirrors images_too_large in readiness: the StepProblem does not block setup, the localized step
// has real copy in every language and no model-settings action.
func TestContextTooLongReadinessDoesNotBlock(t *testing.T) {
	if Blocks(ReadinessStep{State: StepProblem, Code: proto.TurnErrorContextTooLong}) {
		t.Fatal("context_too_long must not hold the main conversation in setup mode")
	}
	s := New(nil)
	titles := map[string]bool{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		st := s.readinessStep(lang, StepModel, StepProblem, proto.TurnErrorContextTooLong, "mac", "gw", "")
		if st.Title == "" || strings.Contains(st.Title, "context_too_long") || st.Detail == "" || strings.Contains(st.Detail, "context_too_long") {
			t.Errorf("%s: missing localization: %q / %q", lang, st.Title, st.Detail)
		}
		if st.Action != nil {
			t.Errorf("%s: unexpected model-setup action %+v", lang, st.Action)
		}
		titles[st.Title] = true
	}
	if len(titles) != 3 {
		t.Errorf("expected distinct localized titles in en/zh-Hans/ja, got %v", titles)
	}
}

func TestUpstreamUnavailableReadinessStaysNonBlockingInAllLocales(t *testing.T) {
	if Blocks(ReadinessStep{State: StepProblem, Code: proto.TurnErrorUpstreamUnavailable}) {
		t.Fatal("upstream_unavailable must not put readiness into setup mode or block sending")
	}
	s := New(nil)
	titles := map[string]bool{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		st := s.readinessStep(lang, StepModel, StepProblem, proto.TurnErrorUpstreamUnavailable, "mac", "gw", "test_assistant")
		if st.Title == "" || strings.Contains(st.Title, "upstream_unavailable") ||
			st.Detail == "" || strings.Contains(st.Detail, "upstream_unavailable") ||
			st.Action == nil || st.Action.ID != "test_assistant" {
			t.Fatalf("%s: %+v", lang, st)
		}
		titles[st.Title] = true
	}
	if len(titles) != 3 {
		t.Fatalf("expected 3 distinct localized titles, got %v", titles)
	}
}

// Readiness words it in every language, offers trying again rather than setting up a model, and does not hold the
// main conversation in setup. Only a node that announces assistant_tool_search_fallback sends every tool there from
// now on, so only for one the words say so; an older node's (or one the manager cannot ask, for which the Host says no:
// the root's TestReadinessHostNodeAnnounced) are plain retry advice.
func TestToolSearchRefusalReadinessStep(t *testing.T) {
	d := assistantwire.Device{ID: "mac", Name: "mac"}
	for _, tc := range []struct {
		name     string
		s        *Component
		fallback bool
	}{
		{"a node that falls back", New(toolSearchHost{announced: true}), true},
		{"an older node", New(toolSearchHost{}), false},
	} {
		details := map[string]bool{}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			st := tc.s.toolSearchWords(lang, d, tc.s.readinessStep(lang, StepModel, StepProblem, proto.TurnErrorToolSearchUnsupported, "mac", "gw", "test_assistant"))
			if st.Title == "" || strings.Contains(st.Title, "tool_search_unsupported") || st.Detail == "" || strings.Contains(st.Detail, "tool_search_unsupported") {
				t.Errorf("%s, %s: %q / %q", tc.name, lang, st.Title, st.Detail)
			}
			details[st.Detail] = true
			if lang == i18n.En && strings.Contains(st.Detail, "every tool") != tc.fallback {
				t.Errorf("%s: %q", tc.name, st.Detail)
			}
		}
		if len(details) != 3 {
			t.Errorf("%s: not worded in each language: %v", tc.name, details)
		}
	}
	other := New(toolSearchHost{announced: true}).toolSearchWords(i18n.En, d,
		New(nil).readinessStep(i18n.En, StepModel, StepProblem, proto.TurnErrorModelRoute, "mac", "gw", "connect_model"))
	if strings.Contains(other.Detail, "every tool") {
		t.Errorf("another code took the tool-search words: %q", other.Detail)
	}
	if Blocks(ReadinessStep{State: StepProblem, Code: proto.TurnErrorToolSearchUnsupported}) {
		t.Error("a tool-search refusal holds the main conversation in setup")
	}
}

// toolSearchHost is a Host whose computer's node announced assistant_tool_search_fallback when announced; the words
// ask it nothing else.
type toolSearchHost struct {
	Host
	announced bool
}

func (h toolSearchHost) NodeAnnounced(_, capability string) bool {
	return h.announced && capability == nodeproto.AssistantToolSearchFallback
}
