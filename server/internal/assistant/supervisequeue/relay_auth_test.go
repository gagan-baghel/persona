package supervisequeue_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestClassifyRelayFailureAgyAuthRequiredAsSetup(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  *rpc.Error
	}{
		{
			name: "coded agy_not_logged_in",
			err: &rpc.Error{
				Code:    proto.CodeAgyNotLoggedIn,
				Message: `Antigravity launcher "agy@work" is not signed in`,
				Data:    json.RawMessage(`{"delivered":"none","retryable":false,"launcher":"agy@work"}`),
			},
		},
		{
			name: "legacy auth_required",
			err:  &rpc.Error{Code: "auth_required", Message: "Native Antigravity authentication refresh failed."},
		},
		{
			name: "legacy uncoded Authentication required",
			err:  &rpc.Error{Code: "", Message: "Authentication required"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := supervisequeue.ClassifyRelayFailure(tc.err, tc.err.Code, true, "switching", "machine_offline", "node_closed")
			if got != supervisequeue.FailureSetup {
				t.Fatalf("ClassifyRelayFailure(%q) = %d, want FailureSetup (%d)", tc.err.Code, got, supervisequeue.FailureSetup)
			}
			if !supervisequeue.SendNotTaken(tc.err, got, tc.err.Code, "machine_offline") {
				t.Fatalf("SendNotTaken(%q) = false, want true", tc.err.Code)
			}
		})
	}

	if got := supervisequeue.ExtractMissingLauncher(&rpc.Error{
		Code: proto.CodeAgyNotLoggedIn,
		Data: json.RawMessage(`{"delivered":"none","launcher":"agy@work"}`),
	}, proto.CodeAgyNotLoggedIn); got != "agy@work" {
		t.Fatalf("ExtractMissingLauncher with data.launcher = %q, want agy@work", got)
	}
	if got := supervisequeue.ExtractMissingLauncher(&rpc.Error{Code: proto.CodeAgyNotLoggedIn}, proto.CodeAgyNotLoggedIn); got != "Antigravity" {
		t.Fatalf("ExtractMissingLauncher fallback = %q, want Antigravity", got)
	}

	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		named := supervisequeue.SetupHeldNotice(lang, "m1", "conv1", "Ops", proto.CodeAgyNotLoggedIn, "agy@work")
		if named.Title == "" || strings.HasPrefix(named.Title, "assistant-conversations.") {
			t.Fatalf("%s unresolved title: %q", lang, named.Title)
		}
		if !strings.Contains(named.Body, "Ops") || !strings.Contains(named.Body, "agy@work") {
			t.Fatalf("%s named notice missing conversation or launcher: %q", lang, named.Body)
		}
		generic := supervisequeue.SetupHeldNotice(lang, "m1", "conv1", "Ops", proto.CodeAgyNotLoggedIn, "")
		if !strings.Contains(generic.Body, "Ops") || !strings.Contains(generic.Body, "Antigravity") {
			t.Fatalf("%s generic notice missing conversation or Antigravity: %q", lang, generic.Body)
		}
	}
}

func TestLegacySignInNoticeDropsProviderDetails(t *testing.T) {
	err := &rpc.Error{
		Code: "auth_required", Message: "command not found: private-value",
		Data: json.RawMessage(`{"launcher":"/private-value"}`),
	}
	if got := supervisequeue.ExtractMissingLauncher(err, err.Code); got != "Antigravity" {
		t.Fatalf("unsafe launcher fallback = %q", got)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		got := supervisequeue.SetupHeldNotice(lang, "m1", "conv1", "Ops", err.Code, "/private-value")
		want := supervisequeue.SetupHeldNotice(lang, "m1", "conv1", "Ops", proto.CodeAgyNotLoggedIn, "")
		if got.Title != want.Title || got.Body != want.Body {
			t.Fatalf("%s legacy notice: %q %q", lang, got.Title, got.Body)
		}
	}
}
