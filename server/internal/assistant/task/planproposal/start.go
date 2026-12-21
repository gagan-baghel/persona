package planproposal

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
)

var ErrWorkerRejected = errors.New("worker dispatch requires a new leader request")

func WorkerRejection(lang i18n.Lang) map[string]any {
	return apierr.LocalizedBody(http.StatusConflict, "worker_plan_rejected", i18n.Err("assistant-tasks.worker_plan_rejected"), lang)
}

// StartIndices validates the two disjoint sets of owner decisions before applying edits.
func StartIndices(taskCount int, skip, allow []int) (skipSet, allowSet map[int]bool, err error) {
	if len(skip) > 0 {
		skipSet = make(map[int]bool, len(skip))
		for _, idx := range skip {
			if idx < 0 || idx >= taskCount {
				return nil, nil, fmt.Errorf("skip_indices contains out-of-range task index %d", idx)
			}
			skipSet[idx] = true
		}
	}
	if len(allow) > 0 {
		allowSet = make(map[int]bool, len(allow))
		for _, idx := range allow {
			if idx < 0 || idx >= taskCount {
				return nil, nil, fmt.Errorf("allow_overlap_indices contains out-of-range task index %d", idx)
			}
			if skipSet[idx] {
				return nil, nil, fmt.Errorf("task index %d cannot be in both skip_indices and allow_overlap_indices", idx)
			}
			allowSet[idx] = true
		}
	}
	return skipSet, allowSet, nil
}
