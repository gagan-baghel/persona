package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const (
	placementMachineVerdictReasonLimit = 200
	placementAuditDefaultLimit         = 100
	placementAuditMaxLimit             = 200
	placementAuditRetain               = 1000
)

// The levels of a machine verdict (placementMachineVerdict.Level), strongest first.
const (
	placementMachineVerdictBlocked   = "blocked"
	placementMachineVerdictThrottled = "throttled"
	placementMachineVerdictNormal    = "normal"
)

type placementMachineVerdict struct {
	Machine   string    `json:"machine"`
	Level     string    `json:"level"` // placementMachineVerdictBlocked, …Throttled or …Normal
	Reason    string    `json:"reason,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

type placementAuditEntry struct {
	ID          string    `json:"id"`
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	Machine     string    `json:"machine"`
	TaskID      string    `json:"task_id,omitempty"`
	PlacementID string    `json:"placement_id"`
	Reason      string    `json:"reason"`
	ForceReason string    `json:"force_reason,omitempty"`
}

type placementAuditStore interface {
	PlacementAudit(context.Context, time.Time, int) ([]db.PlacementRow, error)
}

func (s *Service) persistedPlacementAudit(ctx context.Context, since time.Time, limit int) ([]placementAuditEntry, bool, error) {
	reader, ok := s.store().(placementAuditStore)
	if !ok {
		return nil, false, nil
	}
	rows, err := reader.PlacementAudit(ctx, since, limit)
	if err != nil {
		return nil, true, err
	}
	entries := make([]placementAuditEntry, 0, len(rows))
	for _, row := range rows {
		var p placement
		if err := json.Unmarshal(row.Decision, &p); err != nil {
			return nil, true, fmt.Errorf("decode placement audit %s: %w", row.ID, err)
		}
		if p.SchedulerAction == "" {
			continue
		}
		at := p.SchedulerAt
		if at.IsZero() {
			at = row.At
		}
		entries = append(entries, placementAuditEntry{
			ID: row.ID, At: at, Action: p.SchedulerAction, Machine: firstNonEmpty(row.Machine, p.Choice, p.Target),
			TaskID: firstNonEmpty(row.TaskID, p.TaskID), PlacementID: row.ID,
			Reason: p.SchedulerReason, ForceReason: p.SchedulerForceReason,
		})
	}
	return entries, true, nil
}

type placementWarningsContextKey struct{}

func placementVerdictRank(level string) int {
	switch level {
	case placementMachineVerdictBlocked:
		return 3
	case placementMachineVerdictThrottled:
		return 2
	case placementMachineVerdictNormal:
		return 1
	default:
		return 0
	}
}

// placementVerdictsHeld reports whether any lease holder has a verdict table. Without one no machine has a verdict, so a
// start need not look its machine up for the check.
func (s *Service) placementVerdictsHeld() bool {
	s.placementSched.mu.Lock()
	defer s.placementSched.mu.Unlock()
	return len(s.placementSched.verdicts) > 0
}

// currentPlacementMachineVerdict resolves all active lease-owned tables. The strongest verdict wins and extension ids
// break ties, so the result never depends on map iteration. Missing or expired leases and expired entries fail open.
func (s *Service) currentPlacementMachineVerdict(machine string, now time.Time) (placementMachineVerdict, bool) {
	s.placementSched.mu.Lock()
	defer s.placementSched.mu.Unlock()
	var selected placementMachineVerdict
	selectedExt := ""
	found := false
	for extID, table := range s.placementSched.verdicts {
		leaseExpiry, leased := s.placementSched.leases[extID]
		if !leased || !leaseExpiry.After(now) {
			delete(s.placementSched.verdicts, extID)
			continue
		}
		verdict, ok := table[machine]
		if !ok {
			continue
		}
		if !verdict.ExpiresAt.After(now) {
			delete(table, machine)
			continue
		}
		if !found || placementVerdictRank(verdict.Level) > placementVerdictRank(selected.Level) ||
			placementVerdictRank(verdict.Level) == placementVerdictRank(selected.Level) && extID < selectedExt {
			selected, selectedExt, found = verdict, extID, true
		}
	}
	return selected, found
}

func (s *Service) placementLeaseActive(extID string, now time.Time) bool {
	s.placementSched.mu.Lock()
	defer s.placementSched.mu.Unlock()
	expiry, ok := s.placementSched.leases[extID]
	if !ok || !expiry.After(now) {
		if ok {
			delete(s.placementSched.leases, extID)
			delete(s.placementSched.verdicts, extID)
		}
		return false
	}
	return true
}

func (s *Service) replacePlacementMachineVerdicts(extID string, verdicts []placementMachineVerdict, now time.Time) bool {
	s.placementSched.mu.Lock()
	defer s.placementSched.mu.Unlock()
	expiry, ok := s.placementSched.leases[extID]
	if !ok || !expiry.After(now) {
		if ok {
			delete(s.placementSched.leases, extID)
			delete(s.placementSched.verdicts, extID)
		}
		return false
	}
	maxExpiry := now.Add(2 * placementLeaseTTL)
	table := make(map[string]placementMachineVerdict, len(verdicts))
	for _, verdict := range verdicts {
		if verdict.ExpiresAt.After(maxExpiry) {
			verdict.ExpiresAt = maxExpiry
		}
		verdict.ExpiresAt = verdict.ExpiresAt.UTC()
		table[verdict.Machine] = verdict
	}
	if s.placementSched.verdicts == nil {
		s.placementSched.verdicts = map[string]map[string]placementMachineVerdict{}
	}
	s.placementSched.verdicts[extID] = table
	return true
}

func (s *Service) recordPlacementVerdictAudit(ctx context.Context, t *PlanTask, machine, action string, verdict placementMachineVerdict, forceReason string) {
	// Audit events use their own placement IDs. The task's mutable placement can be updated by a later assignment
	// or session link without erasing an earlier blocked or forced decision.
	p := newPlacement(machine, "enforce")
	p.At = s.placementNow()
	p.TaskID = firstNonEmpty(t.TodoID, t.ReuseTodo, t.ReservedTodoID)
	if action == "blocked" {
		p.markFailed(machine, verdict.Reason)
	} else {
		p.markPending(machine)
	}
	p.ReasonKey = "scheduler_" + action
	p.Reason = verdict.Reason
	p.SchedulerAction = action
	p.SchedulerLevel = verdict.Level
	p.SchedulerReason = verdict.Reason
	p.SchedulerForceReason = forceReason
	p.SchedulerAt = p.At
	s.savePlacement(ctx, p)

	entry := placementAuditEntry{
		ID: p.ID, At: p.SchedulerAt, Action: action, Machine: machine,
		TaskID: p.TaskID, PlacementID: p.ID, Reason: verdict.Reason, ForceReason: forceReason,
	}
	s.placementSched.mu.Lock()
	s.placementSched.audit = append(s.placementSched.audit, entry)
	if len(s.placementSched.audit) > placementAuditRetain {
		s.placementSched.audit = slices.Clone(s.placementSched.audit[len(s.placementSched.audit)-placementAuditRetain:])
	}
	s.placementSched.mu.Unlock()
}

func validatePlacementForceReason(t *PlanTask) error {
	t.ForceReason = strings.TrimSpace(t.ForceReason)
	if utf8.RuneCountInString(t.ForceReason) > placementMachineVerdictReasonLimit {
		return fmt.Errorf("force_reason exceeds %d characters", placementMachineVerdictReasonLimit)
	}
	if t.ForceReason != "" && !t.ForceMachine {
		return errors.New("force_reason requires force_machine")
	}
	return nil
}

func (t *PlanTask) placementForceReason() string {
	if !t.ForceMachine {
		return ""
	}
	return strings.TrimSpace(t.ForceReason)
}

func placementSchedulerWarning(verdict placementMachineVerdict) string {
	return "machine_throttled_by_scheduler: " + verdict.Reason
}

func addPlacementWarning(ctx context.Context, warning string) {
	if sink, ok := ctx.Value(placementWarningsContextKey{}).(*[]string); ok && !slices.Contains(*sink, warning) {
		*sink = append(*sink, warning)
	}
}

func placementSchedulerWarnings(tasks []PlanTask) []string {
	var out []string
	for _, task := range tasks {
		for _, warning := range task.schedulerWarnings {
			if !slices.Contains(out, warning) {
				out = append(out, warning)
			}
		}
	}
	return out
}

// enforcePlacementMachineVerdict applies scheduler policy before a session start. Existing machine health and
// reachability checks remain independent. Only an explicit, justified force can override blocked; throttled is advisory.
// preflightPlacementMachineVerdict refuses a blocked request before planning can reroute it. A justified force is
// audited only if the plan actually starts, not when a card is merely created.
func (s *Service) preflightPlacementMachineVerdict(ctx context.Context, t *PlanTask, machine string, collectWarning bool) error {
	return s.enforcePlacementMachineVerdictMode(ctx, t, machine, collectWarning, false)
}

func (s *Service) enforcePlacementMachineVerdict(ctx context.Context, t *PlanTask, machine string, collectWarning bool) error {
	return s.enforcePlacementMachineVerdictMode(ctx, t, machine, collectWarning, true)
}

func (s *Service) enforcePlacementMachineVerdictMode(ctx context.Context, t *PlanTask, machine string, collectWarning, auditForce bool) error {
	machine = strings.TrimSpace(machine)
	if machine == "" || machine == "auto" {
		return nil
	}
	verdict, ok := s.currentPlacementMachineVerdict(machine, s.placementNow())
	if !ok || verdict.Level == placementMachineVerdictNormal {
		return nil
	}
	switch verdict.Level {
	case placementMachineVerdictBlocked:
		if forceReason := t.placementForceReason(); forceReason != "" {
			if auditForce && !t.schedulerForceAudited {
				s.recordPlacementVerdictAudit(ctx, t, machine, "forced", verdict, forceReason)
				t.schedulerForceAudited = true
			}
			return nil
		}
		s.recordPlacementVerdictAudit(ctx, t, machine, "blocked", verdict, "")
		return &placementHTTPError{status: http.StatusUnprocessableEntity, code: "machine_blocked_by_scheduler",
			err:   fmt.Errorf("machine_blocked_by_scheduler: %s", verdict.Reason),
			extra: map[string]any{"machine": machine, "reason": verdict.Reason}}
	case placementMachineVerdictThrottled:
		warning := placementSchedulerWarning(verdict)
		if !slices.Contains(t.schedulerWarnings, warning) {
			t.schedulerWarnings = append(t.schedulerWarnings, warning)
		}
		if collectWarning {
			addPlacementWarning(ctx, warning)
		}
	}
	return nil
}

func decodePlacementMachineVerdicts(w http.ResponseWriter, r *http.Request) ([]placementMachineVerdict, bool) {
	var in struct {
		Verdicts []placementMachineVerdict `json:"verdicts"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, placementBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return nil, false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		apierr.Write(w, http.StatusBadRequest, errors.New("request body must contain one JSON object"))
		return nil, false
	}
	if in.Verdicts == nil {
		apierr.Write(w, http.StatusBadRequest, errors.New("verdicts is required"))
		return nil, false
	}
	seen := map[string]bool{}
	for i := range in.Verdicts {
		verdict := &in.Verdicts[i]
		verdict.Machine = strings.TrimSpace(verdict.Machine)
		verdict.Reason = strings.TrimSpace(verdict.Reason)
		if verdict.Machine == "" {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("verdict %d: machine is required", i+1))
			return nil, false
		}
		if seen[verdict.Machine] {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("verdict %d: duplicate machine %q", i+1, verdict.Machine))
			return nil, false
		}
		seen[verdict.Machine] = true
		switch verdict.Level {
		case placementMachineVerdictBlocked, placementMachineVerdictThrottled, placementMachineVerdictNormal:
		default:
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("verdict %d: level must be blocked, throttled, or normal", i+1))
			return nil, false
		}
		if utf8.RuneCountInString(verdict.Reason) > placementMachineVerdictReasonLimit {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("verdict %d: reason exceeds %d characters", i+1, placementMachineVerdictReasonLimit))
			return nil, false
		}
		if verdict.ExpiresAt.IsZero() {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("verdict %d: expires_at must be an RFC3339 timestamp", i+1))
			return nil, false
		}
	}
	return in.Verdicts, true
}

func (s *Service) placementVerdictRoutes() {
	s.handle("PUT /api/v1/assistant/placement/machine-verdicts", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(assistantwire.RoleHeader) != roleExtension {
			apierr.Write(w, http.StatusForbidden, errors.New("only the active placement lease holder may write machine verdicts"))
			return
		}
		extID := strings.TrimSpace(r.Header.Get(ExtensionHeader))
		if extID == "" {
			apierr.Write(w, http.StatusForbidden, errors.New("the extension of this request is unknown"))
			return
		}
		if !s.placementLeaseActive(extID, s.placementNow()) {
			apierr.Write(w, http.StatusForbidden, errors.New("an active placement lease is required"))
			return
		}
		verdicts, ok := decodePlacementMachineVerdicts(w, r)
		if !ok {
			return
		}
		now := s.placementNow()
		if !s.replacePlacementMachineVerdicts(extID, verdicts, now) {
			apierr.Write(w, http.StatusForbidden, errors.New("an active placement lease is required"))
			return
		}
		s.placementSched.mu.Lock()
		table := s.placementSched.verdicts[extID]
		out := make([]placementMachineVerdict, 0, len(table))
		for _, verdict := range table {
			out = append(out, verdict)
		}
		s.placementSched.mu.Unlock()
		slices.SortFunc(out, func(a, b placementMachineVerdict) int { return strings.Compare(a.Machine, b.Machine) })
		apierr.WriteJSON(w, map[string]any{"verdicts": out})
	})

	s.handle("GET /api/v1/assistant/placement/audit", func(w http.ResponseWriter, r *http.Request) {
		fromExt, _, ok := s.checkPlacementCaller(w, r)
		if !ok {
			return
		}
		var since time.Time
		var err error
		if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
			since, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, errors.New("since must be an RFC3339 timestamp"))
				return
			}
		}
		limit := placementAuditDefaultLimit
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			limit, err = strconv.Atoi(raw)
			if err != nil || limit <= 0 || limit > placementAuditMaxLimit {
				apierr.Write(w, http.StatusBadRequest, fmt.Errorf("limit must be between 1 and %d", placementAuditMaxLimit))
				return
			}
		}
		entries, persisted, err := s.persistedPlacementAudit(r.Context(), since, placementAuditRetain)
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		if !persisted {
			s.placementSched.mu.Lock()
			entries = make([]placementAuditEntry, 0, len(s.placementSched.audit))
			for i := len(s.placementSched.audit) - 1; i >= 0; i-- {
				entries = append(entries, s.placementSched.audit[i])
			}
			s.placementSched.mu.Unlock()
		}

		visible := map[string]bool{}
		if fromExt {
			if !s.todosReadable(r.Context(), w) {
				return
			}
			ids := make([]string, 0, len(entries))
			for _, entry := range entries {
				if entry.TaskID != "" && !slices.Contains(ids, entry.TaskID) {
					ids = append(ids, entry.TaskID)
				}
			}
			hidden := s.todosHidden(r.Context(), ids, nil)
			for _, id := range ids {
				_, exists := s.todoNow(id)
				visible[id] = exists && !hidden[id]
			}
		}
		out := make([]placementAuditEntry, 0, min(limit, len(entries)))
		for _, entry := range entries {
			if !since.IsZero() && entry.At.Before(since) {
				continue
			}
			// Unknown, removed, empty, and hidden task identities fail closed for extension readers.
			if fromExt && (entry.TaskID == "" || !visible[entry.TaskID]) {
				continue
			}
			out = append(out, entry)
			if len(out) == limit {
				break
			}
		}
		apierr.WriteJSON(w, map[string]any{"audit": out})
	})
}
