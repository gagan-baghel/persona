package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/cardreport"
	"github.com/nwverse/persona/server/internal/assistant/localimage"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/visualevidence"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// Visual HITP Acceptance Evidence Gate: structured visual verification artifacts
// (screenshots, before/after metric comparison tables, and preview/recording direct links)
// attached to needs_user decisions so UI, dashboard, chart, and data-verification deliverables
// can be verified visually inside a collapsed bordered panel without pushing decision buttons
// off the mobile first screen or ever blocking card delivery on upload/file failures.

const (
	visualEvidenceMaxScreenshots  = 4
	visualEvidenceMaxMetrics      = 8
	visualEvidenceMaxLinks        = 4
	visualEvidenceLabelMaxRunes   = 60
	visualEvidenceCaptionMaxRunes = 140
	visualEvidenceMetricMaxRunes  = 40
	visualEvidenceValueMaxRunes   = 36
	visualEvidenceDeltaMaxRunes   = 24
	visualEvidenceMaxImageBytes   = botcard.MaxUploadImageBytes
)

var (
	// visualEvidencePerImageTimeout bounds reading and uploading a single screenshot to Feishu.
	visualEvidencePerImageTimeout = 5 * time.Second
	// visualEvidenceTotalTimeout bounds total visual-evidence preparation time before card send.
	visualEvidenceTotalTimeout = 10 * time.Second
)

// visualEvidence carries structured visual acceptance artifacts for a needs_user decision.
type visualEvidence struct {
	Screenshots []visualScreenshot `json:"screenshots,omitempty"`
	Metrics     []visualMetricRow  `json:"metrics,omitempty"`
	Links       []visualLink       `json:"links,omitempty"`
}

// visualScreenshot is one visual capture attached to a decision.
// ImgKey renders directly as a Feishu Card JSON 2.0 img element inside the collapsed panel;
// Path triggers a bounded, fail-open upload to Feishu before card send; PreviewURL serves as
// both an optional web preview link and the graceful fallback link when upload is unavailable.
// Rejection policy/path hygiene live in internal/assistant/visualevidence (#28548).
type visualScreenshot struct {
	Label       string `json:"label,omitempty"`
	Caption     string `json:"caption,omitempty"`
	ImgKey      string `json:"img_key,omitempty"`
	Path        string `json:"path,omitempty"`
	MachineID   string `json:"machine_id,omitempty"`
	PreviewURL  string `json:"preview_url,omitempty"`
	UploadError string `json:"upload_error,omitempty"`
	// TodoImage is the to-do image id to read from private storage and upload. It is persisted with
	// the manager's private acceptance book for retries, but task_review validation drops it and the
	// client view omits it; readTodoImageScreenshot requires the id on this to-do. The card carries
	// only the resulting Feishu img_key or a text label, never the id as a local path.
	TodoImage string `json:"todo_image,omitempty"`
	// EvidenceID references a pending task-scoped import (todo_evidence_add). It is accepted
	// only from the review tool and only for the same task; committed bytes use the ask time
	// and screenshot position, so this id never becomes a client path or URL.
	EvidenceID string `json:"evidence_id,omitempty"`
	// Bytes validated by this review's preflight, reused by the immediate card send. Never
	// serialized: a restart retries from durable ask/review state or the legacy source.
	preflightName string
	preflightData []byte
}

// visualMetricRow is one before/after verification metric comparison row.
type visualMetricRow struct {
	Metric string `json:"metric"`
	Before string `json:"before"`
	After  string `json:"after"`
	Delta  string `json:"delta,omitempty"`
	Status string `json:"status,omitempty"`
}

// visualLink is one preview, recording, dashboard, diff, or report direct link (http/https only).
type visualLink = proto.TodoCardLink

// todoVisualEvidence is the sanitized client-facing visual evidence payload exposed on todoAsk.
// It deliberately omits raw local filesystem paths, machine IDs, and internal upload error markers.
type todoVisualEvidence struct {
	Screenshots []todoVisualScreenshot `json:"screenshots,omitempty"`
	Metrics     []visualMetricRow      `json:"metrics,omitempty"`
	Links       []visualLink           `json:"links,omitempty"`
}

// todoVisualScreenshot is one sanitized screenshot entry exposed to Web/App clients.
type todoVisualScreenshot struct {
	ImageURL   string `json:"image_url,omitempty"`
	FileIndex  int    `json:"-"`
	Label      string `json:"label,omitempty"`
	Caption    string `json:"caption,omitempty"`
	ImgKey     string `json:"img_key,omitempty"`
	PreviewURL string `json:"preview_url,omitempty"`
	// Unavailable marks a screenshot whose bytes are deterministically rejected (path outside the
	// allowed roots, unreadable, too large or wrong type): clients render an "image unavailable"
	// marker instead of an empty image slot. It never carries a path or machine id.
	Unavailable bool `json:"unavailable,omitempty"`
}

// taskReviewVisualRejectionNotice names deterministic rejects; the stored ask wins, and an unprepared clone is classified read-only.
func (s *Service) taskReviewVisualRejectionNotice(ctx context.Context, t Todo, fallback *visualEvidence) string {
	ve := fallback
	var askedAt time.Time
	if a, ok := s.askCopy(t.ID); ok && a.VisualEvidence != nil {
		ve = a.VisualEvidence
		askedAt = a.AskedAt
	}
	if ve == nil {
		return ""
	}
	if n := visualevidence.RejectionNotice(len(ve.Screenshots), func(i int) (string, string, string) {
		ss := ve.Screenshots[i]
		return ss.Label, ss.ImgKey, ss.UploadError
	}); n != "" {
		return n
	}
	probe := ve.Clone()
	s.classifyUnresolvedVisualEvidence(ctx, t, probe, askedAt)
	return visualevidence.RejectionNotice(len(probe.Screenshots), func(i int) (string, string, string) {
		ss := probe.Screenshots[i]
		return ss.Label, ss.ImgKey, ss.UploadError
	})
}

// classifyUnresolvedVisualEvidence runs the component classifier behind the privacy gate.
func (s *Service) classifyUnresolvedVisualEvidence(ctx context.Context, t Todo, ve *visualEvidence, askedAt time.Time) bool {
	if ve == nil || len(ve.Screenshots) == 0 || s.askPolicyBlocked(ctx, t, &acceptAsk{VisualEvidence: ve}) {
		return false
	}
	return visualevidence.ClassifyUnresolved(ctx, len(ve.Screenshots),
		func(i int) (string, string, string) {
			ss := ve.Screenshots[i]
			if len(ss.preflightData) > 0 {
				return ss.ImgKey, "", ss.UploadError
			}
			return ss.ImgKey, ss.Path, ss.UploadError
		},
		func(ctx context.Context, i int) (string, error) {
			if len(visualevidence.ReadCommittedImage(ctx, s.store(), t.ID, askedAt, i)) > 0 {
				return "", nil
			}
			_, _, code, err := s.readVisualScreenshotBytes(ctx, t, ve.Screenshots[i])
			return code, err
		},
		func(i int, code string) { ve.Screenshots[i].UploadError = visualevidence.DisplayReadCode(code) },
		visualEvidencePerImageTimeout, visualEvidenceTotalTimeout)
}

// HasAny reports whether ve carries at least one screenshot, metric comparison row, or valid link.
func (ve *visualEvidence) HasAny() bool {
	if ve == nil {
		return false
	}
	return len(ve.Screenshots) > 0 || len(ve.Metrics) > 0 || len(ve.Links) > 0
}

// Clone returns a deep copy of ve (nil when ve is nil).
func (ve *visualEvidence) Clone() *visualEvidence {
	if ve == nil {
		return nil
	}
	cp := &visualEvidence{}
	if len(ve.Screenshots) > 0 {
		cp.Screenshots = append([]visualScreenshot(nil), ve.Screenshots...)
	}
	if len(ve.Metrics) > 0 {
		cp.Metrics = append([]visualMetricRow(nil), ve.Metrics...)
	}
	if len(ve.Links) > 0 {
		cp.Links = append([]visualLink(nil), ve.Links...)
	}
	return cp
}

// PolicyText returns all user-visible text carried by ve for exitPolicy / redaction checks.
func (ve *visualEvidence) PolicyText() string {
	if !ve.HasAny() {
		return ""
	}
	var parts []string
	for _, ss := range ve.Screenshots {
		if ss.Label != "" {
			parts = append(parts, ss.Label)
		}
		if ss.Caption != "" {
			parts = append(parts, ss.Caption)
		}
		if ss.PreviewURL != "" {
			parts = append(parts, ss.PreviewURL)
		}
	}
	for _, m := range ve.Metrics {
		parts = append(parts, m.Metric, m.Before, m.After, m.Delta)
	}
	for _, lk := range ve.Links {
		parts = append(parts, lk.Label, lk.URL)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// ToTodoView converts ve into a sanitized client-facing todoVisualEvidence (omitting raw local
// paths, machine IDs, and unsafe URLs). Returns nil when nothing safe remains.
func (ve *visualEvidence) ToTodoView() *todoVisualEvidence {
	if !ve.HasAny() {
		return nil
	}
	out := &todoVisualEvidence{}
	for i, ss := range ve.Screenshots {
		if i >= visualEvidenceMaxScreenshots {
			break
		}
		if ss.TodoImage != "" {
			// To-do attachments already render from Todo.images with their private URLs. Do not
			// add a second, URL-less visual_evidence entry (or a misleading unavailable note).
			continue
		}
		var item todoVisualScreenshot
		item.Label = clipWordSafe(oneLine(ss.Label), visualEvidenceLabelMaxRunes)
		item.Caption = clipWordSafe(oneLine(ss.Caption), visualEvidenceCaptionMaxRunes)
		if botcard.ValidImageKey(strings.TrimSpace(ss.ImgKey)) {
			item.ImgKey = strings.TrimSpace(ss.ImgKey)
		}
		if u, ok := botcard.NormalizeVisualURL(strings.TrimSpace(ss.PreviewURL)); ok {
			item.PreviewURL = u
		}
		source := ss.Path
		if source == "" {
			source = ss.EvidenceID
		}
		item.Unavailable, item.FileIndex = visualevidence.ViewPlacement(ss.ImgKey, ss.UploadError, source, i)
		if item.Unavailable || item.FileIndex > 0 || item.Label != "" || item.Caption != "" || item.ImgKey != "" || item.PreviewURL != "" {
			out.Screenshots = append(out.Screenshots, item)
		}
	}
	for i, m := range ve.Metrics {
		if i >= visualEvidenceMaxMetrics {
			break
		}
		row := visualMetricRow{
			Metric: clipWordSafe(oneLine(m.Metric), visualEvidenceMetricMaxRunes),
			Before: clipWordSafe(oneLine(m.Before), visualEvidenceValueMaxRunes),
			After:  clipWordSafe(oneLine(m.After), visualEvidenceValueMaxRunes),
			Delta:  clipWordSafe(oneLine(m.Delta), visualEvidenceDeltaMaxRunes),
			Status: visualevidence.NormalizeMetricStatus(m.Status),
		}
		if row.Metric != "" && (row.Before != "" || row.After != "") {
			out.Metrics = append(out.Metrics, row)
		}
	}
	out.Links = cardreport.ToViewLinks(ve.Links)
	if len(out.Screenshots) == 0 && len(out.Metrics) == 0 && len(out.Links) == 0 {
		return nil
	}
	return out
}

// validateVisualEvidence validates and normalizes visual_evidence on task_review(needs_user).
// Security-sensitive fields (URL schemes, img_key format, path traversal, closed enums) fail fast
// with actionable errors; excess items beyond card budgets are capped cleanly and long strings are
// clipped word-safe.
func validateVisualEvidence(in *visualEvidence) (*visualEvidence, error) {
	if in == nil {
		return nil, nil
	}
	out := &visualEvidence{}
	for idx, ss := range in.Screenshots {
		if len(out.Screenshots) >= visualEvidenceMaxScreenshots {
			break
		}
		item := visualScreenshot{
			Label:      clipWordSafe(oneLine(ss.Label), visualEvidenceLabelMaxRunes),
			Caption:    clipWordSafe(oneLine(ss.Caption), visualEvidenceCaptionMaxRunes),
			ImgKey:     strings.TrimSpace(ss.ImgKey),
			Path:       strings.TrimSpace(ss.Path),
			MachineID:  strings.TrimSpace(ss.MachineID),
			EvidenceID: strings.TrimSpace(ss.EvidenceID),
		}
		if item.ImgKey != "" && !botcard.ValidImageKey(item.ImgKey) {
			return nil, fmt.Errorf("visual_evidence.screenshots[%d].img_key: invalid Feishu img_key format", idx)
		}
		if rawPreview := strings.TrimSpace(ss.PreviewURL); rawPreview != "" {
			norm, ok := botcard.NormalizeVisualURL(rawPreview)
			if !ok {
				return nil, fmt.Errorf("visual_evidence.screenshots[%d].preview_url: must be a valid http(s) URL without whitespace or control characters", idx)
			}
			item.PreviewURL = norm
		}
		if item.Path != "" {
			cleanPath, err := visualevidence.ValidateImagePathSyntax(item.Path)
			if err != nil {
				return nil, fmt.Errorf("visual_evidence.screenshots[%d].path: %w", idx, err)
			}
			item.Path = cleanPath
		}
		if item.ImgKey == "" && item.Path == "" && item.PreviewURL == "" && item.EvidenceID == "" {
			return nil, fmt.Errorf("visual_evidence.screenshots[%d]: must specify at least one of img_key, path, or preview_url", idx)
		}
		out.Screenshots = append(out.Screenshots, item)
	}

	for idx, m := range in.Metrics {
		if len(out.Metrics) >= visualEvidenceMaxMetrics {
			break
		}
		metric := clipWordSafe(oneLine(m.Metric), visualEvidenceMetricMaxRunes)
		before := clipWordSafe(oneLine(m.Before), visualEvidenceValueMaxRunes)
		after := clipWordSafe(oneLine(m.After), visualEvidenceValueMaxRunes)
		delta := clipWordSafe(oneLine(m.Delta), visualEvidenceDeltaMaxRunes)
		rawStatus := strings.TrimSpace(m.Status)
		status := visualevidence.NormalizeMetricStatus(rawStatus)
		if rawStatus != "" && status == "" {
			return nil, fmt.Errorf("visual_evidence.metrics[%d].status: must be one of improved, regressed, unchanged, pass, fail, warn", idx)
		}
		if metric == "" || (before == "" && after == "") {
			return nil, fmt.Errorf("visual_evidence.metrics[%d]: metric and at least one of before/after are required", idx)
		}
		out.Metrics = append(out.Metrics, visualMetricRow{
			Metric: metric,
			Before: before,
			After:  after,
			Delta:  delta,
			Status: status,
		})
	}

	validLinks, err := cardreport.ValidateEvidenceLinks(in.Links)
	if err != nil {
		return nil, err
	}
	out.Links = validLinks

	if !out.HasAny() {
		return nil, nil
	}
	return out, nil
}

// preparedVisualShot keeps admitted bytes out of ledger JSON and in-memory review copies.
type preparedVisualShot struct {
	name, mime string
	data       []byte
}

// preflightTaskVisualEvidence refuses deterministic bad sources before commit. Privacy blocks
// all probes; transient failures stay fail-open.
func (s *Service) preflightTaskVisualEvidence(ctx context.Context, t Todo, decision reviewDecision) (map[int]preparedVisualShot, string, error) {
	ve := decision.VisualEvidence
	if ve == nil || len(ve.Screenshots) == 0 {
		return nil, "", nil
	}
	privacyAsk := &acceptAsk{VisualEvidence: ve, Headline: decision.Headline, Reason: decision.Reason,
		EvidenceDetail: decision.EvidenceDetail, CostOfWaiting: decision.CostOfWaiting, Options: decision.Options}
	if ag := lastAgent(t); ag.SessionID != "" {
		privacyAsk.MachineID, privacyAsk.SessionID = ag.MachineID, ag.SessionID
	}
	if s.askPolicyBlocked(ctx, t, privacyAsk) {
		return nil, "", nil
	}
	prepared := make(map[int]preparedVisualShot)
	refused, warnings := visualevidence.Preflight(ctx, len(ve.Screenshots),
		func(i int) (label, imgKey, p, preview string) {
			ss := ve.Screenshots[i]
			p = ss.Path
			if p == "" && ss.EvidenceID != "" {
				p = "task-evidence:" + ss.EvidenceID
			}
			return ss.Label, ss.ImgKey, p, ss.PreviewURL
		},
		func(imgCtx context.Context, i int) (string, error) {
			ss := ve.Screenshots[i]
			if ss.TodoImage != "" || (ss.Path == "" && ss.EvidenceID == "") || botcard.ValidImageKey(strings.TrimSpace(ss.ImgKey)) {
				return "", nil
			}
			name, data, code, err := s.readVisualScreenshotBytes(imgCtx, t, ss)
			if err == nil {
				mime, _, _ := botcard.DetectImageMIME(data)
				prepared[i] = preparedVisualShot{name: name, mime: mime, data: data}
			}
			return code, err
		}, visualEvidencePerImageTimeout, visualEvidenceTotalTimeout)
	if err := visualevidence.PreflightError(refused); err != nil {
		return nil, "", err
	}
	return prepared, visualevidence.PreflightNotice(warnings), nil
}

// maybeRedirectTaskAcceptanceAsk keeps task acceptance in task_review only for an explicit
// todo_id the caller may review. Missing/unreadable tasks and unauthorized callers fall through
// to the ordinary ask_user behavior; this is a routing guard, not a new task permission check.
func (s *Service) maybeRedirectTaskAcceptanceAsk(ctx context.Context, self string, raw json.RawMessage) error {
	todoID := visualevidence.AskUserTodoID(raw)
	if todoID == "" {
		return nil
	}
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return nil // routing aid only; a store outage must not block unrelated questions
	}
	t, ok := s.todoNow(todoID)
	if !ok || !s.canReviewLedger(ctx, self, t, t.Supervision) {
		return nil
	}
	hasEvidence := t.Supervision != nil && slices.ContainsFunc(t.Supervision.Reviews, func(r TaskReview) bool {
		return r.VisualEvidence != nil && len(r.VisualEvidence.Screenshots) > 0
	})
	if skeleton := visualevidence.AskUserRedirect(raw, hasEvidence); skeleton != "" {
		return errors.New(skeleton)
	}
	return nil
}

// ---- Privacy / Isolation Gate & Bounded Fail-Open Image Upload ----

// askPolicyBlocked reports whether task t or its pending ask a must be withheld from outbound
// Feishu surfaces (including uploading visual evidence to Feishu cloud, embedding visual evidence
// on Feishu decision cards, and listing tasks on Feishu batch decision cards). It fails closed on
// track/space isolation (Health/Redact/ConfirmOutbound), store lookup errors (via todoPolicyBlocked),
// private "Just me" turns across the ask and all bound agents/conversations, and content-level
// exitPolicy matches (including text inside a.VisualEvidence).
func (s *Service) askPolicyBlocked(ctx context.Context, t Todo, a *acceptAsk) bool {
	hintMachine := ""
	if a != nil && strings.TrimSpace(a.MachineID) != "" {
		hintMachine = strings.TrimSpace(a.MachineID)
	} else if ag := lastAgent(t); ag.MachineID != "" {
		hintMachine = ag.MachineID
	}
	if s.todoPolicyBlocked(ctx, hintMachine, t) {
		return true
	}

	cfg := s.settings(ctx)
	checkJustMeSession := func(sid string) bool {
		if sid == "" {
			return false
		}
		for _, m := range []string{hintMachine, cfg.MachineID, cfg.mainRouteMachine(), s.conversationMachine(ctx, sid, "")} {
			if m != "" && s.justMeNow(m, sid) {
				return true
			}
		}
		return false
	}
	if a != nil && a.MachineID != "" && a.SessionID != "" && s.justMeNow(a.MachineID, a.SessionID) {
		return true
	}
	if checkJustMeSession(t.Origin) {
		return true
	}
	if t.Supervision != nil && t.Supervision.Supervisor != "" && checkJustMeSession(t.Supervision.Supervisor) {
		return true
	}
	for _, ag := range t.Agents {
		if ag.MachineID != "" && ag.SessionID != "" && s.justMeNow(ag.MachineID, ag.SessionID) {
			return true
		}
		if ag.Cwd != "" {
			if sp := identity.SpaceAt(ag.Cwd); sp != "" {
				if pol := s.trackPolicy(ctx, sp); pol.ConfirmOutbound || pol.Redact {
					return true
				}
			}
		}
		if ag.SessionID != "" && s.sessionSpacePolicyBlocked(ctx, ag.MachineID, ag.SessionID) {
			return true
		}
	}

	var visualText string
	var parts []string
	if title := strings.TrimSpace(t.Title); title != "" {
		parts = append(parts, title)
	}
	if notes := strings.TrimSpace(t.Notes); notes != "" {
		parts = append(parts, notes)
	}
	if a != nil {
		if h, d := decisionHeadlineAndDetail(a); h != "" || d != "" {
			parts = append(parts, h, d)
		}
		if r := strings.TrimSpace(a.Reason); r != "" {
			parts = append(parts, r)
		}
		if c := fullCostOfWaiting(a); c != "" {
			parts = append(parts, c)
		}
		for _, o := range a.Options {
			parts = append(parts, o.Label, o.LeadsTo)
		}
		if vt := a.VisualEvidence.PolicyText(); vt != "" {
			visualText = vt
			parts = append(parts, vt)
		}
	}
	combinedText := strings.Join(parts, "\n")
	if combinedText == "" {
		return false
	}

	sessionID := t.Origin
	if sessionID == "" && t.Supervision != nil {
		sessionID = t.Supervision.Supervisor
	}
	checkExit := func(sid, space string) bool {
		// Inspect visual evidence text directly first so long task notes cannot clip it past infoTagTurnText.
		if visualText != "" {
			if pol := s.exitPolicy(ctx, visualText, sid, space); pol.Redact || pol.ConfirmOutbound {
				return true
			}
		}
		if pol := s.exitPolicy(ctx, combinedText, sid, space); pol.Redact || pol.ConfirmOutbound {
			return true
		}
		return false
	}
	space, _ := s.selfSpace(ctx, sessionID)
	if checkExit(sessionID, space) {
		return true
	}
	if t.Supervision != nil && t.Supervision.Supervisor != "" && t.Supervision.Supervisor != sessionID {
		supSpace, _ := s.selfSpace(ctx, t.Supervision.Supervisor)
		if checkExit(t.Supervision.Supervisor, supSpace) {
			return true
		}
	}
	for _, sp := range t.Spaces {
		if checkExit(sessionID, sp.Space) {
			return true
		}
	}
	for _, ag := range t.Agents {
		if sp := identity.SpaceAt(ag.Cwd); sp != "" {
			if checkExit(sessionID, sp) {
				return true
			}
		}
	}
	return false
}

// prepareDecisionTodoImages appends images attached to the to-do itself to a decision's screenshots,
// before upload. They are manager-private references (TodoImage); the Web/API view never receives the
// id as a path and the card only ever shows the uploaded img_key or a text fallback. Existing
// task_review screenshots come first, and the same four-image cap applies.
func (s *Service) prepareDecisionTodoImages(t Todo, a *acceptAsk) {
	if a == nil || !decideAsk(a) || len(t.Images) == 0 {
		return
	}
	if a.VisualEvidence == nil {
		a.VisualEvidence = &visualEvidence{}
	}
	have := len(a.VisualEvidence.Screenshots)
	if have >= visualEvidenceMaxScreenshots {
		return
	}
	existing := make(map[string]bool, have)
	for _, ss := range a.VisualEvidence.Screenshots {
		existing[ss.TodoImage] = true
	}
	for _, im := range t.Images {
		if have >= visualEvidenceMaxScreenshots {
			break
		}
		if im.ID == "" || existing[im.ID] {
			continue
		}
		a.VisualEvidence.Screenshots = append(a.VisualEvidence.Screenshots, visualScreenshot{
			Label:     clipWordSafe(oneLine(sanitizeAttachmentName(im.Name)), visualEvidenceLabelMaxRunes),
			TodoImage: im.ID,
		})
		existing[im.ID] = true
		have++
	}
}

// prepareVisualEvidence resolves any local/agent-machine screenshot paths or to-do image references in
// a.VisualEvidence into Feishu img_keys before posting a decision card. It enforces the fail-closed
// privacy gate BEFORE any local file read, node file.chunk RPC, or Feishu upload, operates on a deep
// clone to avoid sharing mutable pointers across goroutines, and degrades strictly fail-open per
// screenshot so upload or file errors NEVER block or fail sending the decision card.
func (s *Service) prepareVisualEvidence(ctx context.Context, t Todo, a *acceptAsk) bool {
	if a == nil || a.VisualEvidence == nil || len(a.VisualEvidence.Screenshots) == 0 {
		return false
	}
	if s.askPolicyBlocked(ctx, t, a) {
		s.logf("task %s: visual evidence upload skipped by privacy/isolation policy", t.ID)
		return false
	}
	needsWork := false
	for i := range a.VisualEvidence.Screenshots {
		if i >= visualEvidenceMaxScreenshots {
			break
		}
		ss := a.VisualEvidence.Screenshots[i]
		if !botcard.ValidImageKey(strings.TrimSpace(ss.ImgKey)) && visualevidence.NeedsUpload(ss.Path, ss.TodoImage, ss.EvidenceID) {
			needsWork = true
			break
		}
	}
	if !needsWork {
		return false
	}

	totalCtx, totalCancel := context.WithTimeout(ctx, visualEvidenceTotalTimeout)
	defer totalCancel()

	ve := a.VisualEvidence.Clone()
	changed := false
	limit := min(len(ve.Screenshots), visualEvidenceMaxScreenshots)
	for i := 0; i < limit; i++ {
		ss := &ve.Screenshots[i]
		if botcard.ValidImageKey(strings.TrimSpace(ss.ImgKey)) || !visualevidence.NeedsUpload(ss.Path, ss.TodoImage, ss.EvidenceID) {
			continue
		}
		if totalCtx.Err() != nil {
			ss.UploadError = "timeout"
			changed = true
			continue
		}
		imgCtx, imgCancel := context.WithTimeout(totalCtx, visualEvidencePerImageTimeout)
		var name string
		var data []byte
		if len(ss.preflightData) > 0 {
			name, data = ss.preflightName, ss.preflightData
		} else if stored := visualevidence.ReadCommittedImage(imgCtx, s.store(), t.ID, a.AskedAt, i); len(stored) > 0 {
			name, data = "evidence", stored
		} else {
			var code string
			var readErr error
			name, data, code, readErr = s.readVisualScreenshotBytes(imgCtx, t, *ss)
			if readErr != nil {
				imgCancel()
				ss.UploadError = visualevidence.DisplayReadCode(code)
				changed = true
				s.logf("task %s: visual evidence screenshot[%d] degraded (%s): %v", t.ID, i, code, readErr)
				continue
			}
		}
		var res struct {
			ImageKey string `json:"image_key"`
		}
		err := s.appCall(imgCtx, AppFeishu, FeishuUploadImage, map[string]any{
			"name": name,
			"data": data,
		}, &res)
		imgCancel()
		if err != nil || !botcard.ValidImageKey(res.ImageKey) {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(imgCtx.Err(), context.DeadlineExceeded) || errors.Is(totalCtx.Err(), context.DeadlineExceeded) {
				ss.UploadError = "timeout"
			} else {
				ss.UploadError = "upload_failed"
			}
			changed = true
			s.logf("task %s: visual evidence screenshot[%d] upload degraded (%s): %v", t.ID, i, ss.UploadError, err)
			continue
		}
		ss.ImgKey = res.ImageKey
		ss.UploadError = ""
		changed = true
	}
	if changed {
		a.VisualEvidence = ve
	}
	return changed
}

// readTodoImageScreenshot reads one image attached to the same to-do. The id must be in the
// to-do's current image metadata, so a decision cannot use this path to read another image.
func (s *Service) readTodoImageScreenshot(ctx context.Context, t Todo, imageID string) (string, []byte, error) {
	imageID = strings.TrimSpace(imageID)
	if imageID == "" || !slices.ContainsFunc(t.Images, func(im TodoImage) bool { return im.ID == imageID }) {
		return "", nil, errors.New("image is not attached to this to-do")
	}
	var (
		img db.TodoImage
		err error
	)
	if st, ok := s.store().(todoImageStore); ok {
		img, err = st.TodoImageContent(ctx, t.ID, imageID)
	} else {
		// The storeless book keeps the bytes privately; copyTodoLocked deliberately does not carry them.
		s.todos.mu.RLock()
		cur := s.todos.todos[t.ID]
		if cur != nil {
			img.Data = cur.imageData[imageID]
			for _, meta := range cur.Images {
				if meta.ID == imageID {
					img.Mime, img.Name = meta.Mime, meta.Name
					break
				}
			}
		}
		s.todos.mu.RUnlock()
		if len(img.Data) == 0 {
			err = db.ErrTodoImageNotFound
		}
	}
	if err != nil {
		return "", nil, err
	}
	if len(img.Data) == 0 || int64(len(img.Data)) > visualEvidenceMaxImageBytes {
		return "", nil, errors.New("to-do image is empty or too large")
	}
	if _, _, ok := botcard.DetectImageMIME(img.Data); !ok {
		return "", nil, errors.New("to-do image bytes are not a supported image")
	}
	name := sanitizeAttachmentName(img.Name)
	if name == "" {
		name = "todo-image"
	}
	return name, img.Data, nil
}

func (s *Service) readVisualScreenshotBytes(ctx context.Context, t Todo, ss visualScreenshot) (name string, data []byte, errCode string, err error) {
	if ss.EvidenceID != "" {
		st, ok := s.store().(interface {
			PendingDecisionImageContent(context.Context, string, string) (db.DecisionImage, error)
		})
		if !ok {
			return "", nil, visualevidence.CodeNotFound, errors.New("task evidence storage is unavailable")
		}
		im, err := st.PendingDecisionImageContent(ctx, t.ID, ss.EvidenceID)
		if err != nil {
			if errors.Is(err, db.ErrTodoImageNotFound) {
				return "", nil, visualevidence.CodeNotFound, err
			}
			return "", nil, visualevidence.CodeRemoteUnavailable, err
		}
		if len(im.Data) == 0 || int64(len(im.Data)) > visualEvidenceMaxImageBytes {
			return "", nil, visualevidence.CodeTooLarge, errors.New("imported image is empty or too large")
		}
		if _, _, ok := botcard.DetectImageMIME(im.Data); !ok {
			return "", nil, visualevidence.CodeInvalidFormat, errors.New("imported bytes are not a supported image")
		}
		return im.Name, im.Data, "", nil
	}
	if ss.TodoImage != "" {
		name, data, err = s.readTodoImageScreenshot(ctx, t, ss.TodoImage)
		if err != nil {
			return "", nil, "todo_image_unavailable", err
		}
		return name, data, "", nil
	}
	cleanPath, syntaxErr := visualevidence.ValidateImagePathSyntax(ss.Path)
	if syntaxErr != nil {
		return "", nil, "invalid_path", syntaxErr
	}
	root := strings.TrimSpace(s.visualEvidenceRoot)
	reqMachine := strings.TrimSpace(ss.MachineID)
	hubMachine := strings.TrimSpace(s.settings(ctx).MachineID)
	// An omitted machine_id follows the same local-target rule as the rest of this manager's
	// evidence path. It must not silently skip the scratch allow-list (#28964).
	targetsHub := reqMachine == "" || hubMachine != "" && s.sameMachine(reqMachine, hubMachine)
	// Owner-gated arbitrary host path (#33507): off by default; content/size/symlink/credential checks apply.
	if targetsHub && settings.BoolOn(s.settings(ctx).VisualEvidenceAnyPath) {
		return localimage.ReadArbitraryHub(cleanPath, s.decisionScratchRoot, s.visualEvidenceRoot)
	}
	// When a hub-local artifact root is configured and the request targets the local hub (either
	// implicitly with empty machine_id or explicitly naming hubMachine), ALWAYS enforce local root
	// containment so setting machine_id cannot bypass visualEvidenceRoot.
	if root != "" && targetsHub {
		return readContainedLocalImage(root, cleanPath)
	}
	if s.decisionScratchRoot != "" && filepath.IsAbs(cleanPath) && targetsHub {
		// Accept a symlinked HostDataDir/alias of the scratch root after resolving an existing
		// target. A missing file has no real path but still gets the precise not_found code when
		// its lexical name is under the configured root; os.Root rejects any link escape.
		realRoot, rootErr := filepath.EvalSymlinks(s.decisionScratchRoot)
		if rootErr == nil {
			if realPath, pathErr := filepath.EvalSymlinks(cleanPath); pathErr == nil &&
				visualevidence.StrictlyUnderAny(realPath, []string{realRoot}) {
				return readContainedLocalImage(realRoot, realPath)
			}
		}
		if localimage.WithinRoot(s.decisionScratchRoot, cleanPath) {
			return readContainedLocalImage(s.decisionScratchRoot, cleanPath)
		}
	}
	// Never read uncontained arbitrary paths from the assistant host's filesystem or personal home
	// directories. Remote agent artifacts require an absolute canonical path strictly inside a
	// task-bound agent's working directory (TodoAgent.Cwd) and are fetched via node file.chunk RPC
	// (which also enforces node/pathguard.go secret protections; note PERSONA_HOME/task-workspaces
	// and repos are node-internal control directories kept off-limits by pathguard.go).
	if !strings.HasPrefix(cleanPath, "/") {
		return "", nil, "invalid_path", errors.New("remote image path must be an absolute path inside the task workspace")
	}
	normPath := path.Clean(cleanPath)
	if normPath != cleanPath {
		return "", nil, "invalid_path", errors.New("image path must be canonical")
	}
	machine, allowedCwds, ok := s.visualEvidenceRemoteTarget(t, reqMachine)
	if !ok {
		return "", nil, "invalid_path", errors.New("machine is not bound to a workspace of this task")
	}
	if !visualevidence.StrictlyUnderAny(normPath, allowedCwds) {
		return "", nil, "invalid_path", errors.New("image path is outside the task's bound agent workspace")
	}
	return s.readTaskMachineImage(ctx, machine, normPath)
}

// visualEvidenceRemoteTarget resolves the remote task-bound machine and its valid non-root agent
// workspace directories permitted to serve a screenshot via node file.chunk RPC. It NEVER grants
// implicit access to hubMachine unless a task agent is explicitly bound there with a non-root Cwd.
func (s *Service) visualEvidenceRemoteTarget(t Todo, requested string) (machine string, cwds []string, ok bool) {
	return visualevidence.ResolveRemoteTarget(requested, len(t.Agents), func(i int) (string, string) {
		return t.Agents[i].MachineID, t.Agents[i].Cwd
	}, s.sameMachine)
}

// visualHandoffHint builds the advisory missing-images suffix from the Agent's latest turn.
func (s *Service) visualHandoffHint(ctx context.Context, t Todo, ve *visualEvidence, check bool) string {
	ag := lastAgent(t)
	if ag.SessionID == "" {
		return ""
	}
	items, ok := s.lastTurnItems(ctx, ag.MachineID, ag.SessionID)
	if !ok {
		return ""
	}
	return visualevidence.HandoffHint(items, ve != nil && len(ve.Screenshots) > 0, check)
}

// readContainedLocalImage reads an image strictly contained inside root.
func readContainedLocalImage(root, p string) (string, []byte, string, error) {
	return localimage.ReadContainedNamed(root, p)
}

// readTaskMachineImage reads a bounded image file from machine via Persona's node file.chunk RPC
// (which applies node pathguard rules), enforcing <= 5 MiB size and real image magic bytes.
func (s *Service) readTaskMachineImage(ctx context.Context, machine, p string) (string, []byte, string, error) {
	name, data, code, err := visualevidence.ReadTaskImage(ctx, machine, p, visualEvidenceMaxImageBytes, s.call)
	if err != nil {
		return name, data, code, err
	}
	return sanitizeAttachmentName(name), data, code, err
}

// ---- Card & Plain-Text Rendering ----

func visualEvidenceSummary(l i18n.Lang, ve *visualEvidence) string {
	if !ve.HasAny() {
		return ""
	}
	links := make([]string, len(ve.Links))
	for i, lk := range ve.Links {
		links[i] = lk.URL
	}
	return visualevidence.Summary(l, min(len(ve.Screenshots), visualEvidenceMaxScreenshots),
		len(visualMetricRowsFiltered(ve)), visualevidence.UniqueLinkCount(links, visualEvidenceMaxLinks))
}

func visualMetricRowsFiltered(ve *visualEvidence) []visualMetricRow {
	if ve == nil || len(ve.Metrics) == 0 {
		return nil
	}
	rows := make([]visualMetricRow, 0, min(len(ve.Metrics), visualEvidenceMaxMetrics))
	for _, m := range ve.Metrics {
		if len(rows) >= visualEvidenceMaxMetrics {
			break
		}
		metric := clipWordSafe(oneLine(m.Metric), visualEvidenceMetricMaxRunes)
		before := clipWordSafe(oneLine(m.Before), visualEvidenceValueMaxRunes)
		after := clipWordSafe(oneLine(m.After), visualEvidenceValueMaxRunes)
		if metric == "" || (before == "" && after == "") {
			continue
		}
		rows = append(rows, visualMetricRow{
			Metric: metric,
			Before: before,
			After:  after,
			Delta:  clipWordSafe(oneLine(m.Delta), visualEvidenceDeltaMaxRunes),
			Status: visualevidence.NormalizeMetricStatus(m.Status),
		})
	}
	return rows
}

// visualMetricsColumnElements renders before/after metric comparisons as Card JSON 2.0 weighted
// column_set rows legal inside a collapsible_panel (where tag="table" is forbidden by Feishu).
func visualMetricsColumnElements(l i18n.Lang, rows []visualMetricRow) []map[string]any {
	if len(rows) == 0 {
		return nil
	}
	hasDelta := false
	for _, r := range rows {
		if r.Delta != "" || r.Status != "" {
			hasDelta = true
			break
		}
	}
	headers := []string{
		i18n.T(l, "assistant-reports.decision_visual_col_metric"),
		i18n.T(l, "assistant-reports.decision_visual_col_before"),
		i18n.T(l, "assistant-reports.decision_visual_col_after"),
	}
	weights := []int{2, 1, 1}
	if hasDelta {
		headers = append(headers, i18n.T(l, "assistant-reports.decision_visual_col_delta"))
		weights = append(weights, 1)
	}
	out := make([]map[string]any, 0, len(rows)+1)
	if hdr := botcard.MetricColumnsRow(headers, weights, true); hdr != nil {
		out = append(out, hdr)
	}
	for _, r := range rows {
		cells := []string{r.Metric, r.Before, r.After}
		if hasDelta {
			cells = append(cells, visualevidence.FormatMetricDelta(r.Delta, r.Status))
		}
		if rowEl := botcard.MetricColumnsRow(cells, weights, false); rowEl != nil {
			out = append(out, rowEl)
		}
	}
	return out
}

func visualMetricsBulletMarkdown(l i18n.Lang, rows []visualMetricRow) string {
	if len(rows) == 0 {
		return ""
	}
	lines := []string{i18n.T(l, "assistant-reports.decision_visual_metrics_heading")}
	for _, r := range rows {
		line := "- **" + botcard.EscapeMarkdownSafe(r.Metric) + "**: " +
			botcard.EscapeMarkdownSafe(r.Before) + " → " + botcard.EscapeMarkdownSafe(r.After)
		if d := visualevidence.FormatMetricDelta(r.Delta, r.Status); d != "" {
			line += " (" + botcard.EscapeMarkdownSafe(d) + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// visualScreenshotElements renders the labeled screenshots and their fail-open text fallbacks.
func visualScreenshotElements(l i18n.Lang, ve *visualEvidence, withHeading bool) []map[string]any {
	if ve == nil {
		return nil
	}
	return visualevidence.ScreenshotElements(l, len(ve.Screenshots), withHeading, func(i int) (string, string, string, string, string) {
		ss := ve.Screenshots[i]
		return ss.Label, ss.Caption, ss.PreviewURL, ss.ImgKey, ss.UploadError
	})
}

// visualEvidencePanelElements builds the Card JSON 2.0 elements placed inside the decision card's
// bordered collapsible panel: compact before/after metric comparison rows (weighted column_set
// rows legal inside collapsible_panel, degrading to bullet markdown when component/byte budget is
// tight), screenshots (native img blocks when a valid img_key is available, or graceful
// preview-link / plain-text notes on degradation), and direct preview/recording links.
func visualEvidencePanelElements(l i18n.Lang, ve *visualEvidence, useColumns bool) []map[string]any {
	if !ve.HasAny() {
		return nil
	}
	var els []map[string]any

	// 1. Before / After metric comparison (column_set rows or compact bullet fallback when tight).
	if rows := visualMetricRowsFiltered(ve); len(rows) > 0 {
		if useColumns {
			els = append(els, botcard.MarkdownBlock(i18n.T(l, "assistant-reports.decision_visual_metrics_heading")))
			els = append(els, visualMetricsColumnElements(l, rows)...)
		} else {
			els = append(els, botcard.MarkdownBlock(visualMetricsBulletMarkdown(l, rows)))
		}
	}

	// 2. Visual captures (screenshots with img_key or graceful fallback).
	els = append(els, visualScreenshotElements(l, ve, true)...)

	// 3. Preview / recording / report direct links (http/https only).
	if len(ve.Links) > 0 {
		var linkLines []string
		seen := map[string]bool{}
		for _, lk := range ve.Links {
			if len(linkLines) >= visualEvidenceMaxLinks {
				break
			}
			safeURL, ok := botcard.NormalizeVisualURL(strings.TrimSpace(lk.URL))
			if !ok || seen[safeURL] {
				continue
			}
			seen[safeURL] = true
			label := clipWordSafe(oneLine(lk.Label), visualEvidenceLabelMaxRunes)
			if label == "" {
				label = visualevidence.LinkFallbackLabel(safeURL)
			}
			kindPrefix := ""
			if kindLabel := visualevidence.LinkKindLabel(l, lk.Kind); kindLabel != "" {
				kindPrefix = botcard.EscapeMarkdownSafe(kindLabel) + ": "
			}
			linkLines = append(linkLines, "- "+kindPrefix+"["+botcard.EscapeMarkdownSafe(label)+"]("+safeURL+")")
		}
		if len(linkLines) > 0 {
			block := i18n.T(l, "assistant-reports.decision_visual_links_heading") + "\n" + strings.Join(linkLines, "\n")
			els = append(els, botcard.MarkdownBlock(block))
		}
	}

	return els
}

// appendBoundedDecisionPanel attaches the bordered collapsible_panel carrying optional visual
// evidence elements plus text detail sections while guaranteeing the finished Feishu Card JSON 2.0
// (including its actual trailing note, link buttons measured dynamically via buildTail, and
// workbench stamp headroom) stays strictly within botcard.MaxFeishuCardComponents (200) and
// botcard.MaxBytes (24000).
func appendBoundedDecisionPanel(c *botcard.Card, l i18n.Lang, title string, ve *visualEvidence, detailSections []string, buildTail func(*botcard.Card)) {
	var tailComps, tailBytes int
	if buildTail != nil {
		tailProbe := botcard.NewCard("", "", "")
		buildTail(tailProbe)
		tailComps = botcard.CountComponents(tailProbe.Body.Elements)
		tailBytes = botcard.ElementBytes(buildTail)
	}
	// Reserve headroom for extmgr's decorateFeishuDMCard workbench stamp button (+3 components, ~600 B).
	const (
		stampReserveComponents = 4
		stampReserveBytes      = 700
	)
	reserveComponents := tailComps + stampReserveComponents
	reserveBytes := tailBytes + stampReserveBytes
	if ve != nil && len(ve.Screenshots) > 0 {
		// Screenshots are the evidence the owner must actually look at: give them their own
		// expanded group below the action row. Metrics, links and long text stay in the collapsed
		// details panel. The byte/component budget decides whether the group fits; otherwise the
		// bounded details path keeps the labels and safe links.
		shots := &visualEvidence{Screenshots: ve.Screenshots}
		shotElems := visualScreenshotElements(l, shots, false)
		shotTitle := strings.Trim(i18n.T(l, "assistant-reports.decision_visual_screenshots_heading"), "*")
		probe := botcard.NewCard("", "", "")
		probe.PanelElements(shotTitle, true, shotElems...)
		shotBytes := botcard.ElementBytes(func(tmp *botcard.Card) {
			tmp.PanelElements(shotTitle, true, shotElems...)
		})
		shotComps := botcard.CountComponents(probe.Body.Elements)
		if len(probe.Body.Elements) > 0 &&
			botcard.CountComponents(c.Body.Elements)+shotComps+reserveComponents <= botcard.MaxFeishuCardComponents &&
			len(c.JSON())+shotBytes+reserveBytes <= botcard.MaxBytes {
			c.PanelElements(shotTitle, true, shotElems...)
			veWithoutShots := ve.Clone()
			veWithoutShots.Screenshots = nil
			ve = veWithoutShots
		}
	}
	if !ve.HasAny() {
		if len(detailSections) > 0 {
			c.Panel(title, false, strings.Join(detailSections, "\n\n"))
		}
		return
	}
	baseComps := botcard.CountComponents(c.Body.Elements)
	baseBytes := len(c.JSON())
	fits := func(elems []map[string]any) bool {
		if len(elems) == 0 {
			return false
		}
		probe := botcard.NewCard("", "", "")
		probe.PanelElements(title, false, elems...)
		panelComps := botcard.CountComponents(probe.Body.Elements)
		if baseComps+panelComps+reserveComponents > botcard.MaxFeishuCardComponents {
			return false
		}
		panelBytes := botcard.ElementBytes(func(tmp *botcard.Card) {
			tmp.PanelElements(title, false, elems...)
		})
		return baseBytes+panelBytes+reserveBytes <= botcard.MaxBytes
	}

	buildElems := func(useColumns bool, details []string) []map[string]any {
		var elems []map[string]any
		elems = append(elems, visualEvidencePanelElements(l, ve, useColumns)...)
		if len(details) > 0 {
			elems = append(elems, botcard.MarkdownBlock(strings.Join(details, "\n\n")))
		}
		return elems
	}

	// Fast path: full visual column_set metrics + screenshots + links + all text details fit cleanly.
	if elems := buildElems(true, detailSections); fits(elems) {
		c.PanelElements(title, false, elems...)
		return
	}
	// Degrade metric column_set rows to compact bullet markdown when component or byte budget is tight.
	if elems := buildElems(false, detailSections); fits(elems) {
		c.PanelElements(title, false, elems...)
		return
	}
	// Drop trailing text detail sections progressively while keeping visual evidence intact.
	keptDetails := append([]string(nil), detailSections...)
	for len(keptDetails) > 0 {
		keptDetails = keptDetails[:len(keptDetails)-1]
		if elems := buildElems(false, keptDetails); fits(elems) {
			c.PanelElements(title, false, elems...)
			return
		}
	}
	// Last resort: drop trailing elements from visual evidence until within caps.
	vis := visualEvidencePanelElements(l, ve, false)
	for len(vis) > 0 {
		if fits(vis) {
			c.PanelElements(title, false, vis...)
			return
		}
		vis = vis[:len(vis)-1]
	}
}

// formatVisualEvidencePlain renders a concise plain-text summary of ve for Web/App question
// views (todoAsk.Question) and push notifications (decisionLines), without leaking local paths.
func formatVisualEvidencePlain(l i18n.Lang, ve *visualEvidence) string {
	if !ve.HasAny() {
		return ""
	}
	var sections []string
	if rows := visualMetricRowsFiltered(ve); len(rows) > 0 {
		lines := []string{strings.Trim(i18n.T(l, "assistant-reports.decision_visual_metrics_heading"), "*")}
		for _, r := range rows {
			line := "- " + r.Metric + ": " + r.Before + " → " + r.After
			if d := visualevidence.FormatMetricDelta(r.Delta, r.Status); d != "" {
				line += " (" + d + ")"
			}
			lines = append(lines, line)
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}
	limit := min(len(ve.Screenshots), visualEvidenceMaxScreenshots)
	var lines []string
	for i := 0; i < limit; i++ {
		ss := ve.Screenshots[i]
		if ss.TodoImage != "" {
			continue // already attached to the to-do; the phone push has no image payload.
		}
		label := clipWordSafe(oneLine(ss.Label), visualEvidenceLabelMaxRunes)
		if label == "" {
			label = i18n.T(l, "assistant-reports.decision_visual_screenshot_default", i18n.Args{"n": i + 1})
		}
		line := "- " + label
		if capText := clipWordSafe(oneLine(ss.Caption), visualEvidenceCaptionMaxRunes); capText != "" {
			line += ": " + capText
		}
		if visualevidence.RejectCode(ss.ImgKey, ss.UploadError) != "" {
			line += " — " + i18n.T(l, "assistant-reports.decision_visual_screenshot_unavailable_badge")
		}
		if safeURL, ok := botcard.NormalizeVisualURL(strings.TrimSpace(ss.PreviewURL)); ok {
			line += " (" + safeURL + ")"
		}
		lines = append(lines, line)
	}
	if len(lines) > 0 {
		heading := strings.Trim(i18n.T(l, "assistant-reports.decision_visual_screenshots_heading"), "*")
		sections = append(sections, heading+"\n"+strings.Join(lines, "\n"))
	}
	if len(ve.Links) > 0 {
		seen := map[string]bool{}
		var linkLines []string
		for _, lk := range ve.Links {
			if len(linkLines) >= visualEvidenceMaxLinks {
				break
			}
			safeURL, ok := botcard.NormalizeVisualURL(strings.TrimSpace(lk.URL))
			if !ok || seen[safeURL] {
				continue
			}
			seen[safeURL] = true
			label := clipWordSafe(oneLine(lk.Label), visualEvidenceLabelMaxRunes)
			if label == "" {
				label = visualevidence.LinkFallbackLabel(safeURL)
			}
			prefix := ""
			if kindLabel := visualevidence.LinkKindLabel(l, lk.Kind); kindLabel != "" {
				prefix = "[" + kindLabel + "] "
			}
			linkLines = append(linkLines, "- "+prefix+label+": "+safeURL)
		}
		if len(linkLines) > 0 {
			sections = append(sections, strings.Trim(i18n.T(l, "assistant-reports.decision_visual_links_heading"), "*")+"\n"+strings.Join(linkLines, "\n"))
		}
	}
	return strings.Join(sections, "\n\n")
}
