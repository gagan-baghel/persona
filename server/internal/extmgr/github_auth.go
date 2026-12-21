package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Settings keeps the owner's choice of a computer's gh login or the device flow.
const githubAuthKey = "github_auth"

// The manager keeps the source choice even in builds without the GitHub module.
type githubAuth struct {
	Source  string `json:"source"`
	Machine string `json:"machine,omitempty"`
}

// githubMachine is a computer GitHub's token can come from, with its gh login as GitHub sees it.
type githubMachine struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	githubwire.MachineLogin
}

// githubAuthView is GET /api/v1/connectors/github/auth: the choice, the computers to choose from, and what the token
// in use may do (scopes are known once GitHub said; missing lists what the connector needs and does not have).
type githubAuthView struct {
	Source      string                     `json:"source"`
	Machine     string                     `json:"machine,omitempty"`
	Machines    []githubMachine            `json:"machines"`
	Scopes      []string                   `json:"scopes,omitempty"`
	ScopesKnown bool                       `json:"scopes_known"`
	Missing     []githubwire.RequiredScope `json:"missing,omitempty"`
}

// githubExtension returns the active GitHub program for the legacy account routes.
func (h *Manager) githubExtension() *proc.Conn {
	c, _ := h.connectors.Get(githubwire.ID).(*proc.Conn)
	return c
}

// githubChoice is the user's choice, kept from before; hub.json's github.auth.from_machine until they chose.
func (h *Manager) githubChoice(ctx context.Context) (githubAuth, bool) {
	var a githubAuth
	if h.store != nil {
		readCtx, cancel := context.WithTimeout(ctx, botSettingsReadTimeout)
		defer cancel()
		ok, err := h.store.Setting(readCtx, githubAuthKey, &a)
		if err != nil {
			return githubAuth{}, false // a failed read does not authorize the default computer
		}
		if ok {
			return a, true
		}
	}
	if cfg := h.cfg.GitHub; cfg.Configured() {
		return githubAuth{Source: githubwire.SourceMachine, Machine: cfg.Auth.FromMachine}, false
	}
	return githubAuth{Source: githubwire.SourceDevice}, false
}

// applyGitHubExtensionSource gives an extension's GitHub connector the user's choice (or hub.json's default); the
// connector asks for a computer's token itself (credentials.gh_token).
func (h *Manager) applyGitHubExtensionSource(ctx context.Context, c *proc.Conn, a githubAuth) (serve.AuthView, error) {
	src := serve.AuthSource{Source: a.Source}
	if a.Source == githubwire.SourceMachine && a.Machine != "" {
		src.Machine, src.MachineName = a.Machine, h.machineName(a.Machine)
	} else {
		src.Source = githubwire.SourceDevice
	}
	return c.SetAuth(ctx, src)
}

// Replay the existing owner choice and legacy defaults before the first poll.
func (h *Manager) githubExtensionTaken(ctx context.Context, c *proc.Conn, cs connectorSettings) {
	a, _ := h.githubChoice(ctx)
	if a.Source == "" {
		return
	}
	if _, err := h.applyGitHubExtensionSource(ctx, c, a); err != nil {
		h.logf("github: the extension's sign-in source: %v", err)
	}
	if _, chosen := cs.Options[githubwire.ID]; chosen || !c.Manifest().Has(connector.CapOptions) {
		return
	}
	if cfg := h.cfg.GitHub; cfg != nil {
		raw, _ := json.Marshal(cfg.Inbox)
		if err := c.SetOptions(raw); err != nil {
			h.logf("github: the extension's inbox settings: %v", err)
		}
	}
}

// The owner page lists all computers. Only the selected computer's credential
// may cross the process boundary via ghTokenFor.
func (h *Manager) githubAuthNow(ctx context.Context, c *proc.Conn) githubAuthView {
	av := h.githubExtensionAuth(ctx, c)
	v := githubAuthView{Source: av.Source, Machine: av.Machine, Scopes: av.Scopes, ScopesKnown: av.ScopesKnown}
	if v.ScopesKnown {
		v.Missing = githubMissingScopes(ctx, v.Scopes)
	}
	host, proxy := h.githubExtensionSettings()
	ms := h.machinesNow()
	out := make([]githubMachine, len(ms))
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i, m := range ms {
		out[i] = githubMachine{ID: m.cfg.ID, Name: cmp.Or(m.name(), m.cfg.ID)}
		if !m.isOnline() {
			out[i].State = "offline"
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].MachineLogin = h.probeGitHubLogin(ctx, host, proxy, h.ghToken(m.cfg.ID))
		}()
	}
	wg.Wait()
	v.Machines = out
	return v
}

func githubMissingScopes(ctx context.Context, scopes []string) []githubwire.RequiredScope {
	if slices.Contains(scopes, "repo") {
		return nil
	}
	lang := i18n.From(ctx)
	write := i18n.T(lang, "connector-github.no_write")
	if slices.Contains(scopes, "public_repo") {
		write = i18n.T(lang, "connector-github.public_write")
	}
	missing := []githubwire.RequiredScope{{Scope: "repo", Affects: []string{
		i18n.T(lang, "connector-github.private_read"), i18n.T(lang, "connector-github.private_checks"), write,
	}}}
	if !slices.Contains(scopes, "notifications") {
		missing = append(missing, githubwire.RequiredScope{Scope: "notifications", Affects: []string{i18n.T(lang, "connector-github.no_notifications")}})
	}
	return missing
}

// The legacy machine list and the connector RPC use different labels for
// the same failures. Only the RPC distinguishes a missing computer.
func githubTokenFailure(err error) (state, code string) {
	switch {
	case errors.Is(err, githubwire.ErrNoMachine):
		return "offline", serve.CodeNoMachine
	case errors.Is(err, githubwire.ErrOffline):
		return "offline", serve.CodeOffline
	case errors.Is(err, githubwire.ErrNodeTooOld):
		return "too_old", serve.CodeNodeTooOld
	case errors.Is(err, githubwire.ErrNoGh):
		return "no_gh", serve.CodeNoGh
	case errors.Is(err, githubwire.ErrNotSignedIn):
		return "not_signed_in", serve.CodeNotSignedIn
	}
	return "", ""
}

func (h *Manager) probeGitHubLogin(ctx context.Context, host, proxy string, fetch githubwire.TokenSource) githubwire.MachineLogin {
	host = githubAuthHost(host)
	token, err := fetch(ctx, host)
	if err != nil {
		if state, _ := githubTokenFailure(err); state != "" {
			return githubwire.MachineLogin{State: state}
		}
		return githubwire.MachineLogin{State: "error", Error: githubwire.Scrub(err.Error())}
	}
	root := h.githubExtAPIRoot()
	if host != "github.com" {
		root = "https://" + host + "/api/v3"
	}
	client, err := h.githubExtClient(proxy, root)
	if err != nil {
		return githubwire.MachineLogin{State: "error", Error: githubwire.Scrub(err.Error())}
	}
	resp, err := githubGET(ctx, client, root+"/user", token, nil)
	if err != nil {
		return githubwire.MachineLogin{State: "error", Error: githubwire.Scrub(err.Error())}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return githubwire.MachineLogin{State: "not_signed_in"}
	}
	var user struct{ Login string }
	if resp.StatusCode >= 300 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&user) != nil {
		return githubwire.MachineLogin{State: "error", Error: resp.Status}
	}
	m := githubwire.MachineLogin{State: "signed_in", Account: user.Login}
	if len(resp.Header.Values("X-OAuth-Scopes")) > 0 {
		for _, s := range strings.Split(resp.Header.Get("X-OAuth-Scopes"), ",") {
			if s = strings.TrimSpace(s); s != "" {
				m.Scopes = append(m.Scopes, s)
			}
		}
		m.Missing = githubMissingScopes(ctx, m.Scopes)
	}
	return m
}

var errNoGitHub = errors.New("no GitHub connector")

func (h *Manager) githubAuthRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/connectors/github/auth", func(w http.ResponseWriter, r *http.Request) {
		c := h.githubExtension()
		if c == nil {
			writeErr(w, http.StatusNotFound, errNoGitHub)
			return
		}
		writeJSON(w, h.githubAuthNow(r.Context(), c))
	})
	// Choose where the token comes from: {"source": "machine", "machine": "<id>"} or {"source": "device"}. Choosing
	// one leaves the other (the device flow's token is forgotten when a computer is chosen).
	api.HandleFunc("PUT /api/v1/connectors/github/auth", func(w http.ResponseWriter, r *http.Request) {
		var a githubAuth
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&a); err != nil {
			writeBodyErr(w, err, i18n.Err("configuration.bad_request"))
			return
		}
		switch {
		case a.Source == githubwire.SourceDevice:
			a.Machine = ""
		case a.Source == githubwire.SourceMachine && h.localMachine(a.Machine) != nil:
		default:
			writeErr(w, http.StatusBadRequest, i18n.Err("configuration.bad_request"))
			return
		}
		ch := h.connectorChange(githubwire.ID)
		ch.mu.Lock()
		c := h.githubExtension()
		if c == nil {
			ch.mu.Unlock()
			writeErr(w, http.StatusNotFound, errNoGitHub)
			return
		}
		if h.store != nil {
			if err := h.store.PutSetting(r.Context(), githubAuthKey, a); err != nil {
				ch.mu.Unlock()
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
		}
		h.clearGitHubExtToken()
		_, err := h.applyGitHubExtensionSource(r.Context(), c, a)
		ch.mu.Unlock()
		detail := map[string]any{"source": a.Source}
		if a.Machine != "" {
			detail["machine"] = a.Machine
		}
		h.auditConnector(r.Context(), c.ID(), auditConnectorAuthSource, detail)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, h.githubAuthNow(r.Context(), c))
	})
}

func githubAuthHost(host string) string {
	return strings.ToLower(cmp.Or(host, "github.com"))
}

// ghTokenFor gives the admitted program the selected computer's credential
// for the configured host. Recheck the grant after the computer answers.
func (h *Manager) ghTokenFor(ctx context.Context, machine, host string) (string, error) {
	host = githubAuthHost(host)
	allowed := func() bool {
		a, _ := h.githubChoice(ctx)
		if a.Source != githubwire.SourceMachine || machine == "" || a.Machine != machine {
			return false
		}
		configured, _ := h.githubExtensionSettings()
		return githubAuthHost(configured) == host
	}
	denied := &rpc.Error{Code: serve.CodeNotPermitted, Message: i18n.T(i18n.From(ctx), "http-status.forbidden")}
	if !allowed() {
		return "", denied
	}
	tok, err := h.ghToken(machine)(ctx, host)
	if err == nil {
		// A computer can answer after its owner switched sources.
		if !allowed() {
			return "", denied
		}
		return tok, nil
	}
	if _, code := githubTokenFailure(err); code != "" {
		return "", &rpc.Error{Code: code, Message: err.Error()}
	}
	return "", err
}

// Migrate once per installation so a cleared key stays cleared. An older
// boolean marker applies only while the installation holds a migrated key.
const githubMigratedKey = "github.migrated_to_extension"

// githubInstall names one install of an extension: its id and when it was installed, in Unix seconds as the database
// keeps it. Keep that marker when a built-in serves the same installation.
func githubInstall(p *extension.Extension) string {
	builtin := p.Record.Source == extension.SourceBuiltin && !p.Record.SupersedesPackage()
	if builtin || p.Record.VerifiedBuiltinPredecessor() || p.Record.InstalledAt.IsZero() {
		return p.Record.ID
	}
	return fmt.Sprintf("%s@%d", p.Record.ID, p.Record.InstalledAt.Unix())
}

// trustedGitHub reserves the connector for the exact same-ID installation.
// Never follow an alias to another package for host or proxy settings.
func (h *Manager) githubInstallation() *extension.Extension {
	if h.extensions == nil || h.extensions.reg == nil {
		return nil
	}
	return h.extensions.reg.SnapshotExact(githubwire.ID)
}

// Startup and live enable both migrate the exact local provider admitted for
// credentials. A settings write can restart it before SaveConfig returns.
func (h *Manager) migrateGitHubConfig(ctx context.Context) bool {
	gh := h.cfg.GitHub
	if gh == nil || (gh.Proxy == "" && gh.Auth.Host == "") || h.store == nil {
		return false
	}
	p := h.githubInstallation()
	if p == nil || !h.trustedGitHub(p.Record, p.Full) {
		return false
	}
	install := githubInstall(p)
	var done any
	if ok, err := h.store.Setting(ctx, githubMigratedKey, &done); !ok || err != nil {
		done = nil
	}
	if done == install {
		return false
	}
	reg := h.extensions.reg
	saved, revision := reg.ConfigSnapshot(p)
	cfg := map[string]any{}
	_ = json.Unmarshal(saved, &cfg)
	defaults := map[string]string{"proxy": gh.Proxy, "host": gh.Auth.Host}
	moved := false
	for key, value := range defaults {
		if value == "" || p.Schema == nil || !slices.ContainsFunc(p.Schema.Fields, func(f extension.Field) bool {
			return f.Name == key
		}) {
			continue
		}
		if cur, _ := cfg[key].(string); cur != "" {
			if done == true { // Older hubs marked all installs together.
				return false
			}
			continue
		}
		cfg[key], moved = value, true
	}
	if moved {
		raw, _ := json.Marshal(cfg)
		if _, err := reg.SaveConfig(ctx, githubwire.ID, raw, "hub", true, revision); err != nil {
			h.logf("github: moving manager.json's github.proxy / auth.host into the extension's settings: %v", err)
			return false
		}
		h.logf("github: manager.json's github.proxy / auth.host moved into the settings for %s", p.Full.Name)
	}
	if err := h.store.PutSetting(ctx, githubMigratedKey, install); err != nil {
		h.logf("github: marking the move done: %v", err)
	}
	return moved
}
