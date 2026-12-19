// Package federation combines task reads from the Hub's pinned Manager connections.
//
//persona:layer application
package federation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"sync"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type Reader func(context.Context) (assistantwire.TaskManagerID, assistantwire.HTTPResponse)

type answer struct {
	manager assistantwire.TaskManagerID
	assistantwire.HTTPResponse
}

func collect(ctx context.Context, readers []Reader) []answer {
	answers := make([]answer, len(readers))
	var calls sync.WaitGroup
	for index, read := range readers {
		calls.Go(func() {
			answers[index].manager, answers[index].HTTPResponse = read(ctx)
		})
	}
	calls.Wait()
	return answers
}

func List(w http.ResponseWriter, request *http.Request, page assistantwire.TaskPage, readers []Reader) {
	answers := collect(request.Context(), readers)
	result := assistantwire.TaskList{Tasks: []assistantwire.TaskSummary{}}
	more := false
	// Every manager must prove it honored include=owner_rows; an older peer that
	// ignores the parameter returns the default-pure set without the marker, in
	// which case the merged answer stays unmarked so the reader falls back.
	ownerRowsHonored := page.OwnerRows()
	for _, reply := range answers {
		if reply.Status >= http.StatusMultipleChoices && reply.Status != http.StatusNotModified {
			maps.Copy(w.Header(), reply.Header)
			w.WriteHeader(reply.Status)
			_, _ = w.Write(reply.Body)
			return
		}
		if page.OwnerRows() && http.Header(reply.Header).Get(assistantwire.TaskOwnerRowsHeader) != "1" {
			ownerRowsHonored = false
		}
		var list assistantwire.TaskList
		if reply.Status != http.StatusOK || json.Unmarshal(reply.Body, &list) != nil || list.Tasks == nil {
			apierr.Write(w, http.StatusBadGateway, errors.New("the manager returned an invalid task page"))
			return
		}
		result.Tasks = appendTasks(result.Tasks, reply.manager, list.Tasks)
		result.Counts.Open += list.Counts.Open
		result.Counts.Closed += list.Counts.Closed
		result.Counts.NeedsYou += list.Counts.NeedsYou
		more = more || list.NextCursor != ""
	}
	result.Tasks, result.NextCursor = page.SliceFiltered(result.Tasks, more)
	if ownerRowsHonored {
		w.Header().Set(assistantwire.TaskOwnerRowsHeader, "1")
	}
	raw, err := json.Marshal(result)
	if err != nil {
		apierr.Write(w, http.StatusBadGateway, err)
		return
	}
	writeTagged(w, request, raw, assistantwire.TaskListETag(raw), mergedRevision(answers))
}

func appendTasks(rows []assistantwire.TaskSummary, manager assistantwire.TaskManagerID, tasks []assistantwire.TaskSummary) []assistantwire.TaskSummary {
	positions := make(map[assistantwire.TaskID]int, len(tasks))
	for _, task := range tasks {
		task.Manager = manager
		if index, exists := positions[task.ID]; exists {
			if task.UpdatedAt.After(rows[index].UpdatedAt) {
				rows[index] = task
			}
			continue
		}
		positions[task.ID] = len(rows)
		rows = append(rows, task)
	}
	return rows
}

func mergedRevision(answers []answer) string {
	digest := sha256.New()
	for _, reply := range answers {
		tag := http.Header(reply.Header).Get(assistantwire.TaskRevisionHeader)
		if reply.Status != http.StatusOK || tag == "" {
			return ""
		}
		digest.Write([]byte(reply.manager))
		digest.Write([]byte{0})
		digest.Write([]byte(tag))
		digest.Write([]byte{0})
	}
	return `W/"tr-task-v1-hub-` + hex.EncodeToString(digest.Sum(nil)[:16]) + `"`
}

func Revision(w http.ResponseWriter, request *http.Request, readers []Reader) {
	tag := mergedRevision(collect(request.Context(), readers))
	if tag == "" {
		apierr.WriteCode(w, http.StatusConflict, assistantwire.CodeTaskRevisionUnavailable, i18n.Err("assistant-task_reads.revision_unavailable"))
		return
	}
	raw, _ := json.Marshal(assistantwire.TaskRevision{Revision: tag})
	writeTagged(w, request, raw, tag, tag)
}

func writeTagged(w http.ResponseWriter, request *http.Request, raw []byte, tag, revision string) {
	headers := w.Header()
	headers.Set("Cache-Control", "private, no-cache")
	headers.Set("Content-Type", "application/json")
	headers.Set("ETag", tag)
	if revision != "" {
		headers.Set(assistantwire.TaskRevisionHeader, revision)
	}
	if assistantwire.WeakETagMatches(request.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(raw)
}
