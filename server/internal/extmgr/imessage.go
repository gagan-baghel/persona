package extmgr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The owner can read all conversations on the selected Mac. Only the
// contact-scoped extension reads may reach the Inbox, knowledge base or tools.

var errNotAMachine = errors.New("「信息」所在的 Mac 不在这台 Persona 服务器的电脑列表里")

// imessageCall asks the Mac's node, turning its failures into the connector's errors.
func (h *Manager) imessageCall(machine string) imessagewire.Caller {
	epoch := h.imessageEpoch.Load()
	return func(ctx context.Context, method string, params, out any) error {
		h.imessageReads.RLock()
		defer h.imessageReads.RUnlock()
		return imessageOwnerError(method, h.callIMessageMac(ctx, machine, epoch, method, params, out))
	}
}

// The caller holds imessageReads across admission, the node request and its reply.
func (h *Manager) callIMessageMac(ctx context.Context, machine string, epoch uint64, method string, params, out any) error {
	if epoch != h.imessageEpoch.Load() {
		return errIMessageArchiveRetired
	}
	m := h.localMachine(machine)
	if m == nil {
		return errNotAMachine
	}
	m.mu.Lock()
	system := m.info.OS
	m.mu.Unlock()
	if system != "darwin" {
		if system == "" && !m.isOnline() {
			return &rpc.Error{Code: extensionNodeOffline, Message: imessagewire.ErrOffline.Error()}
		}
		return errNotAMachine
	}
	generation := h.imessageArchive.generation.Load()
	err := m.callBuiltinProgram(ctx, imessageExtensionID, method, params, out)
	if epoch != h.imessageEpoch.Load() || imessageContentMethod(method) && generation != h.imessageArchive.generation.Load() {
		return errIMessageArchiveRetired
	}
	// Keep the node's protocol codes intact for the standard program.
	var re *rpc.Error
	switch {
	case errors.Is(err, errOffline):
		return &rpc.Error{Code: extensionNodeOffline, Message: imessagewire.ErrOffline.Error()}
	case errors.As(err, &re) && strings.HasPrefix(re.Message, "unknown method"):
		return &rpc.Error{Code: "node_too_old", Message: imessagewire.ErrNodeTooOld.Error()}
	}
	return err
}

func imessageOwnerError(method string, err error) error {
	var re *rpc.Error
	if !errors.As(err, &re) {
		return err
	}
	switch re.Code {
	case extensionNodeOffline:
		return imessagewire.ErrOffline
	case "node_too_old":
		return imessagewire.ErrNodeTooOld
	case proto.CodeNoPermission:
		return imessagewire.ErrNoPermission
	case proto.CodeNoChat:
		return imessagewire.ErrNoChat
	case imessagewire.CodeReaderNotRunning:
		return imessagewire.ErrReaderNotRunning
	}
	return fmt.Errorf("%s: %w", method, err)
}

func (h *Manager) imessageRoutes(api *http.ServeMux) {
	// GET /api/v1/imessage: the status with the steps to fix it (Settings › Connectors › Messages), asked of the Mac
	// now: the page is opened (or "Check again" is tapped) right after the permission was given.
	api.HandleFunc("GET /api/v1/imessage", func(w http.ResponseWriter, r *http.Request) {
		lang := h.requestLang(r)
		s := h.imessageStatusReader(r.Context())
		if s == nil {
			writeCode(w, http.StatusNotFound, "not_configured", i18n.Localize(errNoIMessageMac, lang), nil)
			return
		}
		s.Check(r.Context())
		writeJSON(w, s.Detail(r.Context(), lang))
	})
	// PUT /api/v1/imessage/settings {"ai": bool}: a successful off waits for admitted archive commits; retained data
	// stays until DELETE /api/v1/imessage/data.
	api.HandleFunc("PUT /api/v1/imessage/settings", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := h.imessageSettingsMu.lock(ctx); err != nil {
			writeErr(w, http.StatusRequestTimeout, errors.New(http.StatusText(http.StatusRequestTimeout)))
			return
		}
		defer h.imessageSettingsMu.unlock()
		lang := h.requestLang(r)
		s := h.imessageSurfaceLocked()
		if s == nil {
			writeCode(w, http.StatusNotFound, "not_configured", i18n.T(lang, "hub-imessage.not_configured"), nil)
			return
		}
		var in struct {
			AI *bool `json:"ai"`
		}
		if err := decodeJSONBody(w, r, &in, 4<<10); err != nil || in.AI == nil {
			writeBodyErr(w, err, errors.New("ai: true or false"))
			return
		}
		if h.store == nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("no database"))
			return
		}
		if *in.AI && h.inboxVisibilityBlocksSource(imessagewire.ID) {
			// The enable is refused by the visibility policy; record the off state and reconcile the package hold
			// immediately so the registry cannot stay enabled while the block is active.
			h.setIMessageAI(ctx, s, false)
			writeErr(w, http.StatusConflict, errors.New("iMessage cannot preflight inbox_visibility; remove it from visibility.sources before enabling AI reads"))
			return
		}
		h.imessageAIPending.Store(true)
		if *in.AI {
			if err := h.store.PutSetting(ctx, imessageAIKey, true); err != nil {
				// The persisted enable failed: fail closed with the surface and registry held off before the
				// best-effort archive retire and the error response.
				h.setIMessageAI(ctx, s, false)
				retireCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				_, _ = h.imessageArchive.retire(retireCtx)
				cancel()
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			if err := h.applySavedIMessageAI(ctx, s, true); err != nil {
				writeErr(w, http.StatusServiceUnavailable, errors.New(http.StatusText(http.StatusServiceUnavailable)))
				return
			}
		} else {
			// Flip the surface and reconcile the package hold immediately, before the fallible archive retire, the
			// settings write and the drain wait: any failure below must leave the package stopped (fail-closed).
			h.setIMessageAI(ctx, s, false)
			// Retire even an off write whose database acknowledgement is lost.
			drained, err := h.imessageArchive.retire(ctx)
			if putErr := h.store.PutSetting(ctx, imessageAIKey, false); putErr != nil {
				writeErr(w, http.StatusInternalServerError, putErr)
				return
			}
			if err == nil {
				err = waitIMessageArchive(ctx, drained)
			}
			if err != nil {
				h.logf("imessage: archive disable did not finish: %v", err)
				writeErrCode(w, http.StatusServiceUnavailable, "imessage_archive_pending", i18n.Err("hub-imessage.archive_pending"))
				return
			}
			h.imessageAIPending.Store(false)
		}
		h.logf("imessage: 交给 Persona %v", *in.AI)
		writeJSON(w, s.Detail(r.Context(), lang))
	})
	// DELETE /api/v1/imessage/data: what the hub kept of iMessage (the knowledge base's chats and people, inbox items),
	// once "Hand to Persona" is off — on, the next sync would bring it back.
	api.HandleFunc("DELETE /api/v1/imessage/data", func(w http.ResponseWriter, r *http.Request) {
		h.deleteIMessage(w, r, false)
	})
	api.HandleFunc("GET /api/v1/imessage/chats", func(w http.ResponseWriter, r *http.Request) {
		lang := h.requestLang(r)
		s := h.imessageSurface()
		if s == nil {
			writeCode(w, http.StatusNotFound, "not_configured", i18n.T(lang, "hub-imessage.not_configured"), nil)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		page, err := s.ChatsPage(r.Context(), limit, r.URL.Query().Get("before"))
		if err != nil {
			h.imessageFailed(w, s, lang, "chats", err)
			return
		}
		writeJSON(w, page)
	})
	api.HandleFunc("GET /api/v1/imessage/chats/{id}/messages", func(w http.ResponseWriter, r *http.Request) {
		lang := h.requestLang(r)
		s := h.imessageSurface()
		if s == nil {
			writeCode(w, http.StatusNotFound, "not_configured", i18n.T(lang, "hub-imessage.not_configured"), nil)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		page, err := s.MessagesPage(r.Context(), r.PathValue("id"), limit, r.URL.Query().Get("before"))
		if err != nil {
			h.imessageFailed(w, s, lang, "messages", err)
			return
		}
		writeJSON(w, page)
	})
}

// deleteIMessage serves both deletion routes. Hold the AI transition until
// cleanup returns so another device cannot enable it during deletion.
func (h *Manager) deleteIMessage(w http.ResponseWriter, r *http.Request, archiveOnly bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := h.imessageSettingsMu.lock(ctx); err != nil {
		writeErr(w, http.StatusRequestTimeout, errors.New(http.StatusText(http.StatusRequestTimeout)))
		return
	}
	defer h.imessageSettingsMu.unlock()
	lang := h.requestLang(r)
	s := h.imessageSurfaceLocked()
	if s == nil {
		writeCode(w, http.StatusNotFound, "not_configured", i18n.T(lang, "hub-imessage.not_configured"), nil)
		return
	}
	on, err := h.savedIMessageAI(ctx)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err)
		return
	}
	if on {
		writeCode(w, http.StatusConflict, "ai_on", i18n.T(lang, "hub-imessage.ai_on"), nil)
		return
	}
	if err := h.applySavedIMessageAI(ctx, s, false); err != nil {
		h.logf("imessage: archive disable did not finish: %v", err)
		writeErrCode(w, http.StatusServiceUnavailable, "imessage_archive_pending", i18n.Err("hub-imessage.archive_pending"))
		return
	}
	if archiveOnly {
		h.deleteConnectorArchive(w, r.Context(), imessagewire.ID)
		return
	}
	res, err := h.forgetSource(r.Context(), imessagewire.ID)
	if err != nil {
		h.logf("imessage: delete: %v", err)
		writeForgetErr(w, err)
		return
	}
	h.logf("imessage: deleted %d chat(s), %d person(s), %d inbox item(s)", res.Chats, res.People, res.Inbox)
	writeJSON(w, res)
}

// imessageFailed answers a read that failed, with a code the app acts on; only the kind of failure is logged.
func (h *Manager) imessageFailed(w http.ResponseWriter, s *providerReader, lang i18n.Lang, what string, err error) {
	msg := s.Explain(err, lang)
	switch {
	case errors.Is(err, imessagewire.ErrNoChat):
		writeCode(w, http.StatusNotFound, proto.CodeNoChat, msg, nil)
	case errors.Is(err, imessagewire.ErrNoPermission):
		writeCode(w, http.StatusForbidden, proto.CodeNoPermission, msg, nil)
	case errors.Is(err, imessagewire.ErrNodeTooOld):
		writeCode(w, http.StatusConflict, proto.CodeNodeOutdated, msg, nil)
	case errors.Is(err, imessagewire.ErrOffline):
		writeCode(w, http.StatusServiceUnavailable, "offline", msg, nil)
	case errors.Is(err, imessagewire.ErrReaderNotRunning):
		// The Mac's reader program is not up yet: a transient state the app already renders as a plain error, with the
		// localized reader_starting sentence as the body's error (writeCode keeps it verbatim instead of the generic
		// 502 summary apierr would substitute for an unmapped plain error).
		writeCode(w, http.StatusBadGateway, imessagewire.CodeReaderNotRunning, msg, nil)
	default:
		h.logf("imessage: %s: %v", what, err)
		writeErr(w, http.StatusBadGateway, errors.New(msg))
	}
}
