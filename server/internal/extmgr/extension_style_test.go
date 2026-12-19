package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The tone-card calls (extension_style.go): style.resolve only with style.read (the legacy full-hub grant covers it),
// style.current only with style.read granted by name (it reads every card and binding), style.propose and
// style.proposal only with style.write granted by name, forwarded to the manager as they came with the caller's id out
// of band.
func TestExtensionStyleCallsNeedTheirGrant(t *testing.T) {
	h := newTestManager(t)
	reader := kbExtensionSpec(t, h, "example-style-reader", extension.Permissions{Hub: []string{extension.ScopeStyleRead}})
	writer := kbExtensionSpec(t, h, "example-style-writer", extension.Permissions{Hub: []string{extension.ScopeStyleWrite}})
	full := kbExtensionSpec(t, h, "example-full", extension.Permissions{HubAPI: true})
	entries := kbExtensionSpec(t, h, "example-entries", extension.Permissions{Hub: []string{extension.ScopeAssistantEntriesRead,
		extension.ScopeAssistantEntriesWrite, extension.ScopeAssistantRead}})
	var mu sync.Mutex
	var asked []string
	h.opts.Assistant = func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, assistantwire.ToneCaller(ctx)+" "+method+" "+string(params))
		return json.RawMessage(`{"revision":3,"future_field":true}`), nil
	}
	reads := []string{assistantwire.MethodStyleResolve, assistantwire.MethodStyleCurrent}
	writes := []string{assistantwire.MethodStylePropose, assistantwire.MethodStyleProposal}
	params := json.RawMessage(`{"surface":"main_chat"}`)
	denied := func(name string, handle func(context.Context, string, json.RawMessage) (any, error), methods []string, scope string) {
		t.Helper()
		for _, method := range methods {
			_, err := handle(context.Background(), method, params)
			var re *rpc.Error
			if !errors.As(err, &re) || re.Code != extension.CodePermissionDenied || !strings.Contains(string(re.Data), `"`+scope+`"`) {
				t.Fatalf("%s %s: %v, want permission_denied naming %s", name, method, err, scope)
			}
		}
	}
	denied("full-hub", full.Handle, writes, extension.ScopeStyleWrite)
	denied("full-hub", full.Handle, []string{assistantwire.MethodStyleCurrent}, extension.ScopeStyleRead)
	denied("entries", entries.Handle, reads, extension.ScopeStyleRead)
	denied("entries", entries.Handle, writes, extension.ScopeStyleWrite)
	denied("style.read", reader.Handle, writes, extension.ScopeStyleWrite)
	denied("style.write", writer.Handle, reads, extension.ScopeStyleRead)
	if len(asked) != 0 {
		t.Fatalf("a denied call reached the manager: %v", asked)
	}
	for _, method := range reads {
		out, err := reader.Handle(context.Background(), method, params)
		if raw, ok := out.(json.RawMessage); err != nil || !ok || string(raw) != `{"revision":3,"future_field":true}` {
			t.Fatalf("%s: %T %s (%v)", method, out, raw, err)
		}
	}
	if _, err := full.Handle(context.Background(), assistantwire.MethodStyleResolve, params); err != nil {
		t.Fatalf("full-hub style.resolve: %v", err)
	}
	for _, method := range writes {
		if _, err := writer.Handle(context.Background(), method, params); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	want := []string{
		`example-style-reader style.resolve {"surface":"main_chat"}`,
		`example-style-reader style.current {"surface":"main_chat"}`,
		`example-full style.resolve {"surface":"main_chat"}`,
		`example-style-writer style.propose {"surface":"main_chat"}`,
		`example-style-writer style.proposal {"surface":"main_chat"}`,
	}
	if strings.Join(asked, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the manager got\n%s\nwant\n%s", strings.Join(asked, "\n"), strings.Join(want, "\n"))
	}
	h.extensions.reg.Get("example-style-writer").Record.Enabled = false
	if _, err := writer.Handle(context.Background(), assistantwire.MethodStylePropose, params); err == nil {
		t.Fatal("a switched-off extension still proposes")
	}
}

// An offline manager is assistant_offline, coded so a program can try again.
func TestExtensionStyleCallOffline(t *testing.T) {
	h := newTestManager(t)
	reader := kbExtensionSpec(t, h, "example-style-reader", extension.Permissions{Hub: []string{extension.ScopeStyleRead}})
	h.opts.Assistant = nil
	_, err := reader.Handle(context.Background(), assistantwire.MethodStyleResolve, json.RawMessage(`{"surface":"push"}`))
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != assistantwire.CodeAssistantOffline {
		t.Fatalf("offline manager: %v", err)
	}
}

// The sources the owner marked internal for the tone cards are the internal_sources settings of the extensions granted
// style.write by name, the ones that write the cards; a reader's settings count for nothing, and no manager has none.
func TestToneInternalSourcesComeFromTheCardWriters(t *testing.T) {
	h := newTestManager(t)
	kbExtensionSpec(t, h, "example-style-reader", extension.Permissions{Hub: []string{extension.ScopeStyleRead}})
	kbExtensionSpec(t, h, "example-style-writer", extension.Permissions{Hub: []string{extension.ScopeStyleWrite}})
	h.extensions.reg.Get("example-style-reader").Record.Config = json.RawMessage(`{"internal_sources":["wechat"]}`)
	h.extensions.reg.Get("example-style-writer").Record.Config = json.RawMessage(`{"internal_sources":["lark","larksync"]}`)
	if got := h.ToneInternalSources(context.Background()); strings.Join(got, ",") != "lark,larksync" {
		t.Fatalf("internal sources: %q", got)
	}
	if got := (*Manager)(nil).ToneInternalSources(context.Background()); got != nil {
		t.Fatalf("no manager: %q", got)
	}
}
