package taskworkspace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/modapi"
)

type workspaceRoute struct {
	method, path string
	handle       http.HandlerFunc
}

type workspaceTarget interface {
	CheckTarget(http.ResponseWriter, *http.Request) bool
}

type workspaceErrorWriter interface {
	WriteError(http.ResponseWriter, error)
}

func addWorkspaceRoutes(h modapi.Host, target workspaceTarget, service workspaceErrorWriter, routes []workspaceRoute) error {
	for _, route := range routes {
		pattern := route.method + " " + modapi.TaskWorkspacePath + route.path
		if err := h.AddHubRoute(pattern, ownerRoute(func(w http.ResponseWriter, r *http.Request) {
			if target == nil || service == nil {
				http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
				return
			}
			if target.CheckTarget(w, r) {
				route.handle(w, r)
			}
		})); err != nil {
			return err
		}
	}
	return nil
}

func serveWorkspace[T any](p workspaceErrorWriter, run func(*http.Request) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := run(r)
		writeWorkspace(w, p, out, err)
	}
}

func serveWorkspaceBody[I, O any](p workspaceErrorWriter, limit int64, run func(*http.Request, I) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
		dec.DisallowUnknownFields()
		var in *I
		err := dec.Decode(&in)
		if err == nil {
			_, err = dec.Token()
			if err == io.EOF && in != nil {
				out, runErr := run(r, *in)
				writeWorkspace(w, p, out, runErr)
				return
			}
		}
		status := http.StatusBadRequest
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, http.StatusText(status), status)
	}
}

func writeWorkspace[T any](w http.ResponseWriter, p workspaceErrorWriter, out T, err error) {
	if err != nil {
		p.WriteError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(out)
}
