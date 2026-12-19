package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/extensions/mail/program"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// programFixture adapts the standalone program's result type in tests that
// inject local storage, SMTP failures or a prepared move. No provider is registered.
type programFixture struct{ *program.Service }

func (programFixture) BindRun(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	bound, cancel := context.WithCancel(ctx)
	return bound, cancel, true
}

func openTestMail(t *testing.T, dir string, rows mailwire.Store) programFixture {
	t.Helper()
	box := secretkey.NewWithFallback(filepath.Join(dir, "secret.key"))
	s, err := program.Open(dir, rows, box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return programFixture{s}
}

func (s programFixture) CallApprovedSend(ctx context.Context, args json.RawMessage, files func(context.Context, string, json.RawMessage) bool) (proto.ToolResult, string) {
	result, ref := s.Service.CallApprovedSend(program.WithLanguage(ctx, string(i18n.From(ctx))), args, files)
	return proto.TextResult(result.Content[0].Text, result.IsError), ref
}

func (s programFixture) PrepareMove(ctx context.Context, args json.RawMessage) (string, mailwire.PreparedMove, error) {
	return s.Service.PrepareMove(program.WithLanguage(ctx, string(i18n.From(ctx))), args)
}

func testMail(t *testing.T) programFixture {
	return openTestMail(t, t.TempDir(), &mailRows{})
}

// The registry fixture uses the program's public tools and the real host gate.
// Changes uses CollectArchive with the test's mailbox, including injected faults.
type mailFixture struct{ h *Manager }

func (mailFixture) ID() string   { return mailID }
func (mailFixture) Name() string { return "邮件" }
func (mailFixture) Manifest() connector.Manifest {
	m := mailManifest()
	m.InboxSwitch = true
	m.Proxy = false
	m.Capabilities = []connector.Capability{connector.CapTools, connector.CapActions, connector.CapArchive}
	return m
}
func (mailFixture) tools(writes bool) []proto.Tool {
	var tools []proto.Tool
	for _, t := range (*program.Service)(nil).Tools() {
		if isMailAction(t.Name) == writes {
			tools = append(tools, proto.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
		}
	}
	return tools
}
func (c mailFixture) Tools() []proto.Tool   { return c.tools(false) }
func (c mailFixture) Actions() []proto.Tool { return c.tools(true) }
func (c mailFixture) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	s := c.h.mail.(programFixture)
	result := s.Call(program.WithLanguage(ctx, string(i18n.From(ctx))), name, args, nil)
	return toolText(proto.TextResult(result.Content[0].Text, result.IsError))
}
func (c mailFixture) CallJSON(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, bool, error) {
	return c.h.mail.CallJSON(ctx, name, args)
}
func (c mailFixture) Describe(ctx context.Context, name string, args json.RawMessage) (connector.Action, string, error) {
	return describeMail(ctx, c.h.mail, name, args)
}
func (c mailFixture) DoRef(ctx context.Context, name string, args json.RawMessage) (connector.DoResult, error) {
	return c.h.applyMail(ctx, c.h.mail, name, args)
}
func (c mailFixture) Do(ctx context.Context, name string, args json.RawMessage) (string, error) {
	result, err := c.DoRef(ctx, name, args)
	return result.Text, err
}

// mailRows keeps a test's mail accounts in memory (the mail_accounts table) and no settings.
func (m *mailRows) Setting(context.Context, string, any) (bool, error) { return false, nil }
func (m *mailRows) PutSetting(context.Context, string, any) error      { return nil }

// unknownMailAccount stands for the mail module's error for an account no longer connected (its UnknownAccountError):
// the same code and status, an error the core sees only through them.
type unknownMailAccount string

func (u unknownMailAccount) Error() string {
	return i18n.T(i18n.En, "mail-errors.account_unknown", i18n.Args{"account": string(u)})
}
func (unknownMailAccount) Code() string    { return "mail_account_unknown" }
func (unknownMailAccount) HTTPStatus() int { return http.StatusNotFound }

// Without the mail module (persona_without_mail, persona_core_only, or a missing installation) mail is absent: its
// routes answer 404, no mail_* tool reaches the agents or the assistant, and persona_settings has no mail.accounts.
func TestManagerWithoutMail(t *testing.T) {
	h := newTestManager(t)
	// The stable HTTP forwarder exists even when there is no approved installation.
	h.mail = h.mailClient(nil)
	h.connectors = connector.NewRegistry(nil)
	h.registerConfiguredConnectors()
	for _, assistant := range []bool{false, true} {
		for _, tl := range toolsForAgents(t, h, assistant) {
			if strings.HasPrefix(tl.Name, "mail_") {
				t.Errorf("assistant %v is offered %s without mail", assistant, tl.Name)
			}
		}
	}
	if h.connectors.Get("mail") != nil {
		t.Error("the mail connector is registered without mail")
	}
	for _, s := range h.selfSettings(context.Background()) {
		if strings.HasPrefix(s.key, "mail.") {
			t.Errorf("persona_settings lists %s without mail", s.key)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/mail/accounts", nil)
	if code, body := callReq(t, h.routes(), req, h.cfg.Token); code != http.StatusNotFound {
		t.Errorf("GET /api/v1/mail/accounts without mail: %d %v, want 404", code, body)
	}
}

// Tests that inject an in-memory account service use a local connector.
// Production only registers the standard program via attachExtensions.
func (h *Manager) registerConnectors() {
	if h.mail != nil {
		if err := h.addConnector(mailFixture{h: h}); err != nil {
			h.logf("mail fixture: %v", err)
		}
	}
	h.registerConfiguredConnectors()
}

func registerMailFixture(t *testing.T, h *Manager) {
	t.Helper()
	h.connectors = connector.NewRegistry(nil)
	if err := h.addConnector(mailFixture{h: h}); err != nil {
		t.Fatal(err)
	}
}
