package extmgr

import (
	"cmp"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

func (h *Manager) webBundleManagerID() string {
	return cmp.Or(h.opts.ManagerID, assistantwire.AssistantID)
}

func (h *Manager) webBundleRoutes(api *http.ServeMux) {
	for _, pattern := range extwire.Routes {
		if op := extwire.WebBundleRoute(pattern); op != "" {
			api.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
				if op.Runtime() {
					h.webBundleRuntime(w, r, op)
				} else {
					h.webBundleOwner(w, r)
				}
			})
		}
	}
}

func (h *Manager) webBundleOwner(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := extwire.WebBundleOwnerCommand{Proof: r.Header.Get(extwire.HeaderWebBundleOwnerProof)}
	if p.Proof == "" {
		writeExtensionResponseError(w, r, http.StatusForbidden, extwire.CodeWebBundleOwner, i18n.Err("web-bundle.owner_required"))
		return
	}
	if h.opts.Hub == nil || h.extensions == nil {
		writeWebBundleError(w, r, errBusOffline)
		return
	}
	var out extwire.WebBundleOwnerReply
	lang := h.requestLang(r)
	ctx := i18n.With(r.Context(), lang)
	err := h.extensions.reg.WithWebBundleExtension(r.PathValue("id"), func(ext *extension.Extension) error {
		if ext != nil {
			p.Current = ext.WebBundleOwnerSnapshot(h.webBundleManagerID(), r.PathValue("page"), h.verifiedProvenance(ctx, ext.Record))
		}
		var err error
		out, err = buswire.Call(r.Context(), h.opts.Hub, extwire.WebBundleOwnerMethod, p)
		if err == nil && p.Current != nil {
			out.Status.ExtensionName = ext.L10n.Name(lang, ext.Full.Name)
			out.Status.ExtensionVersion = ext.Record.Version
			if ext.Dir != "" {
				out.Status.PackageDir = ext.Dir
			}
			for _, item := range ext.Full.WebBundleItems() {
				if item.ID == r.PathValue("page") {
					out.Status.PageTitle = ext.L10n.UITitle(lang, item.ID, item.Title)
					break
				}
			}
		}
		return err
	})
	if err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	if out.RevokedGrant != "" {
		h.webBundleUses.cancel(out.RevokedGrant)
	}
	writeJSON(w, out.Status)
}

func writeWebBundleError(w http.ResponseWriter, r *http.Request, err error) {
	var re *rpc.Error
	if errors.As(err, &re) {
		switch re.Code {
		case extwire.CodeWebBundleOwner:
			writeExtensionResponseError(w, r, http.StatusForbidden, re.Code, i18n.Err("web-bundle.owner_required"))
			return
		case extwire.CodeWebBundleNotFound:
			writeExtensionResponseError(w, r, http.StatusNotFound, re.Code, i18n.Err("web-bundle.not_found"))
			return
		case extwire.CodeWebBundleStale:
			writeExtensionResponseError(w, r, http.StatusConflict, re.Code, i18n.Err("web-bundle.stale"))
			return
		case extwire.CodeWebBundleNeedsPass:
			writeExtensionResponseError(w, r, http.StatusConflict, re.Code, i18n.Err("web-bundle.needs_pass"))
			return
		}
	}
	writeExtensionResponseError(w, r, http.StatusServiceUnavailable, "web_bundle_unavailable", i18n.Err("web-bundle.unavailable"))
}
