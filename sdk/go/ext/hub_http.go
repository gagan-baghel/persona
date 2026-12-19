package ext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

// Typed HTTP client for the hub routes opened to extension tokens by permissions.hub scopes
// (docs/extensions/extensions.md "Hub API: scopes"): decisions.raise, notify, todos.read / todos.write
// (including external-run and outcome decisions), and leaders.read / leaders.write.
//
// This client grants no authority on its own: the hub validates the Bearer token and its granted scopes on every
// request. Calls forward verbatim once without automatic retries; keep any idempotency ref when a mutation's outcome
// is unknown.

const (
	hubHTTPDefaultTimeout = 30 * time.Second
	hubHTTPMaxErrorBody   = 1 << 20  // 1 MiB
	hubHTTPMaxSuccessBody = 32 << 20 // 32 MiB
)

// HubHTTPClient calls scoped endpoints on the hub's HTTP API using an extension Bearer token.
type HubHTTPClient struct {
	baseURL string
	token   string
	client  *http.Client
}

// HubHTTPOption configures a HubHTTPClient.
type HubHTTPOption func(*HubHTTPClient)

// WithHTTPClient replaces the underlying *http.Client used by HubHTTPClient. A nil client is ignored.
func WithHTTPClient(client *http.Client) HubHTTPOption {
	return func(c *HubHTTPClient) {
		if client != nil {
			c.client = client
		}
	}
}

// NewHubHTTPClient returns a typed HubHTTPClient for baseURL and a Bearer token.
// baseURL must be an http or https URL with a host; trailing slashes are trimmed.
func NewHubHTTPClient(baseURL, token string, opts ...HubHTTPOption) (*HubHTTPClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, errors.New("ext: hub base URL is required")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("ext: invalid hub base URL %q", baseURL)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("ext: hub token is required")
	}
	c := &HubHTTPClient{
		baseURL: baseURL,
		token:   token,
		client:  &http.Client{Timeout: hubHTTPDefaultTimeout},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

// NewHubHTTPClientFromEnv constructs a HubHTTPClient from PERSONA_HUB_URL and PERSONA_HUB_TOKEN
// (and their legacy aliases read by Env).
func NewHubHTTPClientFromEnv(opts ...HubHTTPOption) (*HubHTTPClient, error) {
	env := Env()
	return NewHubHTTPClient(env.HubURL, env.HubToken, opts...)
}

// HubHTTPClient constructs a HubHTTPClient from the hub credentials delivered in initialize,
// falling back to the process environment when initialize did not include them.
func (i *Init) HubHTTPClient(opts ...HubHTTPOption) (*HubHTTPClient, error) {
	var baseURL, token string
	if i != nil {
		baseURL = i.Hub.URL
		token = i.Hub.Token
	}
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(token) == "" {
		env := Env()
		if strings.TrimSpace(baseURL) == "" {
			baseURL = env.HubURL
		}
		if strings.TrimSpace(token) == "" {
			token = env.HubToken
		}
	}
	return NewHubHTTPClient(baseURL, token, opts...)
}

// HTTPClient constructs a HubHTTPClient from the process environment (PERSONA_HUB_URL / PERSONA_HUB_TOKEN).
func (h *Hub) HTTPClient(opts ...HubHTTPOption) (*HubHTTPClient, error) {
	return NewHubHTTPClientFromEnv(opts...)
}

// HubHTTPError is a non-2xx response returned by the hub's HTTP API.
// It preserves the HTTP status code, parsed JSON error code and message (when present), headers, and raw body.
type HubHTTPError struct {
	StatusCode int
	Method     string
	Path       string
	Code       string
	Message    string
	Body       []byte
	Header     http.Header
}

func (e *HubHTTPError) Error() string {
	switch {
	case e.Code != "" && e.Message != "":
		return fmt.Sprintf("ext: hub HTTP %s %s: %d %s: %s", e.Method, e.Path, e.StatusCode, e.Code, e.Message)
	case e.Message != "":
		return fmt.Sprintf("ext: hub HTTP %s %s: %d: %s", e.Method, e.Path, e.StatusCode, e.Message)
	case e.Code != "":
		return fmt.Sprintf("ext: hub HTTP %s %s: %d %s", e.Method, e.Path, e.StatusCode, e.Code)
	default:
		return fmt.Sprintf("ext: hub HTTP %s %s: %d %s", e.Method, e.Path, e.StatusCode, http.StatusText(e.StatusCode))
	}
}

func escapePathID(kind, id string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("ext: %s id is required", kind)
	}
	if id == "." || id == ".." {
		return "", fmt.Errorf("ext: invalid %s id %q", kind, id)
	}
	return url.PathEscape(id), nil
}

// HubHeaders declares this SDK's HTTP and WebSocket protocol. A local extension
// may receive an ordinary Hub credential instead of a scoped extension token.
func HubHeaders(token string) http.Header {
	return http.Header{
		"Authorization":              {"Bearer " + token},
		"X-Persona-Client":           {"go-sdk/1"},
		"X-Persona-Client-Protocol":  {"2"},
		"X-Persona-Min-Hub-Protocol": {"1"},
	}
}

func (c *HubHTTPClient) doJSON(ctx context.Context, method, path string, query url.Values, reqBody, out any) error {
	_, err := c.doJSONHeaders(ctx, method, path, query, reqBody, out)
	return err
}

// doJSONHeaders is doJSON plus the successful response headers, needed when a
// protocol marker travels in a header rather than the envelope body.
func (c *HubHTTPClient) doJSONHeaders(ctx context.Context, method, path string, query url.Values, reqBody, out any) (http.Header, error) {
	if c == nil {
		return nil, errors.New("ext: nil hub HTTP client")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header = HubHeaders(c.token)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, hubHTTPMaxErrorBody))
		httpErr := &HubHTTPError{
			StatusCode: resp.StatusCode,
			Method:     method,
			Path:       path,
			Body:       errBody,
			Header:     resp.Header.Clone(),
		}
		var parsed struct {
			Code    string `json:"code"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(errBody, &parsed) == nil {
			httpErr.Code = parsed.Code
			httpErr.Message = parsed.Error
			if httpErr.Message == "" {
				httpErr.Message = parsed.Message
			}
		}
		return nil, httpErr
	}
	headers := resp.Header.Clone()
	if out == nil {
		return headers, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, hubHTTPMaxSuccessBody+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > hubHTTPMaxSuccessBody {
		return nil, fmt.Errorf("ext: hub HTTP %s %s response exceeds %d bytes", method, path, hubHTTPMaxSuccessBody)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("ext: hub HTTP %s %s returned empty body", method, path)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("ext: decode hub HTTP %s %s response: %w", method, path, err)
	}
	return headers, nil
}

// --- Decisions (scope: decisions.raise) ---

// OutsideDecisionState is the lifecycle state of an outside decision.
type OutsideDecisionState string

const (
	OutsideDecisionPending   OutsideDecisionState = "pending"
	OutsideDecisionAnswered  OutsideDecisionState = "answered"
	OutsideDecisionWithdrawn OutsideDecisionState = "withdrawn"
)

// Valid reports whether s is a known outside decision state.
func (s OutsideDecisionState) Valid() bool {
	switch s {
	case OutsideDecisionPending, OutsideDecisionAnswered, OutsideDecisionWithdrawn:
		return true
	default:
		return false
	}
}

// OutsideDecisionSourceKind is the authenticated kind of caller that raised a decision.
type OutsideDecisionSourceKind string

const (
	OutsideDecisionSourceApp       OutsideDecisionSourceKind = "app"
	OutsideDecisionSourceExtension OutsideDecisionSourceKind = "extension"
	OutsideDecisionSourceScript    OutsideDecisionSourceKind = "script"
)

// Valid reports whether k is a known outside decision source kind.
func (k OutsideDecisionSourceKind) Valid() bool {
	switch k {
	case OutsideDecisionSourceApp, OutsideDecisionSourceExtension, OutsideDecisionSourceScript:
		return true
	default:
		return false
	}
}

// Outside decision answer provenance values.
const (
	OutsideAnswerOwner   = "owner"
	OutsideAnswerDefault = "default"
)

// OutsideDecisionOption is one choice on an outside decision and what choosing it leads to.
type OutsideDecisionOption struct {
	ID      string `json:"id,omitempty"`
	Label   string `json:"label"`
	LeadsTo string `json:"leads_to"`
}

// RaiseDecisionRequest is the body of POST /api/v1/decisions (scope: decisions.raise).
// Reversible is required by the hub. AllowDefault defaults to true on the server when nil; set it to false to disable
// automatic deadline defaults. Ref makes a lost create response safe to replay idempotently.
type RaiseDecisionRequest struct {
	TodoID        string                  `json:"todo_id,omitempty"`
	Ref           string                  `json:"ref,omitempty"`
	Title         string                  `json:"title"`
	Background    string                  `json:"background"`
	WhyOwner      string                  `json:"why_owner"`
	Options       []OutsideDecisionOption `json:"options"`
	Recommend     string                  `json:"recommend"`
	CostOfWaiting string                  `json:"cost_of_waiting"`
	Reversible    *bool                   `json:"reversible"`
	AllowDefault  *bool                   `json:"allow_default,omitempty"`
}

// OutsideDecisionSource identifies the authenticated caller recorded on an outside decision.
type OutsideDecisionSource struct {
	Kind OutsideDecisionSourceKind `json:"kind"`
	Name string                    `json:"name"`
}

// OutsideDecisionAnswer is the owner's (or permitted deadline default's) answer to an outside decision.
type OutsideDecisionAnswer struct {
	Option     string    `json:"option,omitempty"`
	OptionID   string    `json:"option_id,omitempty"`
	Response   string    `json:"response,omitempty"`
	Text       string    `json:"text,omitempty"`
	AnsweredBy string    `json:"answered_by"`
	AnsweredAt time.Time `json:"answered_at"`
}

// OutsideDecision is the durable polling view of a decision raised via POST /api/v1/decisions.
type OutsideDecision struct {
	ID            string                  `json:"id"`
	TodoID        string                  `json:"todo_id,omitempty"`
	AskTodoID     string                  `json:"ask_todo_id"`
	State         OutsideDecisionState    `json:"state"`
	Source        OutsideDecisionSource   `json:"source"`
	Title         string                  `json:"title"`
	Background    string                  `json:"background"`
	WhyOwner      string                  `json:"why_owner"`
	Options       []OutsideDecisionOption `json:"options"`
	Recommend     string                  `json:"recommend"`
	CostOfWaiting string                  `json:"cost_of_waiting"`
	Reversible    bool                    `json:"reversible"`
	Default       string                  `json:"default"`
	Deadline      *time.Time              `json:"deadline,omitempty"`
	CreatedAt     time.Time               `json:"created_at"`
	WithdrawnAt   *time.Time              `json:"withdrawn_at,omitempty"`
	Answer        *OutsideDecisionAnswer  `json:"answer,omitempty"`
}

// RaiseDecisionResult is the response of POST /api/v1/decisions.
// Inserted is false when replaying an existing Ref with the same payload.
type RaiseDecisionResult struct {
	Decision OutsideDecision `json:"decision"`
	Inserted bool            `json:"inserted"`
}

type outsideDecisionEnvelope struct {
	Decision *OutsideDecision `json:"decision"`
	Inserted bool             `json:"inserted"`
}

// RaiseDecision raises a pending owner decision via POST /api/v1/decisions (scope: decisions.raise).
func (c *HubHTTPClient) RaiseDecision(ctx context.Context, req RaiseDecisionRequest) (RaiseDecisionResult, error) {
	var env outsideDecisionEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/decisions", nil, req, &env); err != nil {
		return RaiseDecisionResult{}, err
	}
	if env.Decision == nil {
		return RaiseDecisionResult{}, errors.New("ext: hub response missing decision")
	}
	return RaiseDecisionResult{Decision: *env.Decision, Inserted: env.Inserted}, nil
}

// GetDecision polls an outside decision owned by this caller via GET /api/v1/decisions/{id} (scope: decisions.raise).
func (c *HubHTTPClient) GetDecision(ctx context.Context, id string) (OutsideDecision, error) {
	escaped, err := escapePathID("decision", id)
	if err != nil {
		return OutsideDecision{}, err
	}
	var env outsideDecisionEnvelope
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/decisions/"+escaped, nil, nil, &env); err != nil {
		return OutsideDecision{}, err
	}
	if env.Decision == nil {
		return OutsideDecision{}, errors.New("ext: hub response missing decision")
	}
	return *env.Decision, nil
}

// WithdrawDecision withdraws an unanswered outside decision via POST /api/v1/decisions/{id}/withdraw
// (scope: decisions.raise). Repeating a withdrawal is idempotent on the hub.
func (c *HubHTTPClient) WithdrawDecision(ctx context.Context, id string) (OutsideDecision, error) {
	escaped, err := escapePathID("decision", id)
	if err != nil {
		return OutsideDecision{}, err
	}
	var env outsideDecisionEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/decisions/"+escaped+"/withdraw", nil, nil, &env); err != nil {
		return OutsideDecision{}, err
	}
	if env.Decision == nil {
		return OutsideDecision{}, errors.New("ext: hub response missing decision")
	}
	return *env.Decision, nil
}

// --- Notifications (scope: notify) ---

// APNs interruption levels accepted by POST /api/v1/notify.
const (
	NotifyLevelActive        = "active"
	NotifyLevelTimeSensitive = "time-sensitive"
)

// Push grading urgency levels accepted by POST /api/v1/notify.
const (
	PushLevelP0 = "P0"
	PushLevelP1 = "P1"
	PushLevelP2 = "P2"
)

// NotifyRequest is the body of POST /api/v1/notify (scope: notify).
type NotifyRequest struct {
	OccurrenceKey wire.NotifyOccurrenceKey `json:"occurrence_key,omitempty"`
	Destination   *wire.NotifyDestination  `json:"destination,omitempty"`
	Title         string                   `json:"title,omitempty"`
	Body          string                   `json:"body,omitempty"`
	MachineID     string                   `json:"machine_id,omitempty"`
	SessionID     string                   `json:"session_id,omitempty"`
	Level         string                   `json:"level,omitempty"`
	ID            string                   `json:"id,omitempty"`
	Silent        bool                     `json:"silent,omitempty"`
	PushLevel     string                   `json:"push_level,omitempty"`
	// Category is one of the manifest's notification_categories ids for this alert (#13402). Check
	// Init.On("notification_categories", category) first and skip a category the owner switched off; a hub without
	// the extension_notify_categories feature ignores the field and delivers the alert uncategorized.
	Category string              `json:"category,omitempty"`
	UI       string              `json:"ui,omitempty"`
	State    string              `json:"state,omitempty"`
	Actions  []wire.NotifyAction `json:"actions,omitempty"`
}

// NotifyResult is the response of POST /api/v1/notify.
type NotifyResult = wire.NotifyResult

// SendNotify sends an alert notification to the owner's devices via POST /api/v1/notify (scope: notify).
func (c *HubHTTPClient) SendNotify(ctx context.Context, req NotifyRequest) (NotifyResult, error) {
	var res NotifyResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/notify", nil, req, &res); err != nil {
		return NotifyResult{}, err
	}
	return res, nil
}

func (h *Hub) RuntimeInfo(ctx context.Context) (wire.HubInfo, error) {
	return callHub[wire.HubInfo](ctx, h, "hub.context", struct{}{})
}

func (c *HubHTTPClient) SendOccurrence(ctx context.Context, hub *Hub, req NotifyRequest) error {
	info, err := hub.RuntimeInfo(ctx)
	if err != nil {
		return err
	}
	switch {
	case slices.Contains(info.Capabilities, "notify_occurrences"):
		_, err := c.SendNotify(ctx, req)
		return err
	case slices.Contains(info.Capabilities, "notify_compat"):
		return hub.Call(ctx, "notify.compat", req, nil)
	default:
		return errors.New("notification occurrences unavailable")
	}
}

// --- To-dos (scopes: todos.read, todos.write) ---

// TodoSpace is a workspace linked to a to-do.
type TodoSpace struct {
	MachineID string    `json:"machine_id"`
	Space     string    `json:"space"`
	LinkedAt  time.Time `json:"linked_at"`
}

// TodoAgent is an agent session linked to a to-do.
type TodoAgent struct {
	MachineID   string     `json:"machine_id"`
	SessionID   string     `json:"session_id"`
	LinkedAt    time.Time  `json:"linked_at"`
	ReleasedAt  *time.Time `json:"released_at,omitempty"`
	Title       string     `json:"title"`
	Cwd         string     `json:"cwd"`
	Agent       string     `json:"agent"`
	StartError  string     `json:"start_error,omitempty"`
	Source      string     `json:"source"`
	Via         string     `json:"via,omitempty"`
	DismissedAt *time.Time `json:"dismissed_at,omitempty"`
}

// Todo is a to-do item returned by the hub's /api/v1/todos endpoints.
type Todo struct {
	ID                     string                     `json:"id"`
	Title                  string                     `json:"title"`
	Notes                  string                     `json:"notes"`
	DoneAt                 *time.Time                 `json:"done_at"`
	CreatedAt              time.Time                  `json:"created_at"`
	UpdatedAt              time.Time                  `json:"updated_at"`
	Origin                 string                     `json:"origin,omitempty"`
	PlanID                 string                     `json:"plan_id,omitempty"`
	StartError             string                     `json:"start_error,omitempty"`
	DoneBy                 string                     `json:"done_by,omitempty"`
	DoneReason             string                     `json:"done_reason,omitempty"`
	ReopenedAt             *time.Time                 `json:"reopened_at,omitempty"`
	CancelledAt            *time.Time                 `json:"cancelled_at,omitempty"`
	CancelledReason        string                     `json:"cancelled_reason,omitempty"`
	Spaces                 []TodoSpace                `json:"spaces,omitempty"`
	Agents                 []TodoAgent                `json:"agents,omitempty"`
	Quiet                  bool                       `json:"quiet,omitempty"`
	Stage                  string                     `json:"stage,omitempty"`
	PRURL                  string                     `json:"pr_url,omitempty"`
	StageKind              string                     `json:"stage_kind,omitempty"`
	StageDone              bool                       `json:"stage_done,omitempty"`
	Thread                 *wire.TodoEventThread      `json:"thread,omitempty"`
	Responsible            *wire.TodoEventResponsible `json:"responsible,omitempty"`
	Audience               string                     `json:"audience,omitempty"`
	DirectionID            string                     `json:"direction_id,omitempty"`
	SplitFrom              string                     `json:"split_from,omitempty"`
	MergedInto             string                     `json:"merged_into,omitempty"`
	ItemType               string                     `json:"item_type,omitempty"`
	DueAt                  *time.Time                 `json:"due_at,omitempty"`
	DueDate                string                     `json:"due_date,omitempty"`
	RemindAt               *time.Time                 `json:"remind_at,omitempty"`
	RemindedAt             *time.Time                 `json:"reminded_at,omitempty"`
	Priority               string                     `json:"priority,omitempty"`
	Project                string                     `json:"project,omitempty"`
	Kind                   string                     `json:"kind,omitempty"`
	SeenAt                 *time.Time                 `json:"seen_at,omitempty"`
	RestoredAt             *time.Time                 `json:"restored_at,omitempty"`
	SomedayUntil           *time.Time                 `json:"someday_until,omitempty"`
	InboxItem              string                     `json:"inbox_item,omitempty"`
	PartOf                 string                     `json:"part_of,omitempty"`
	After                  []string                   `json:"after,omitempty"`
	RequireAcceptedAfter   bool                       `json:"require_accepted_after,omitempty"`
	ExternalRun            *wire.TodoEventExternalRun `json:"external_run,omitempty"`
	PrerequisiteBlockers   []string                   `json:"prerequisite_blockers,omitempty"`
	ParentTitle            string                     `json:"parent_title,omitempty"`
	EffectiveDirectionID   string                     `json:"effective_direction_id,omitempty"`
	EffectiveDirectionName string                     `json:"effective_direction_name,omitempty"`
	// Ask is the raw waiting-question object when the to-do blocks on the
	// owner's decision; absent or null for ordinary to-dos.
	Ask json.RawMessage `json:"ask,omitempty"`
}

// ListTodosOptions configures optional pagination or closed-row bounding for GET /api/v1/todos.
// Leave all fields zero to fetch the complete list. Setting Limit or Cursor requests paged mode.
type ListTodosOptions struct {
	Limit       int
	Cursor      string
	ClosedLimit int
}

// TodoListResult is the response of GET /api/v1/todos (complete, closed-bounded, or paged).
type TodoListResult struct {
	Todos            []Todo              `json:"todos"`
	Counts           wire.TodoListCounts `json:"counts"`
	Partial          bool                `json:"partial,omitempty"`
	NextCursor       string              `json:"next_cursor,omitempty"`
	HasMore          bool                `json:"has_more,omitempty"`
	Oversized        bool                `json:"oversized,omitempty"`
	ClosedNextCursor string              `json:"closed_next_cursor,omitempty"`
	ClosedHasMore    bool                `json:"closed_has_more,omitempty"`
}

// TodoDetail is the response of GET /api/v1/todos/{id}.
// Rounds, Recap and Results stay raw JSON so callers do not depend on internal timeline schemas.
type TodoDetail struct {
	Todo        Todo            `json:"todo"`
	Rounds      json.RawMessage `json:"rounds,omitempty"`
	RoundsTotal *int            `json:"rounds_total,omitempty"`
	Recap       json.RawMessage `json:"recap,omitempty"`
	Results     json.RawMessage `json:"results,omitempty"`
}

// CreateTodoRequest is the body of POST /api/v1/todos (scope: todos.write).
type CreateTodoRequest struct {
	Title       string                     `json:"title"`
	Notes       string                     `json:"notes,omitempty"`
	Project     *string                    `json:"project,omitempty"`
	Kind        string                     `json:"kind,omitempty"`
	DueAt       *time.Time                 `json:"due_at,omitempty"`
	DueDate     string                     `json:"due_date,omitempty"`
	RemindAt    *time.Time                 `json:"remind_at,omitempty"`
	Priority    string                     `json:"priority,omitempty"`
	Audience    string                     `json:"audience,omitempty"`
	DirectionID string                     `json:"direction_id,omitempty"`
	ItemType    string                     `json:"item_type,omitempty"`
	Responsible *wire.TodoEventResponsible `json:"responsible,omitempty"`
}

// UpdateTodoRequest is the body of PATCH /api/v1/todos/{id} (scope: todos.write).
// Nil pointer fields are left unchanged on the server. Set a string pointer to "" (or After to an empty slice) to
// clear that field; set ClearResponsible to true to send `"responsible": null`.
type UpdateTodoRequest struct {
	Title            *string                    `json:"title,omitempty"`
	Notes            *string                    `json:"notes,omitempty"`
	Done             *bool                      `json:"done,omitempty"`
	Project          *string                    `json:"project,omitempty"`
	PartOf           *string                    `json:"part_of,omitempty"`
	After            *[]string                  `json:"after,omitempty"`
	DueAt            *string                    `json:"due_at,omitempty"`
	DueDate          *string                    `json:"due_date,omitempty"`
	RemindAt         *string                    `json:"remind_at,omitempty"`
	Priority         *string                    `json:"priority,omitempty"`
	Audience         *string                    `json:"audience,omitempty"`
	DirectionID      *string                    `json:"direction_id,omitempty"`
	ItemType         *string                    `json:"item_type,omitempty"`
	Responsible      *wire.TodoEventResponsible `json:"responsible,omitempty"`
	ClearResponsible bool                       `json:"-"`
}

// MarshalJSON serializes UpdateTodoRequest, emitting `"responsible": null` when ClearResponsible is true.
func (r UpdateTodoRequest) MarshalJSON() ([]byte, error) {
	if r.ClearResponsible && r.Responsible != nil {
		return nil, errors.New("ext: UpdateTodoRequest cannot both set Responsible and ClearResponsible")
	}
	type plain UpdateTodoRequest
	if !r.ClearResponsible {
		return json.Marshal(plain(r))
	}
	return json.Marshal(struct {
		plain
		Responsible json.RawMessage `json:"responsible"`
	}{
		plain:       plain(r),
		Responsible: json.RawMessage("null"),
	})
}

// TodoOutcomeRequest records an outcome decision on a to-do via POST /api/v1/todos/{id}/decisions (scope: todos.write).
// Extensions may only write outcomes (never manual user decisions or superseding decisions); RecordTodoOutcome sends
// source "outcome". Ref makes replays with the same ref and question idempotent (returning Inserted: false).
type TodoOutcomeRequest struct {
	Question string `json:"question"`
	Choice   string `json:"choice"`
	Reason   string `json:"reason,omitempty"`
	Ref      string `json:"ref,omitempty"`
}

// TodoDecision is a stored decision row on a to-do.
type TodoDecision struct {
	ID            string    `json:"id"`
	TodoID        string    `json:"todo_id"`
	Question      string    `json:"question"`
	Choice        string    `json:"choice"`
	Reason        string    `json:"reason"`
	Source        string    `json:"source"`
	SourceMachine string    `json:"source_machine"`
	SourceSession string    `json:"source_session"`
	SourceMessage string    `json:"source_message"`
	SupersedesID  string    `json:"supersedes_id"`
	SupersededBy  string    `json:"superseded_by"`
	CreatedAt     time.Time `json:"created_at"`
}

// TodoOutcomeResult is the response of POST /api/v1/todos/{id}/decisions.
type TodoOutcomeResult struct {
	Decision TodoDecision `json:"decision"`
	Inserted bool         `json:"inserted"`
}

// TodoExternalRunResult is the response of PUT and DELETE /api/v1/todos/{id}/external-run.
type TodoExternalRunResult struct {
	Todo    Todo `json:"todo"`
	Changed bool `json:"changed"`
}

type todoEnvelope struct {
	Todo *Todo `json:"todo"`
}

type todoExternalRunEnvelope struct {
	Todo    *Todo `json:"todo"`
	Changed bool  `json:"changed"`
}

// ListTodos lists to-dos visible to this extension via GET /api/v1/todos (scope: todos.read).
func (c *HubHTTPClient) ListTodos(ctx context.Context, opts ListTodosOptions) (TodoListResult, error) {
	if opts.Limit < 0 {
		return TodoListResult{}, errors.New("ext: limit must be non-negative")
	}
	if opts.ClosedLimit < 0 {
		return TodoListResult{}, errors.New("ext: closed_limit must be non-negative")
	}
	var q url.Values
	if opts.Limit > 0 || opts.Cursor != "" || opts.ClosedLimit > 0 {
		q = url.Values{}
		if opts.Limit > 0 {
			q.Set("limit", strconv.Itoa(opts.Limit))
		}
		if opts.Cursor != "" {
			q.Set("cursor", opts.Cursor)
		}
		if opts.ClosedLimit > 0 {
			q.Set("closed_limit", strconv.Itoa(opts.ClosedLimit))
		}
	}
	var res TodoListResult
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/todos", q, nil, &res); err != nil {
		return TodoListResult{}, err
	}
	return res, nil
}

// GetTodo fetches one to-do and its optional detail metadata via GET /api/v1/todos/{id} (scope: todos.read).
func (c *HubHTTPClient) GetTodo(ctx context.Context, id string) (TodoDetail, error) {
	escaped, err := escapePathID("todo", id)
	if err != nil {
		return TodoDetail{}, err
	}
	var raw struct {
		Todo        *Todo           `json:"todo"`
		Rounds      json.RawMessage `json:"rounds,omitempty"`
		RoundsTotal *int            `json:"rounds_total,omitempty"`
		Recap       json.RawMessage `json:"recap,omitempty"`
		Results     json.RawMessage `json:"results,omitempty"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/todos/"+escaped, nil, nil, &raw); err != nil {
		return TodoDetail{}, err
	}
	if raw.Todo == nil {
		return TodoDetail{}, errors.New("ext: hub response missing todo")
	}
	return TodoDetail{
		Todo:        *raw.Todo,
		Rounds:      raw.Rounds,
		RoundsTotal: raw.RoundsTotal,
		Recap:       raw.Recap,
		Results:     raw.Results,
	}, nil
}

// CreateTodo creates a to-do via POST /api/v1/todos (scope: todos.write).
func (c *HubHTTPClient) CreateTodo(ctx context.Context, req CreateTodoRequest) (Todo, error) {
	var env todoEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/todos", nil, req, &env); err != nil {
		return Todo{}, err
	}
	if env.Todo == nil {
		return Todo{}, errors.New("ext: hub response missing todo")
	}
	return *env.Todo, nil
}

// UpdateTodo edits a to-do via PATCH /api/v1/todos/{id} (scope: todos.write).
func (c *HubHTTPClient) UpdateTodo(ctx context.Context, id string, req UpdateTodoRequest) (Todo, error) {
	escaped, err := escapePathID("todo", id)
	if err != nil {
		return Todo{}, err
	}
	var env todoEnvelope
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/todos/"+escaped, nil, req, &env); err != nil {
		return Todo{}, err
	}
	if env.Todo == nil {
		return Todo{}, errors.New("ext: hub response missing todo")
	}
	return *env.Todo, nil
}

// RecordTodoOutcome writes an outcome decision on a to-do via POST /api/v1/todos/{id}/decisions (scope: todos.write).
func (c *HubHTTPClient) RecordTodoOutcome(ctx context.Context, todoID string, req TodoOutcomeRequest) (TodoOutcomeResult, error) {
	escaped, err := escapePathID("todo", todoID)
	if err != nil {
		return TodoOutcomeResult{}, err
	}
	body := struct {
		Question string `json:"question"`
		Choice   string `json:"choice"`
		Reason   string `json:"reason,omitempty"`
		Source   string `json:"source"`
		Ref      string `json:"ref,omitempty"`
	}{
		Question: req.Question,
		Choice:   req.Choice,
		Reason:   req.Reason,
		Source:   "outcome",
		Ref:      req.Ref,
	}
	var res struct {
		Decision *TodoDecision `json:"decision"`
		Inserted bool          `json:"inserted"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/todos/"+escaped+"/decisions", nil, body, &res); err != nil {
		return TodoOutcomeResult{}, err
	}
	if res.Decision == nil {
		return TodoOutcomeResult{}, errors.New("ext: hub response missing decision")
	}
	return TodoOutcomeResult{Decision: *res.Decision, Inserted: res.Inserted}, nil
}

// PutTodoExternalRun links or updates an external workflow run on a to-do via PUT /api/v1/todos/{id}/external-run
// (scope: todos.write).
func (c *HubHTTPClient) PutTodoExternalRun(ctx context.Context, todoID string, run wire.TodoEventExternalRun) (TodoExternalRunResult, error) {
	escaped, err := escapePathID("todo", todoID)
	if err != nil {
		return TodoExternalRunResult{}, err
	}
	var env todoExternalRunEnvelope
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/todos/"+escaped+"/external-run", nil, run, &env); err != nil {
		return TodoExternalRunResult{}, err
	}
	if env.Todo == nil {
		return TodoExternalRunResult{}, errors.New("ext: hub response missing todo")
	}
	return TodoExternalRunResult{Todo: *env.Todo, Changed: env.Changed}, nil
}

// DeleteTodoExternalRun unlinks any external workflow run from a to-do via DELETE /api/v1/todos/{id}/external-run
// (scope: todos.write).
func (c *HubHTTPClient) DeleteTodoExternalRun(ctx context.Context, todoID string) (TodoExternalRunResult, error) {
	escaped, err := escapePathID("todo", todoID)
	if err != nil {
		return TodoExternalRunResult{}, err
	}
	var env todoExternalRunEnvelope
	if err := c.doJSON(ctx, http.MethodDelete, "/api/v1/todos/"+escaped+"/external-run", nil, nil, &env); err != nil {
		return TodoExternalRunResult{}, err
	}
	if env.Todo == nil {
		return TodoExternalRunResult{}, errors.New("ext: hub response missing todo")
	}
	return TodoExternalRunResult{Todo: *env.Todo, Changed: env.Changed}, nil
}

// --- Leaders and Directions (scopes: leaders.read, leaders.write) ---

// LeaderProgress is a direction's latest goal-level progress summary.
type LeaderProgress struct {
	Reached  string    `json:"reached,omitempty"`
	Doing    string    `json:"doing,omitempty"`
	NeedsYou string    `json:"needs_you,omitempty"`
	Links    []string  `json:"links,omitempty"`
	At       time.Time `json:"at"`
}

// Leader is a direction returned by GET /api/v1/assistant/leaders, POST /api/v1/assistant/directions,
// and POST /api/v1/assistant/directions/{id}/progress.
type Leader struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Name      string          `json:"name,omitempty"`
	Project   string          `json:"project,omitempty"`
	Ended     bool            `json:"ended,omitempty"`
	External  bool            `json:"external,omitempty"`
	MachineID string          `json:"machine_id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Progress  *LeaderProgress `json:"progress,omitempty"`
	Notes     string          `json:"notes,omitempty"`
	NotesAt   *time.Time      `json:"notes_at,omitempty"`
	By        string          `json:"by"`
	At        time.Time       `json:"at"`
	EndedAt   *time.Time      `json:"ended_at,omitempty"`
}

// CreateDirectionRequest is the body of POST /api/v1/assistant/directions (scope: leaders.write).
type CreateDirectionRequest struct {
	Name      string `json:"name"`
	Project   string `json:"project"`
	MachineID string `json:"machine_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// DirectionProgressRequest is the body of POST /api/v1/assistant/directions/{id}/progress (scope: leaders.write).
type DirectionProgressRequest struct {
	Reached  string   `json:"reached,omitempty"`
	Doing    string   `json:"doing,omitempty"`
	NeedsYou string   `json:"needs_you,omitempty"`
	Links    []string `json:"links,omitempty"`
}

type leaderEnvelope struct {
	Leader *Leader `json:"leader"`
}

// ListLeaders lists all directions via GET /api/v1/assistant/leaders (scope: leaders.read).
func (c *HubHTTPClient) ListLeaders(ctx context.Context) ([]Leader, error) {
	var res struct {
		Leaders []Leader `json:"leaders"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/assistant/leaders", nil, nil, &res); err != nil {
		return nil, err
	}
	return res.Leaders, nil
}

// CreateDirection creates a conversationless external direction via POST /api/v1/assistant/directions
// (scope: leaders.write).
func (c *HubHTTPClient) CreateDirection(ctx context.Context, req CreateDirectionRequest) (Leader, error) {
	var env leaderEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/assistant/directions", nil, req, &env); err != nil {
		return Leader{}, err
	}
	if env.Leader == nil {
		return Leader{}, errors.New("ext: hub response missing leader")
	}
	return *env.Leader, nil
}

// ReportDirectionProgress records a progress summary for a current direction via
// POST /api/v1/assistant/directions/{id}/progress (scope: leaders.write).
func (c *HubHTTPClient) ReportDirectionProgress(ctx context.Context, directionID string, req DirectionProgressRequest) (Leader, error) {
	escaped, err := escapePathID("direction", directionID)
	if err != nil {
		return Leader{}, err
	}
	var env leaderEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/assistant/directions/"+escaped+"/progress", nil, req, &env); err != nil {
		return Leader{}, err
	}
	if env.Leader == nil {
		return Leader{}, errors.New("ext: hub response missing leader")
	}
	return *env.Leader, nil
}
