package hub

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/hub/federation"
	"github.com/nwverse/persona/server/internal/i18n"
)

type taskConnection struct {
	managerHTTPConnection
	inbox         bool
	decisionLater bool
	// search: the manager's Task list takes `q` (offersTaskSearch), read under the bus lock with the rest.
	search bool
}

// taskConnections pins each eligible connection so a replacement must advertise its own support.
func (h *Hub) taskConnections(ids []string, writes bool) ([]taskConnection, int) {
	h.bus.mu.Lock()
	defer h.bus.mu.Unlock()
	strict := writes || len(ids) == 1
	emptyStatus := http.StatusServiceUnavailable
	targets := make([]taskConnection, 0, len(ids))
	for _, id := range ids {
		c := h.bus.current[id]
		if c == nil || c.ident.Role != bus.RoleManager {
			if strict {
				return nil, http.StatusServiceUnavailable
			}
			continue
		}
		if !c.presence.offersTaskContracts() || writes && !c.presence.offersTaskWrites() {
			if strict {
				return nil, http.StatusConflict
			}
			emptyStatus = http.StatusConflict
			continue
		}
		targets = append(targets, taskConnection{
			managerHTTPConnection: managerHTTPConnection{conn: c, bodyStream: writes && slices.Contains(c.presence.Capabilities, assistantwire.CapabilityHTTPBodyStream)},
			inbox:                 writes && c.presence.offersTaskInbox(), decisionLater: writes && c.presence.offersTaskDecisionLater(),
			search: c.presence.offersTaskSearch(),
		})
	}
	if len(targets) == 0 {
		return nil, emptyStatus
	}
	return targets, http.StatusOK
}

func (h *Hub) taskTargets(w http.ResponseWriter, ids []string, writes bool) []taskConnection {
	targets, status := h.taskConnections(ids, writes)
	switch status {
	case http.StatusConflict:
		writeErrCode(w, status, assistantwire.CodeTaskContractsUnavailable, i18n.Err("assistant-task_reads.contracts_unavailable"))
	case http.StatusServiceUnavailable:
		writeErrCode(w, status, assistantwire.CodeAssistantOffline, errAssistantOffline)
	}
	return targets
}

func withTaskConnection(r *http.Request, target taskConnection) *http.Request {
	return withManagerHTTPConnection(r, target.managerHTTPConnection)
}

func (h *Hub) taskReadOn(w http.ResponseWriter, r *http.Request, target taskConnection) {
	h.forwardHTTP(w, withTaskConnection(r, target), target.conn.ident.ID)
}

func (h *Hub) forwardTaskRead(w http.ResponseWriter, r *http.Request) {
	id, ok := h.owner(w, r, h.byRequest)
	if !ok {
		return
	}
	if targets := h.taskTargets(w, []string{id}, false); len(targets) == 1 {
		h.taskReadOn(w, r, targets[0])
	}
}

// taskReaders forwards a single requested manager directly, including its validators.
// The Hub owns the validators for an aggregate, even with just one eligible manager.
func (h *Hub) taskReaders(w http.ResponseWriter, r *http.Request) []federation.Reader {
	ids, body, ok := h.mergedAsk(w, r)
	if !ok {
		return nil
	}
	targets := h.taskTargets(w, ids, false)
	if len(targets) == 0 {
		return nil
	}
	// A search goes only where every manager asked searches: one that ignores `q` would put its whole list into a
	// searched page. The roster said so when the client sent it, but a manager may have connected since (#24893).
	if strings.TrimSpace(r.URL.Query().Get("q")) != "" && slices.ContainsFunc(targets, func(t taskConnection) bool { return !t.search }) {
		writeErrCode(w, http.StatusConflict, assistantwire.CodeTaskSearchUnavailable, i18n.Err("assistant-task_reads.search_unavailable"))
		return nil
	}
	if len(ids) == 1 {
		h.taskReadOn(w, withBody(r, body), targets[0])
		return nil
	}
	readers := make([]federation.Reader, len(targets))
	for index, target := range targets {
		readers[index] = func(ctx context.Context) (assistantwire.TaskManagerID, assistantwire.HTTPResponse) {
			output := newBufferedWriter()
			asked := withBody(r.WithContext(ctx), body)
			asked.Header.Del("If-None-Match")
			h.taskReadOn(output, asked, target)
			return assistantwire.TaskManagerID(target.conn.ident.ID), assistantwire.HTTPResponse{
				Status: cmp.Or(output.status, http.StatusOK), Header: output.header, Body: output.body.Bytes(),
			}
		}
	}
	return readers
}

func (h *Hub) mergeTaskList(w http.ResponseWriter, r *http.Request) {
	page, err := assistantwire.ReadTaskPage(r.URL.Query())
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, assistantwire.TaskPageErrorCode(err), err)
		return
	}
	if readers := h.taskReaders(w, r); len(readers) != 0 {
		federation.List(w, r, page, readers)
	}
}

func (h *Hub) mergeTaskRevision(w http.ResponseWriter, r *http.Request) {
	if readers := h.taskReaders(w, r); len(readers) != 0 {
		federation.Revision(w, r, readers)
	}
}
