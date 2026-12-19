package extmgr

// The code_intelligence extension point (docs/extensions/extensions.md "Code intelligence for the file viewer"): the
// built-in file viewer asks the first enabled provider where a name is defined or implemented, where it is used, what
// it is and what a file holds, on one computer's files. Only a device with full credentials may ask: reading a
// computer's sources is the same reach as the /file routes. The provider decides which paths it reads; the manager
// only checks their form, bounds every answer and turns the provider's codes into the routes' (CodeIntelRouteErrorCode).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	// codeIntelStatusTimeout bounds code_intel.status: the viewer asks it when it opens a file.
	codeIntelStatusTimeout = 5 * time.Second
	// codeIntelBodyMost is the largest request body the routes read.
	codeIntelBodyMost = 16 << 10

	codeIntelPathMost      = 4096
	codeIntelRevisionMost  = 64
	codeIntelLocationsMost = 200
	codeIntelPreviewMost   = 300
	codeIntelSymbolsMost   = 500
	codeIntelHoverMost     = 16000
)

// codeIntelQueryTimeout bounds one question: a language server that just started may take a while. A variable for
// the tests.
var codeIntelQueryTimeout = 30 * time.Second

// codeIntelPoint is the point's name, as manifests and the contribution switches call it.
const codeIntelPoint = "code_intelligence"

// codeIntelMethod is the program's method for one question (code_intel.definition…), in the point's namespace.
func codeIntelMethod(name string) string {
	return extension.Points[codeIntelPoint].Namespace + "." + name
}

// codeIntelProvider is a code_intelligence contribution that is on, in the order the viewer picks them.
type codeIntelProvider struct {
	extension    string
	contribution wire.CodeIntelligenceContributionID
	name         string
	capabilities []wire.CodeIntelCapability
}

func (h *Manager) codeIntelRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/machines/{mid}/code-intel/status", h.codeIntelGate(h.getCodeIntelStatus))
	api.HandleFunc("POST /api/v1/machines/{mid}/code-intel/definition",
		h.codeIntelGate(h.postCodeIntelLocations(wire.CodeIntelCapabilityDefinition)))
	api.HandleFunc("POST /api/v1/machines/{mid}/code-intel/implementation",
		h.codeIntelGate(h.postCodeIntelLocations(wire.CodeIntelCapabilityImplementation)))
	api.HandleFunc("POST /api/v1/machines/{mid}/code-intel/references",
		h.codeIntelGate(h.postCodeIntelLocations(wire.CodeIntelCapabilityReferences)))
	api.HandleFunc("POST /api/v1/machines/{mid}/code-intel/hover", h.codeIntelGate(h.postCodeIntelHover))
	api.HandleFunc("POST /api/v1/machines/{mid}/code-intel/symbols", h.codeIntelGate(h.postCodeIntelSymbols))
}

// codeIntelGate lets only a device with full credentials through, and resolves {mid} to a computer of this hub.
func (h *Manager) codeIntelGate(f func(http.ResponseWriter, *http.Request, *Machine)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pr := principalOf(r.Context()); pr.Role != roleFull || pr.Extension != "" {
			writeErr(w, http.StatusForbidden, errors.New("this device can only read and answer"))
			return
		}
		m := h.localMachine(r.PathValue("mid"))
		if m == nil {
			writeErr(w, http.StatusNotFound, errors.New("unknown machine"))
			return
		}
		f(w, r, m)
	}
}

// codeIntelProviders lists the providers that are on, by extension id then contribution id.
func (ps *extensions) codeIntelProviders() []codeIntelProvider {
	if ps == nil || ps.reg == nil {
		return nil
	}
	var out []codeIntelProvider
	for _, p := range ps.reg.List() {
		if !p.Record.Enabled || p.Problem != "" || p.Manifest == nil {
			continue
		}
		for _, it := range p.Manifest.CodeIntelligences() {
			out = append(out, codeIntelProvider{extension: p.Record.ID, contribution: it.ID, name: it.Name,
				capabilities: it.Capabilities})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].extension != out[j].extension {
			return out[i].extension < out[j].extension
		}
		return out[i].contribution < out[j].contribution
	})
	return out
}

// codeIntel picks the provider the viewer asks: the first whose program is running.
func (ps *extensions) codeIntel() (codeIntelProvider, *hubExtension, bool) {
	for _, r := range ps.codeIntelProviders() {
		hp := ps.get(r.extension)
		if hp != nil && hp.proc != nil && hp.proc.Ready() {
			return r, hp, true
		}
	}
	return codeIntelProvider{}, nil, false
}

// codeIntelFailure is a route's error: its status, code, one line for people and, when stale, the file's revision.
type codeIntelFailure struct {
	status   int
	code     wire.CodeIntelRouteErrorCode
	msg      string
	revision string
}

func (f *codeIntelFailure) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(f.status)
	_ = json.NewEncoder(w).Encode(wire.CodeIntelError{Message: f.msg, Code: f.code, Revision: f.revision})
}

func codeIntelFail(status int, code wire.CodeIntelRouteErrorCode, msg string) *codeIntelFailure {
	return &codeIntelFailure{status: status, code: code, msg: msg}
}

var errCodeIntelUnavailable = codeIntelFail(http.StatusNotFound, wire.CodeIntelRouteErrorCodeCodeIntelUnavailable,
	"no code intelligence provider is available")

// codeIntelTarget is the provider to ask about m, or why there is none: a provider with a program on the computers
// must run on m, and m must be connected.
func (h *Manager) codeIntelTarget(ctx context.Context, m *Machine) (codeIntelProvider, *hubExtension, *codeIntelFailure) {
	r0, hp, ok := h.extensions.codeIntel()
	if !ok {
		return r0, nil, errCodeIntelUnavailable
	}
	if p := h.extensions.reg.Get(r0.extension); p != nil && p.Manifest != nil && p.Manifest.NodeProgram() != nil {
		if !h.extensions.nodeRunsOn(ctx, p, m) {
			return r0, nil, codeIntelFail(http.StatusNotFound, wire.CodeIntelRouteErrorCodeCodeIntelNotOnMachine,
				fmt.Sprintf("%s does not run on %s", r0.extension, m.name()))
		}
		if !m.isOnline() {
			return r0, nil, codeIntelFail(http.StatusConflict, wire.CodeIntelRouteErrorCodeCodeIntelMachineOffline,
				fmt.Sprintf("%s is not connected", m.name()))
		}
	}
	return r0, hp, nil
}

// codeIntelCallFailure turns a failed call into the route's error: 504 when it took too long, the provider's own
// code mapped, 502 for anything else.
func (h *Manager) codeIntelCallFailure(ctx context.Context, r0 codeIntelProvider, method string, err error) *codeIntelFailure {
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return codeIntelFail(http.StatusGatewayTimeout, wire.CodeIntelRouteErrorCodeCodeIntelTimeout,
			"the code intelligence provider took too long")
	}
	if errors.Is(err, host.ErrNotRunning) {
		return errCodeIntelUnavailable
	}
	var re *rpc.Error
	if errors.As(err, &re) {
		msg := oneLine(cutRunes(re.Message, 300))
		switch wire.CodeIntelErrorCode(re.Code) {
		case wire.CodeIntelErrorCodeInvalid:
			return codeIntelFail(http.StatusBadRequest, wire.CodeIntelRouteErrorCodeInvalid, firstNonEmpty(msg, "invalid question"))
		case wire.CodeIntelErrorCodeNotFound:
			return codeIntelFail(http.StatusNotFound, wire.CodeIntelRouteErrorCodeCodeIntelNotFound, firstNonEmpty(msg, "no such file"))
		case wire.CodeIntelErrorCodeForbidden:
			return codeIntelFail(http.StatusForbidden, wire.CodeIntelRouteErrorCodeCodeIntelForbidden,
				firstNonEmpty(msg, "the provider does not read this path"))
		case wire.CodeIntelErrorCodeUnsupported:
			return codeIntelFail(http.StatusUnprocessableEntity, wire.CodeIntelRouteErrorCodeCodeIntelUnsupported,
				firstNonEmpty(msg, "no language server knows this file"))
		case wire.CodeIntelErrorCodeStale:
			var d wire.CodeIntelStaleData
			_ = json.Unmarshal(re.Data, &d)
			f := codeIntelFail(http.StatusConflict, wire.CodeIntelRouteErrorCodeCodeIntelStale, "the file changed; open it again")
			if len(d.Revision) <= codeIntelRevisionMost {
				f.revision = d.Revision
			}
			return f
		case wire.CodeIntelErrorCodeMachineOffline:
			return codeIntelFail(http.StatusConflict, wire.CodeIntelRouteErrorCodeCodeIntelMachineOffline,
				firstNonEmpty(msg, "the computer is not connected"))
		case wire.CodeIntelErrorCodeUnavailable:
			return errCodeIntelUnavailable
		}
	}
	h.extensions.logf("plugin %s: %s %s: %v", r0.extension, method, r0.contribution, err)
	return codeIntelFail(http.StatusBadGateway, wire.CodeIntelRouteErrorCodeCodeIntelFailed, "the code intelligence provider failed")
}

func (h *Manager) getCodeIntelStatus(w http.ResponseWriter, r *http.Request, m *Machine) {
	off := func(reason wire.CodeIntelUnavailableReason) wire.CodeIntelState {
		return wire.CodeIntelState{Available: false, Reason: reason}
	}
	r0, hp, f := h.codeIntelTarget(r.Context(), m)
	if f != nil {
		reason := wire.CodeIntelUnavailableReasonNoProvider
		switch f.code {
		case wire.CodeIntelRouteErrorCodeCodeIntelNotOnMachine:
			reason = wire.CodeIntelUnavailableReasonNotOnMachine
		case wire.CodeIntelRouteErrorCodeCodeIntelMachineOffline:
			reason = wire.CodeIntelUnavailableReasonOffline
		}
		writeJSON(w, off(reason))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codeIntelStatusTimeout)
	defer cancel()
	var res wire.CodeIntelStatusResult
	method := codeIntelMethod("status")
	err := hp.proc.Call(ctx, method, wire.CodeIntelStatusParams{Contribution: r0.contribution,
		Machine: wire.CodeIntelMachineID(m.cfg.ID), UILang: string(h.requestLang(r))}, &res)
	if err != nil {
		h.extensions.logf("plugin %s: %s %s: %v", r0.extension, method, r0.contribution, err)
		writeJSON(w, off(wire.CodeIntelUnavailableReasonFailed))
		return
	}
	if !res.Available {
		writeJSON(w, off(wire.CodeIntelUnavailableReasonNotOnMachine))
		return
	}
	writeJSON(w, wire.CodeIntelState{Available: true, Extension: r0.extension, Contribution: r0.contribution,
		Name: r0.name, Capabilities: r0.capabilities, Languages: boundCodeIntelLanguages(res.Languages),
		Roots: boundStrings(res.Roots, 200, codeIntelPathMost)})
}

// codeIntelAbsolute says whether p is an absolute path on some computer: POSIX, a Windows drive or a UNC share.
func codeIntelAbsolute(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z')
}

// codeIntelFile checks a question's file: path absolute, repo and revision bounded, no NUL anywhere.
func codeIntelFile(path, repo, revision string) error {
	switch {
	case path == "" || len(path) > codeIntelPathMost || !codeIntelAbsolute(path):
		return errors.New("path: an absolute path of at most 4096 bytes")
	case len(repo) > codeIntelPathMost || repo != "" && !codeIntelAbsolute(repo):
		return errors.New("repo: an absolute path of at most 4096 bytes")
	case len(revision) > codeIntelRevisionMost:
		return errors.New("revision: at most 64 bytes")
	case strings.ContainsRune(path+repo+revision, 0):
		return errors.New("path, repo and revision hold no NUL")
	}
	return nil
}

// readCodeIntel reads a route's JSON body into v, answering 413 or 400 invalid itself.
func readCodeIntel(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := decodeJSONBody(w, r, v, codeIntelBodyMost); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeBodyErr(w, err, err)
			return false
		}
		codeIntelFail(http.StatusBadRequest, wire.CodeIntelRouteErrorCodeInvalid, "a JSON body with path").write(w)
		return false
	}
	return true
}

// codeIntelPosition reads and checks a position question, and finds the provider to ask.
func (h *Manager) codeIntelPosition(w http.ResponseWriter, r *http.Request, m *Machine) (codeIntelProvider, *hubExtension, wire.CodeIntelPositionParams, bool) {
	var q wire.CodeIntelQuery
	if !readCodeIntel(w, r, &q) {
		return codeIntelProvider{}, nil, wire.CodeIntelPositionParams{}, false
	}
	if err := codeIntelFile(q.Path, q.Repo, q.Revision); err != nil {
		codeIntelFail(http.StatusBadRequest, wire.CodeIntelRouteErrorCodeInvalid, err.Error()).write(w)
		return codeIntelProvider{}, nil, wire.CodeIntelPositionParams{}, false
	}
	if q.Line < 1 || q.Col < 1 {
		codeIntelFail(http.StatusBadRequest, wire.CodeIntelRouteErrorCodeInvalid, "line and col: 1 or more").write(w)
		return codeIntelProvider{}, nil, wire.CodeIntelPositionParams{}, false
	}
	r0, hp, f := h.codeIntelTarget(r.Context(), m)
	if f != nil {
		f.write(w)
		return r0, nil, wire.CodeIntelPositionParams{}, false
	}
	return r0, hp, wire.CodeIntelPositionParams{Contribution: r0.contribution, Machine: wire.CodeIntelMachineID(m.cfg.ID),
		Path: q.Path, Repo: q.Repo, Line: q.Line, Col: q.Col, Revision: q.Revision, UILang: string(h.requestLang(r))}, true
}

// codeIntelAnswers says whether the provider declared capability c; one that did not is not asked.
func codeIntelAnswers(r0 codeIntelProvider, c wire.CodeIntelCapability) bool {
	for _, have := range r0.capabilities {
		if have == c {
			return true
		}
	}
	return false
}

var errCodeIntelNotDeclared = codeIntelFail(http.StatusUnprocessableEntity, wire.CodeIntelRouteErrorCodeCodeIntelUnsupported,
	"the code intelligence provider does not answer this")

func (h *Manager) postCodeIntelLocations(c wire.CodeIntelCapability) func(http.ResponseWriter, *http.Request, *Machine) {
	return func(w http.ResponseWriter, r *http.Request, m *Machine) {
		r0, hp, params, ok := h.codeIntelPosition(w, r, m)
		if !ok {
			return
		}
		if !codeIntelAnswers(r0, c) {
			errCodeIntelNotDeclared.write(w)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), codeIntelQueryTimeout)
		defer cancel()
		var res wire.CodeIntelLocationsResult
		method := codeIntelMethod(string(c))
		if err := hp.proc.Call(ctx, method, params, &res); err != nil {
			h.codeIntelCallFailure(ctx, r0, method, err).write(w)
			return
		}
		writeJSON(w, boundCodeIntelLocations(res))
	}
}

func (h *Manager) postCodeIntelHover(w http.ResponseWriter, r *http.Request, m *Machine) {
	r0, hp, params, ok := h.codeIntelPosition(w, r, m)
	if !ok {
		return
	}
	if !codeIntelAnswers(r0, wire.CodeIntelCapabilityHover) {
		errCodeIntelNotDeclared.write(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codeIntelQueryTimeout)
	defer cancel()
	var res wire.CodeIntelHoverResult
	method := codeIntelMethod("hover")
	if err := hp.proc.Call(ctx, method, params, &res); err != nil {
		h.codeIntelCallFailure(ctx, r0, method, err).write(w)
		return
	}
	res.Text = cutRunes(res.Text, codeIntelHoverMost)
	res.Word = cutRunes(res.Word, 200)
	res.NoServer = cutRunes(res.NoServer, 32)
	writeJSON(w, res)
}

func (h *Manager) postCodeIntelSymbols(w http.ResponseWriter, r *http.Request, m *Machine) {
	var q wire.CodeIntelFileQuery
	if !readCodeIntel(w, r, &q) {
		return
	}
	if err := codeIntelFile(q.Path, q.Repo, q.Revision); err != nil {
		codeIntelFail(http.StatusBadRequest, wire.CodeIntelRouteErrorCodeInvalid, err.Error()).write(w)
		return
	}
	r0, hp, f := h.codeIntelTarget(r.Context(), m)
	if f != nil {
		f.write(w)
		return
	}
	if !codeIntelAnswers(r0, wire.CodeIntelCapabilitySymbols) {
		errCodeIntelNotDeclared.write(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codeIntelQueryTimeout)
	defer cancel()
	var res wire.CodeIntelSymbolsResult
	method := codeIntelMethod("symbols")
	err := hp.proc.Call(ctx, method, wire.CodeIntelFileParams{Contribution: r0.contribution, Machine: wire.CodeIntelMachineID(m.cfg.ID),
		Path: q.Path, Repo: q.Repo, Revision: q.Revision, UILang: string(h.requestLang(r))}, &res)
	if err != nil {
		h.codeIntelCallFailure(ctx, r0, method, err).write(w)
		return
	}
	if len(res.Symbols) > codeIntelSymbolsMost {
		res.Symbols = res.Symbols[:codeIntelSymbolsMost]
	}
	if res.Symbols == nil {
		res.Symbols = []wire.CodeIntelSymbol{}
	}
	res.NoServer = cutRunes(res.NoServer, 32)
	writeJSON(w, res)
}

// boundCodeIntelLocations keeps at most 200 places, each preview at most 300 characters, and never a null list.
func boundCodeIntelLocations(res wire.CodeIntelLocationsResult) wire.CodeIntelLocationsResult {
	if len(res.Locations) > codeIntelLocationsMost {
		res.Locations = res.Locations[:codeIntelLocationsMost]
	}
	if res.Locations == nil {
		res.Locations = []wire.CodeIntelLocation{}
	}
	for i := range res.Locations {
		if utf8.RuneCountInString(res.Locations[i].Preview) > codeIntelPreviewMost {
			res.Locations[i].Preview = cutRunes(res.Locations[i].Preview, codeIntelPreviewMost)
		}
	}
	res.Word = cutRunes(res.Word, 200)
	res.NoServer = cutRunes(res.NoServer, 32)
	return res
}

func boundCodeIntelLanguages(in []wire.CodeIntelLanguage) []wire.CodeIntelLanguage {
	if len(in) > 64 {
		in = in[:64]
	}
	return in
}

// boundStrings keeps at most n strings of at most size bytes each, dropping longer ones.
func boundStrings(in []string, n, size int) []string {
	var out []string
	for _, s := range in {
		if len(out) == n {
			break
		}
		if len(s) <= size {
			out = append(out, s)
		}
	}
	return out
}

// codeIntelChanged tells the apps to ask GET /api/v1/machines/{mid}/code-intel/status again: a provider came or
// went, or where it runs changed.
func (h *Manager) codeIntelChanged() {
	h.broadcast(extwire.CodeIntelligenceChanged{Type: extwire.EventCodeIntelligenceChanged})
}

// codeIntelTouched says whether a registry change can move which provider the viewer asks, or whether one is there.
func codeIntelTouched(old *extension.Extension, id string, reg *extension.Registry) bool {
	has := func(p *extension.Extension) bool {
		return p != nil && p.Full != nil && len(p.Full.Items(codeIntelPoint)) > 0
	}
	return has(old) || has(reg.Get(id))
}
