package httpauth

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/extwire"
)

// HeaderHubAuth marks a 401 written by the Hub's own credential-auth layer. An upstream proxy, WAF or SSO layer can
// answer with the same status and a similar body; only this header tells web clients to forget a paired credential.
const HeaderHubAuth = "X-Persona-Auth"
const HubAuthRejected = "rejected"

// NoteHubAuthStatus adds the marker to a securityError 401 and removes it from every other response, so a manager's
// relayed response or an intermediary cannot forge it. The request logger calls this before writing the final status.
func NoteHubAuthStatus(h http.Header, status int, securityFailure bool) {
	if status == http.StatusUnauthorized && securityFailure {
		h.Set(HeaderHubAuth, HubAuthRejected)
		return
	}
	h.Del(HeaderHubAuth)
}

// SecurityLogPath keeps auth-failure logs to fixed protocol paths: arbitrary request paths can contain secrets supplied
// by the caller. The WebSocket handshake path is useful operationally and contains no caller-supplied segment.
func SecurityLogPath(requestPath string) string {
	if requestPath == "/api/v1/ws" {
		return requestPath
	}
	return "/api/"
}

// AuthMarks removes forged auth-refusal headers when the final headers actually leave gzip.
func AuthMarks(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mark := &authRefusal{}
		next.ServeHTTP(&markedWriter{ResponseWriter: w, mark: mark},
			r.WithContext(context.WithValue(r.Context(), authRefusalKey{}, mark)))
	})
}

type markedWriter struct {
	http.ResponseWriter
	mark *authRefusal
	sent bool // the final head is out
}

func (m *markedWriter) head(final bool) {
	if m.sent {
		return
	}
	if !m.mark.refused.Load() {
		m.ResponseWriter.Header().Del(extwire.HeaderAuthRefused) // a manager's or an extension's: never the hub's word
	}
	m.sent = final
}

func (m *markedWriter) WriteHeader(code int) {
	m.head(code >= 200) // (an informational answer goes, and the final head is still to come)
	m.ResponseWriter.WriteHeader(code)
}

func (m *markedWriter) Write(p []byte) (int, error) {
	m.head(true)
	return m.ResponseWriter.Write(p)
}

func (m *markedWriter) FlushError() error {
	m.head(true)
	return http.NewResponseController(m.ResponseWriter).Flush()
}

// Unwrap lets the handlers reach the underlying writer's Hijacker and deadlines.
func (m *markedWriter) Unwrap() http.ResponseWriter { return m.ResponseWriter }

// authRefusal is a request's mark that the hub's own auth layer refused it (AuthMarks puts it in the context).
type authRefusal struct{ refused atomic.Bool }

type authRefusalKey struct{}

// MarkRefused marks a refusal as originating in the hub's auth layer.
func MarkRefused(w http.ResponseWriter, r *http.Request, what string) {
	if m, ok := r.Context().Value(authRefusalKey{}).(*authRefusal); ok {
		m.refused.Store(true)
	}
	w.Header().Set(extwire.HeaderAuthRefused, what)
}

const SignedNoStoreHeader = "private, no-store"

func AuthenticatedWriter(writer http.ResponseWriter, signed bool) http.ResponseWriter {
	if signed {
		writer.Header().Set("Cache-Control", SignedNoStoreHeader)
		return &signedNoStoreWriter{ResponseWriter: writer}
	}
	writer.Header().Set("Cache-Control", "no-store")
	return writer
}

// signedNoStoreWriter enforces Cache-Control: private, no-store on responses authenticated by a short-lived signed URL
// so browser caches cannot continue serving a signed URL after it or its view link expires.
type signedNoStoreWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *signedNoStoreWriter) enforce() {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.Header().Set("Cache-Control", SignedNoStoreHeader)
	}
}

func (w *signedNoStoreWriter) WriteHeader(code int) {
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.enforce()
	w.ResponseWriter.WriteHeader(code)
}

func (w *signedNoStoreWriter) Write(b []byte) (int, error) {
	w.enforce()
	return w.ResponseWriter.Write(b)
}

// Flush delegates through ResponseController so streaming handlers that type-assert http.Flusher continue working.
func (w *signedNoStoreWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets ResponseController and middleware reach the underlying Hijacker, Flusher, and NoteError.
func (w *signedNoStoreWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
