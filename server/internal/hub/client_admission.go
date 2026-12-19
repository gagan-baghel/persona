package hub

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// An authenticated URL supplies the entire declaration, even when a legacy signature carries none.
func (h *Hub) admitClient(w http.ResponseWriter, r *http.Request, who principal) *http.Request {
	var client requestClient
	if signed := who.signed; signed != nil {
		client.ClientProtocol, client.MinHubProtocol, client.Build = signed.ClientProtocol, signed.MinHubProtocol, signed.Build
		if signed.Web {
			client.Platform = "web"
		}
	} else {
		client = declaredClient(r)
	}
	ctx := context.WithValue(r.Context(), principalKey{}, who)
	r = r.WithContext(context.WithValue(ctx, requestClientKey{}, client))
	switch who.Role {
	case roleLink, roleLinkPair, rolePeer, rolePeerPair, roleExtension:
		return r
	}
	if h.stopping.Load() || h.quiesce.switching.Load() {
		if h.recoveryRequest(r) {
			return r
		}
		writeErr(w, http.StatusServiceUnavailable, i18n.Err("hub-selfupdate.err_quiesced"))
		return nil
	}
	code, err := client.incompatibility(proto.MinAppBuild, proto.MinClientProtocol)
	if err == nil || h.recoveryRequest(r) || h.scopedDeviceRoute(r) == assistantwire.ScopeA2A {
		return r
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/ws" {
		h.rejectClientWS(w, r, code, err)
	} else {
		writeErrCode(w, http.StatusConflict, code, err)
	}
	return nil
}

func (h *Hub) recoveryRequest(r *http.Request) bool {
	if r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/browser-login/approve" {
		return true
	}
	if h.apiMux == nil {
		return false
	}
	_, pattern := h.apiMux.Handler(r)
	switch pattern {
	case "POST /api/v1/auth/tokens",
		"GET /api/v1/app/android/latest", "GET /api/v1/app/android/apk",
		"GET /api/v1/hub/recovery", "POST /api/v1/hub/recovery/bundles/{id}/inspect", "POST /api/v1/hub/recovery/bundles/{id}/verify",
		"GET /api/v1/hub/update", "GET /api/v1/hub/update/history", "GET /api/v1/hub/update/backup-scope", "GET /api/v1/hub/update/backups",
		"GET /api/v1/hub/update/backups/{id}/entries", "POST /api/v1/hub/update/backups/{id}/apply":
		return true
	}
	return false
}

type wsRejectionHello struct {
	Build             int64  `json:"build"`
	MinAppBuild       int    `json:"min_app_build"`
	MinClientProtocol int    `json:"min_client_protocol"`
	Protocol          int    `json:"protocol"`
	ServerVersion     string `json:"server_version"`
	Type              string `json:"type"`
}

type wsRejectionError struct {
	Code  string `json:"code"`
	Error string `json:"error"`
	Type  string `json:"type"`
}

func (h *Hub) rejectClientWS(w http.ResponseWriter, r *http.Request, code string, reason error) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, Subprotocols: []string{wsAuthSubprotocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	hello := wsRejectionHello{
		Type:              "hello",
		ServerVersion:     h.version,
		Build:             h.build.Number,
		Protocol:          proto.Protocol,
		MinClientProtocol: proto.MinClientProtocol,
		MinAppBuild:       proto.MinAppBuild,
	}
	if wsjson.Write(ctx, conn, hello) == nil {
		_ = wsjson.Write(ctx, conn, wsRejectionError{Type: "error", Code: code, Error: i18n.Localize(reason, h.requestLang(r))})
	}
	_ = conn.Close(websocket.StatusPolicyViolation, code)
}
