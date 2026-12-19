package convpins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// DirectionNotesMost is the character cap on a direction's notes.
	DirectionNotesMost = 4000
	// CodeNotesChanged is the 409 code for stale direction notes saves.
	CodeNotesChanged = "notes_changed"
)

var directionNotesClose = lazyre.New(`(?i)<\s*/\s*direction-notes\s*>`)

// CleanDirectionNotes trims direction notes, preserves lines, drops closing tags, and clips via clipFn.
func CleanDirectionNotes(notes string, clipFn func(string, int) string) string {
	notes = strings.ReplaceAll(notes, "\r\n", "\n")
	notes = directionNotesClose.ReplaceAllString(notes, "")
	return strings.TrimSpace(clipFn(strings.TrimSpace(notes), DirectionNotesMost-1))
}

// SameNotesAt compares two optional note timestamps at millisecond precision.
func SameNotesAt(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Truncate(time.Millisecond).Equal(b.Truncate(time.Millisecond))
}

// NextNotesAt returns the next strictly increasing millisecond timestamp for direction notes.
func NextNotesAt(prev *time.Time, now time.Time) time.Time {
	at := now.UTC().Truncate(time.Millisecond)
	if prev != nil && !at.After(prev.Truncate(time.Millisecond)) {
		at = prev.UTC().Truncate(time.Millisecond).Add(time.Millisecond)
	}
	return at
}

// DirectionLang maps an i18n language to the direction prompt template code.
func DirectionLang(l i18n.Lang) string {
	switch l {
	case i18n.En, i18n.Ja:
		return string(l)
	}
	return ""
}

// LeadIdle reports whether leader session c is idle and safe for a policy update.
func LeadIdle(c proto.Session, known, bgRunning bool) bool {
	if !known {
		return true
	}
	return !c.Starting && c.Status != proto.StatusWorking && c.Status != proto.StatusBlocked &&
		c.PendingInteractions == 0 && (c.Compaction == nil || c.Compaction.State != proto.CompactionRunning) && !bgRunning
}

// DirectionPolicyLabel returns the localized settings diff label for a direction's auto-review policy.
func DirectionPolicyLabel(l i18n.Lang, p assistantwire.AutoReviewPolicy) string {
	switch p {
	case assistantwire.AutoReviewPolicyOff:
		return settings.DiffLabel(l, "direction_review_off")
	case assistantwire.AutoReviewPolicyOnDemand:
		return settings.DiffLabel(l, "direction_review_on_demand")
	case assistantwire.AutoReviewPolicyBeforeLeader:
		return settings.DiffLabel(l, "direction_review_before_leader")
	case assistantwire.AutoReviewPolicyInherit:
		return settings.DiffLabel(l, "direction_review_inherit")
	default:
		return settings.DiffLabel(l, "unspecified")
	}
}

// OfferRoutes registers GET /api/v1/assistant/directions/offers and DELETE /api/v1/assistant/directions/offers/{id}.
func OfferRoutes[Offer any](handle func(string, http.HandlerFunc), list func(context.Context) ([]Offer, bool), take func(context.Context, string) (bool, error)) {
	handle("GET /api/v1/assistant/directions/offers", func(w http.ResponseWriter, r *http.Request) {
		offers, ok := list(r.Context())
		if !ok {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("the direction offers could not be read"))
			return
		}
		apierr.WriteJSON(w, map[string]any{"offers": offers})
	})
	handle("DELETE /api/v1/assistant/directions/offers/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change directions"))
			return
		}
		dropped, err := take(r.Context(), r.PathValue("id"))
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"dropped": dropped})
	})
}

// WriteDirectionNotesError writes HTTP error responses for direction notes/policy writes.
func WriteDirectionNotesError(w http.ResponseWriter, err error, notFound func(error) bool, changed func(error) (string, *time.Time, bool)) {
	if notFound(err) {
		apierr.Write(w, http.StatusNotFound, err)
		return
	}
	if notes, at, ok := changed(err); ok {
		body := apierr.LocalizedBody(http.StatusConflict, CodeNotesChanged, i18n.Err("assistant-direction_notes.changed"), i18n.OfWriter(w))
		body["notes"], body["notes_at"] = notes, at
		apierr.WriteBody(w, http.StatusConflict, body)
		return
	}
	apierr.Write(w, http.StatusServiceUnavailable, err)
}

// DirectionNotesRoutes registers PUT /api/v1/assistant/directions/{id}/auto-review-policy and /notes.
func DirectionNotesRoutes(
	handle func(string, http.HandlerFunc),
	setPolicy func(context.Context, string, assistantwire.AutoReviewPolicy) (assistantwire.AutoReviewPolicy, error),
	setNotes func(context.Context, string, string, bool, *time.Time) (string, *time.Time, error),
	notFound func(error) bool,
	changed func(error) (string, *time.Time, bool),
) {
	writeErr := func(w http.ResponseWriter, err error) { WriteDirectionNotesError(w, err, notFound, changed) }
	handle("PUT /api/v1/assistant/directions/{id}/auto-review-policy", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change directions"))
			return
		}
		req, err := codereview.DecodeDirectionPolicyRequest(r)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		policy, err := setPolicy(r.Context(), r.PathValue("id"), req.AutoReviewPolicy)
		if err != nil {
			writeErr(w, err)
			return
		}
		apierr.WriteJSON(w, assistantwire.DirectionAutoReviewPolicyResponse{AutoReviewPolicy: policy})
	})
	handle("PUT /api/v1/assistant/directions/{id}/notes", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change directions"))
			return
		}
		var in struct {
			Notes   string          `json:"notes"`
			NotesAt json.RawMessage `json:"notes_at"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		var fromAt *time.Time
		hasFrom := len(in.NotesAt) > 0
		if hasFrom {
			if err := json.Unmarshal(in.NotesAt, &fromAt); err != nil {
				apierr.Write(w, http.StatusBadRequest, errors.New("notes_at must be a time (RFC 3339) or null"))
				return
			}
		}
		notes, at, err := setNotes(r.Context(), r.PathValue("id"), in.Notes, hasFrom, fromAt)
		if err != nil {
			writeErr(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"notes": notes, "notes_at": at})
	})
}

// DirectionNameRoute registers PUT /api/v1/assistant/directions/{id}/name.
func DirectionNameRoute(
	handle func(string, http.HandlerFunc),
	setName func(context.Context, string, string) error,
	formatName func(string) string,
	notFound func(error) bool,
) {
	handle("PUT /api/v1/assistant/directions/{id}/name", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change directions"))
			return
		}
		var in struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if err := setName(r.Context(), r.PathValue("id"), in.Name); err != nil {
			if notFound(err) {
				apierr.Write(w, http.StatusNotFound, err)
				return
			}
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"name": formatName(in.Name)})
	})
}

// DirectionOutsideRoutes registers POST /api/v1/assistant/directions and POST /api/v1/assistant/directions/{id}/progress.
func DirectionOutsideRoutes[CreateIn, ProgressIn, Leader any](
	handle func(string, http.HandlerFunc),
	allowWriter func(*http.Request) bool,
	create func(context.Context, CreateIn) (*Leader, error),
	progress func(context.Context, string, ProgressIn) (*Leader, error),
	classify func(error) int,
) {
	writeResult := func(w http.ResponseWriter, view *Leader, err error) {
		if err == nil {
			apierr.WriteJSON(w, map[string]any{"leader": view})
			return
		}
		apierr.Write(w, classify(err), err)
	}
	handle("POST /api/v1/assistant/directions", func(w http.ResponseWriter, r *http.Request) {
		if !allowWriter(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change directions"))
			return
		}
		var in CreateIn
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		view, err := create(r.Context(), in)
		writeResult(w, view, err)
	})
	handle("POST /api/v1/assistant/directions/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		if !allowWriter(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change directions"))
			return
		}
		var in ProgressIn
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		view, err := progress(r.Context(), r.PathValue("id"), in)
		writeResult(w, view, err)
	})
}

// DirectionNodeReply formats a local node CLI reply for outside direction creation or progress writes.
func DirectionNodeReply[Leader any](view *Leader, err error, isInvalid, isFailed func(error) bool) map[string]any {
	if err == nil {
		return map[string]any{"status": "ok", "leader": view}
	}
	status := "unavailable"
	switch {
	case isInvalid(err):
		status = "invalid"
	case isFailed(err):
		status = "failed"
	}
	return map[string]any{"status": status, "error": err.Error()}
}

var (
	titlePrefix = lazyre.New(`^\s*\d{4}\s*\|[^|]*\|\s*`)
	titleRole   = lazyre.New(`^你是「([^」]+)」`) // i18n-ignore
)

// DirectionName resolves a direction's display name from explicit name, project name, or cleaned conversation title.
func DirectionName(explicit, title, projectName string) string {
	if explicit != "" {
		return explicit
	}
	if projectName != "" {
		return projectName
	}
	if t := strings.TrimSpace(titlePrefix.ReplaceAllString(title, "")); t != "" {
		if m := titleRole.FindStringSubmatch(t); m != nil && strings.TrimSpace(m[1]) != "" {
			return strings.TrimSpace(m[1])
		}
		return t
	}
	return title
}

// DirectionFilingRefusal writes a localized HTTP refusal for direction-session filing routes.
func DirectionFilingRefusal(w http.ResponseWriter, r *http.Request, status int, code string, err error) {
	lang := i18n.OfWriter(w)
	if lang == "" {
		lang = i18n.FromRequest(r)
	}
	apierr.WriteBody(w, status, apierr.LocalizedBody(status, code, err, lang))
}

// DirectionTarget parses a direction filing target: string id, "" when omitted, or nil for JSON null.
func DirectionTarget(raw json.RawMessage) (*string, error) {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0:
		return new(string), nil
	case string(raw) == "null":
		return nil, nil
	}
	var id string
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil, err
	}
	return &id, nil
}

// DirectionFileNodeArgs reads direction.file's arguments (#22440): the session's computer (the calling node's when
// machine_id is blank), the session and the target (DirectionTarget). The direction key is required, as a string or
// null; an error says what is wrong with the arguments.
func DirectionFileNodeArgs(params json.RawMessage, machine string) (mid, sid string, target *string, err error) {
	var in struct {
		MachineID string          `json:"machine_id"`
		SessionID string          `json:"session_id"`
		Direction json.RawMessage `json:"direction"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return "", "", nil, errors.New("arguments: " + err.Error())
	}
	if len(bytes.TrimSpace(in.Direction)) == 0 {
		return "", "", nil, errors.New("direction is required (string or null)")
	}
	if target, err = DirectionTarget(in.Direction); err != nil {
		return "", "", nil, errors.New("direction: " + err.Error())
	}
	if mid = strings.TrimSpace(in.MachineID); mid == "" {
		mid = machine
	}
	return mid, in.SessionID, target, nil
}

// DirectionFilingNode answers direction.filing (#33333), the read of one session's filing. Its arguments are the
// session and its computer (the calling node's when machine_id is blank), keyed as writes key them: canonical computer
// id, trimmed session id. filed returns the live entry's direction for that key and whether there is one; project
// names a direction's project ("" when it has none). It writes nothing.
func DirectionFilingNode(params json.RawMessage, machine string, canonical func(string) string, valid func(string) bool,
	filed func(key [2]string) (string, bool, error), project func(direction string) string) assistantwire.DirectionFilingReply {
	var in struct {
		MachineID string `json:"machine_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return assistantwire.DirectionFilingReply{Status: assistantwire.DirectionFileInvalid, Message: "arguments: " + err.Error()}
	}
	mid := strings.TrimSpace(in.MachineID)
	if mid == "" {
		mid = machine
	}
	key := [2]string{canonical(strings.TrimSpace(mid)), strings.TrimSpace(in.SessionID)}
	if key[0] == "" || !valid(key[1]) {
		return assistantwire.DirectionFilingReply{Status: assistantwire.DirectionFileInvalid, Message: "a valid session_id is required"}
	}
	dir, ok, err := filed(key)
	if err != nil {
		return assistantwire.DirectionFilingReply{Status: assistantwire.DirectionFileUnavailable, Message: err.Error()}
	}
	out := assistantwire.DirectionFilingReply{Status: assistantwire.DirectionFileOK}
	if ok {
		out.Direction = &dir
		if dir != "" {
			out.Project = project(dir)
		}
	}
	return out
}

// MatchListedSession finds sid in a computer's session list by exact id or alias.
func MatchListedSession(list []proto.Session, sid string) (row proto.Session, found, deleted bool) {
	for _, c := range list {
		if c.SessionID == sid {
			return c, !c.IsDeleted(), c.IsDeleted()
		}
	}
	for _, c := range list {
		if proto.SessionNamesID(c, sid) {
			return c, !c.IsDeleted(), c.IsDeleted()
		}
	}
	return proto.Session{}, false, false
}

// DirectionSessionIDsOf returns sid together with any canonical session id and aliases from row.
func DirectionSessionIDsOf(sid string, listed bool, row proto.Session) []string {
	ids := []string{sid}
	if !listed {
		return ids
	}
	if row.SessionID != "" && !slices.Contains(ids, row.SessionID) {
		ids = append(ids, row.SessionID)
	}
	for _, alias := range row.Aliases() {
		if alias != "" && !slices.Contains(ids, alias) {
			ids = append(ids, alias)
		}
	}
	return ids
}

type directionSessionInfoPayload struct {
	SessionID       string `json:"session_id"`
	Cwd             string `json:"cwd"`
	Agent           string `json:"agent"`
	Model           string `json:"model"`
	Launcher        string `json:"launcher"`
	Title           string `json:"title"`
	Space           string `json:"space"`
	Assistant       bool   `json:"assistant"`
	Archived        bool   `json:"archived"`
	TaskID          string `json:"task_id"`
	ParentSessionID string `json:"parent_session_id"`
	Status          string `json:"status"`
	State           string `json:"state"`
}

// ParseDirectionSessionInfo converts a node session.info JSON response into a proto.Session and optional task ID.
func ParseDirectionSessionInfo(machine, sid string, raw json.RawMessage) (proto.Session, string, bool) {
	var info directionSessionInfoPayload
	if err := json.Unmarshal(raw, &info); err != nil {
		return proto.Session{}, "", false
	}
	resolvedID := strings.TrimSpace(info.SessionID)
	if resolvedID == "" {
		return proto.Session{}, "", false
	}
	cwd := strings.TrimSpace(info.Cwd)
	title := strings.TrimSpace(info.Title)
	if title == "" && cwd != "" {
		if base := filepath.Base(cwd); base != "" && base != "." && base != string(filepath.Separator) {
			title = base
		}
	}
	isAssistant := info.Assistant || (cwd != "" && (identity.IsAssistantDir(cwd) || identity.InSpace(cwd)))
	row := proto.Session{
		MachineID:       machine,
		SessionID:       resolvedID,
		Cwd:             cwd,
		Agent:           strings.TrimSpace(info.Agent),
		Model:           strings.TrimSpace(info.Model),
		Launcher:        strings.TrimSpace(info.Launcher),
		Title:           title,
		Space:           strings.TrimSpace(info.Space),
		Assistant:       isAssistant,
		Archived:        info.Archived,
		ParentSessionID: strings.TrimSpace(info.ParentSessionID),
		Status:          strings.TrimSpace(info.Status),
		State:           strings.TrimSpace(info.State),
	}
	if resolvedID != sid {
		row.SetAliases([]string{sid})
	}
	return row, strings.TrimSpace(info.TaskID), true
}

// DirectionFileNodeReply formats the outcome of a local direction.file node RPC.
func DirectionFileNodeReply(
	direction, previous *string, changed bool,
	hasRefusal bool, refusalStatus int, refusalCode string, refusalErr, refusalCall, err error,
	isInvalid func(error) bool,
) map[string]any {
	switch {
	case hasRefusal && refusalCall != nil:
		return map[string]any{"status": "unavailable", "error": refusalCall.Error()}
	case hasRefusal:
		status := "failed"
		if refusalStatus == http.StatusBadRequest {
			status = "invalid"
		} else if refusalStatus >= 500 {
			status = "unavailable"
		}
		reply := map[string]any{"status": status, "error": i18n.Localize(refusalErr, i18n.En)}
		if refusalCode != "" {
			reply["code"] = refusalCode
		}
		return reply
	case err != nil:
		status := "unavailable"
		if isInvalid(err) {
			status = "invalid"
		}
		return map[string]any{"status": status, "error": err.Error()}
	default:
		return map[string]any{"status": "ok", "direction": direction, "previous": previous, "changed": changed}
	}
}

// DirectionNewerEntry reports whether filing entry (aKey, aAt) supersedes (bKey, bAt) for canonical key.
func DirectionNewerEntry(aKey string, aAt time.Time, bKey string, bAt time.Time, canonical string) bool {
	if c := aAt.Compare(bAt); c != 0 {
		return c > 0
	}
	if (aKey == canonical) != (bKey == canonical) {
		return aKey == canonical
	}
	return aKey < bKey
}

// DirectionRecordsCopy returns a shallow value copy of non-nil pointer map entries.
func DirectionRecordsCopy[V any](m map[string]*V) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

// DirectionFilingKeys returns every map key in records whose JSON [machine, session] tuple matches k under canonical.
func DirectionFilingKeys[V any](records map[string]V, k [2]string, canonical func(string) string) []string {
	var keys []string
	for key := range records {
		var tuple [2]string
		if json.Unmarshal([]byte(key), &tuple) == nil && tuple[1] == k[1] && canonical(tuple[0]) == k[0] {
			keys = append(keys, key)
		}
	}
	return keys
}

// DirectionSlicePage paginates all starting after cursor before (when non-empty) up to limit items.
func DirectionSlicePage[T any](all []T, before string, limit int, idOf func(T) string) ([]T, bool, bool) {
	start := 0
	if before != "" {
		start = slices.IndexFunc(all, func(item T) bool { return idOf(item) == before }) + 1
		if start == 0 {
			return nil, false, false
		}
	}
	end := min(len(all), start+limit)
	return append([]T{}, all[start:end]...), end < len(all), true
}

// DirectionFollowsTask reports whether session key k or any ancestor (up to maxDepth) is in followers.
func DirectionFollowsTask(followers map[[2]string]bool, k [2]string, maxDepth int, parentOf func(string) string) bool {
	for range maxDepth {
		if followers[k] {
			return true
		}
		parent := parentOf(k[1])
		if parent == "" || parent == k[1] {
			return false
		}
		k[1] = parent
	}
	return false
}

// DirectionKeyOrder orders two [machine, session] tuples lexicographically.
func DirectionKeyOrder(a, b [2]string) int {
	if a[0] != b[0] {
		if a[0] < b[0] {
			return -1
		}
		return 1
	}
	if a[1] < b[1] {
		return -1
	}
	if a[1] > b[1] {
		return 1
	}
	return 0
}

// DirectionFilterTreeSessions drops sessions already nested under a task or not actively working/needing user.
func DirectionFilterTreeSessions[S any](groups map[string][]S, onTask map[[2]string]bool, keyOf func(S) [2]string, active func(S) bool) {
	for dir, sessions := range groups {
		groups[dir] = slices.DeleteFunc(sessions, func(s S) bool {
			return onTask[keyOf(s)] || !active(s)
		})
	}
}

// ToolDirectionName runs the direction_name assistant tool handler.
func ToolDirectionName(
	ctx context.Context, self string, args json.RawMessage,
	isMain func(context.Context, string) bool,
	setName func(context.Context, string, string) error,
	formatName func(string) string,
) (string, error) {
	var a struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", errors.New("arguments: " + err.Error())
	}
	if !isMain(ctx, self) {
		return "", errors.New("only the main conversation names directions")
	}
	if err := setName(ctx, strings.TrimSpace(a.ID), a.Name); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Name) == "" {
		return "Direction " + a.ID + " has no name of its own now: it shows its project's name, else its title.", nil
	}
	return "Direction " + a.ID + " is called “" + formatName(a.Name) + "” now (the app and the work-log extension show it).", nil
}

// ToolLeaderProgress runs the leader_progress assistant tool handler.
func ToolLeaderProgress[In, Prog any](
	ctx context.Context, self string, args json.RawMessage,
	isLeader func(context.Context, string) bool,
	normalize func(In, time.Time) (Prog, error),
	report func(context.Context, string, Prog) (bool, error),
) (string, error) {
	var a In
	if err := json.Unmarshal(args, &a); err != nil {
		return "", errors.New("arguments: " + err.Error())
	}
	if !isLeader(ctx, self) {
		return "", errors.New("only an active supervisor reports progress")
	}
	p, err := normalize(a, time.Now().UTC())
	if err != nil {
		return "", err
	}
	told, err := report(ctx, self, p)
	if err != nil {
		return "", err
	}
	if !told {
		return "Kept as the supervisor's latest progress (this hub tells no extensions).", nil
	}
	return "Reported as the supervisor's latest progress: an extension that keeps the work log (if one is installed) shows it.", nil
}

// DirectionSortSessions sorts each direction's session slice by (machine, session).
func DirectionSortSessions[S any](groups map[string][]S, keyOf func(S) [2]string) {
	for dir := range groups {
		slices.SortFunc(groups[dir], func(a, b S) int { return DirectionKeyOrder(keyOf(a), keyOf(b)) })
	}
}

// ServeDirectionFiling handles PUT /api/v1/assistant/sessions/{mid}/{sid}/direction request decoding and dispatch.
func ServeDirectionFiling[Out any](
	w http.ResponseWriter, r *http.Request,
	allowWriter func(*http.Request) bool,
	roleErr error,
	decode func(http.ResponseWriter, *http.Request, any, int64) error,
	run func(context.Context, string, string, *string, bool) (Out, bool, int, string, error, error, error),
	answer func(http.ResponseWriter, *http.Request, Out, error),
) {
	if !allowWriter(r) {
		DirectionFilingRefusal(w, r, http.StatusForbidden, "full_access_required", roleErr)
		return
	}
	var in struct {
		Direction json.RawMessage `json:"direction"`
	}
	if err := decode(w, r, &in, 1<<16); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	target, err := DirectionTarget(in.Direction)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	out, refused, status, code, refErr, refCall, err := run(
		r.Context(), r.PathValue("mid"), r.PathValue("sid"), target,
		r.Header.Get(assistantwire.RoleHeader) == "extension",
	)
	switch {
	case refused && refCall != nil:
		apierr.Call(w, refCall)
	case refused:
		DirectionFilingRefusal(w, r, status, code, refErr)
	default:
		answer(w, r, out, err)
	}
}
