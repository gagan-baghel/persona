// Package spacereview is the opt-in, space-local draft review: a conversation inside an isolated space (the Health
// space, or any space whose policy keeps its information out of the knowledge base and confirms what it hands outside)
// asks the plan-review model for one stateless, tool-free, single-turn second look at a draft it passes itself.
//
// It is separate from the second-opinion module for plans and decisions and shares none of its state: nothing here is
// cached, stored, logged or recorded as a work event, and nothing but the caller's draft and focus is sent. The only
// state is the in-process set of conversations with a review in flight, at most one each.
//
//persona:layer application
package spacereview

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/isolatedreview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// ToolName is the MCP tool an isolated space's conversations call for a review.
const ToolName = "space_local_review"

// SettingKey is the setting that switches the tool on. It is off by default.
const SettingKey = "assistant.space_local_review_enabled"

const (
	// MaxDraftBytes and MaxFocusBytes bound the caller's inputs.
	MaxDraftBytes = 32 << 10
	MaxFocusBytes = 2 << 10
	// DefaultTimeout bounds one review call.
	DefaultTimeout = 60 * time.Second

	maxItems     = 5
	maxItemBytes = 600
	maxSummary   = 1200
	maxModelName = 64
)

var (
	// ErrUnavailable is every refusal of who may call: the setting off, a caller outside an isolated space, or a turn
	// the owner did not send. It names none of them, and no model request is made.
	ErrUnavailable = errors.New(ToolName + " is not available in this conversation")
	// ErrNotConfigured: no direct HTTP API model is set for plan review. The draft is not handed anywhere else.
	ErrNotConfigured = errors.New(ToolName + ": no review model is configured; set the plan review model purpose to a direct HTTP API model in model settings first")
	// ErrBusy: this conversation already has a review in flight.
	ErrBusy = errors.New(ToolName + ": a review is already running for this conversation; wait for it to finish")
)

// Host is what the assistant supplies: the setting, who the caller is, and the plan-review model.
type Host interface {
	// SpaceReviewOn reports whether SettingKey is on.
	SpaceReviewOn(ctx context.Context) bool
	// IsolatedSpace reports whether (machine, session) is one of the assistant's conversations inside an isolated space.
	IsolatedSpace(ctx context.Context, machine, session string) bool
	// OwnerTurn reports whether the current turn of (machine, session) is one the owner sent themselves.
	OwnerTurn(ctx context.Context, machine, session string) bool
	ResolveReviewPlan(ctx context.Context) (assistantwire.ModelBinding, ai.Config, string, error)
	AIClient(cfg ai.Config) *ai.Client
	Fleet() isolatedreview.Fleet
	Lang(ctx context.Context) i18n.Lang
}

// Reviewer runs space-local reviews for one host.
type Reviewer struct {
	host    Host
	timeout time.Duration
	flight  *inFlight
}

// shared is the process's set of conversations with a review in flight: every Reviewer of the process uses it, so
// the per-conversation limit holds however the assistant builds its Reviewer.
var shared = &inFlight{busy: map[string]struct{}{}}

// New returns the Reviewer for host.
func New(host Host) *Reviewer {
	return &Reviewer{host: host, timeout: DefaultTimeout, flight: shared}
}

// Tools is the tool list entry for (machine, session): the tool when the setting is on and the caller is in an
// isolated space, nothing otherwise, so with the setting off every list stays as it was.
func (r *Reviewer) Tools(ctx context.Context, machine, session string) []proto.Tool {
	if !r.listed(ctx, machine, session) {
		return nil
	}
	return prompts.WireTools([]string{ToolName}, false)
}

func (r *Reviewer) listed(ctx context.Context, machine, session string) bool {
	return r != nil && r.host != nil && machine != "" && session != "" && r.host.SpaceReviewOn(ctx) && r.host.IsolatedSpace(ctx, machine, session)
}

type input struct {
	Draft string `json:"draft"`
	Focus string `json:"focus,omitempty"`
}

// result is the tool's answer. It is advisory and stateless by construction.
type result struct {
	AdvisoryOnly bool     `json:"advisory_only"`
	Stateless    bool     `json:"stateless"`
	Model        string   `json:"model"`
	Verdict      string   `json:"verdict"`
	Summary      string   `json:"summary"`
	Concerns     []string `json:"concerns"`
	Suggestions  []string `json:"suggestions"`
	Truncated    bool     `json:"truncated,omitempty"`
}

// Call reviews the draft in args for the conversation (machine, session) and returns the result as JSON. Every
// refusal comes before any model request; the caller's text never reaches an error.
func (r *Reviewer) Call(ctx context.Context, machine, session string, args json.RawMessage) (string, error) {
	if !r.listed(ctx, machine, session) || !r.host.OwnerTurn(ctx, machine, session) {
		return "", ErrUnavailable
	}
	in, err := parseInput(args)
	if err != nil {
		return "", err
	}
	binding, cfg, _, err := r.host.ResolveReviewPlan(ctx)
	if err != nil || binding.Provider == "" || cfg.RunLauncher != "" || !cfg.Configured() {
		return "", ErrNotConfigured
	}
	key := machine + "\x00" + session
	if !r.flight.acquire(key) {
		return "", ErrBusy
	}
	defer r.flight.release(key)

	payload, err := json.Marshal(in)
	if err != nil {
		return "", errors.New(ToolName + ": the draft could not be encoded")
	}
	cctx, cancel := context.WithTimeout(ctx, cmp.Or(r.timeout, DefaultTimeout))
	defer cancel()
	reviewer := isolatedreview.NewAPIReviewer(r.host.Fleet(), func(context.Context) (ai.Config, error) { return cfg, nil }, r.host.AIClient)
	reply, err := reviewer.Review(cctx, assistantwire.IsolatedReviewRequest{
		System:         prompts.RenderSpaceLocalReview(r.host.Lang(ctx).Name()),
		User:           prompts.RenderSpaceLocalReviewInput(nonce(), string(payload)),
		FallbackTokens: 2048,
		CeilingTokens:  4096,
		BoundOutput:    true,
	})
	if err != nil {
		if cctx.Err() != nil {
			return "", fmt.Errorf("%s: the review model did not answer within %s", ToolName, cmp.Or(r.timeout, DefaultTimeout))
		}
		return "", errors.New(ToolName + ": the review model could not be reached")
	}
	res, ok := parseReply(reply.Text)
	if !ok {
		return "", errors.New(ToolName + ": the review model's answer could not be read")
	}
	res.Model, res.Truncated = displayModel(cmp.Or(reply.Model, cfg.Model, binding.Model)), reply.Truncated
	out, err := json.Marshal(res)
	if err != nil {
		return "", errors.New(ToolName + ": the review could not be encoded")
	}
	return string(out), nil
}

func parseInput(args json.RawMessage) (input, error) {
	var in input
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return input{}, errors.New(ToolName + ": arguments are {draft, focus?} as strings")
	}
	switch {
	case strings.TrimSpace(in.Draft) == "":
		return input{}, errors.New(ToolName + ": draft is required")
	case !utf8.ValidString(in.Draft) || !utf8.ValidString(in.Focus) || strings.ContainsRune(in.Draft+in.Focus, 0):
		return input{}, errors.New(ToolName + ": draft and focus must be UTF-8 text without NUL")
	case len(in.Draft) > MaxDraftBytes:
		return input{}, fmt.Errorf("%s: draft is %d bytes; at most %d", ToolName, len(in.Draft), MaxDraftBytes)
	case len(in.Focus) > MaxFocusBytes:
		return input{}, fmt.Errorf("%s: focus is %d bytes; at most %d", ToolName, len(in.Focus), MaxFocusBytes)
	}
	return in, nil
}

var verdicts = map[string]bool{"looks_sound": true, "needs_changes": true, "unsafe": true}

// parseReply reads the reviewer's JSON object, tolerating code fences or stray prose around it, and bounds every field.
func parseReply(text string) (result, bool) {
	start, end := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if start < 0 || end <= start {
		return result{}, false
	}
	var raw struct {
		Verdict     string   `json:"verdict"`
		Summary     string   `json:"summary"`
		Concerns    []string `json:"concerns"`
		Suggestions []string `json:"suggestions"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return result{}, false
	}
	verdict := strings.ToLower(strings.TrimSpace(raw.Verdict))
	if !verdicts[verdict] {
		return result{}, false
	}
	return result{
		AdvisoryOnly: true,
		Stateless:    true,
		Verdict:      verdict,
		Summary:      clip(raw.Summary, maxSummary),
		Concerns:     clipList(raw.Concerns),
		Suggestions:  clipList(raw.Suggestions),
	}, true
}

func clipList(items []string) []string {
	out := []string{}
	for _, it := range items {
		if it = clip(it, maxItemBytes); it != "" && len(out) < maxItems {
			out = append(out, it)
		}
	}
	return out
}

// clip trims s and cuts it to at most n bytes on a rune boundary.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// displayModel is the model's display name: its last path segment, only letters, digits and . _ : -, so no URL,
// host or key can ride along.
func displayModel(model string) string {
	if i := strings.LastIndexByte(model, '/'); i >= 0 {
		model = model[i+1:]
	}
	var b strings.Builder
	for _, c := range model {
		if b.Len() >= maxModelName {
			break
		}
		if c < utf8.RuneSelf && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:-", c)) {
			b.WriteRune(c)
		}
	}
	return cmp.Or(b.String(), "review-model")
}

func nonce() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "boundary"
	}
	return hex.EncodeToString(raw[:])
}

// inFlight is the set of conversations with a review running.
type inFlight struct {
	mu   sync.Mutex
	busy map[string]struct{}
}

func (f *inFlight) acquire(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.busy[key]; ok {
		return false
	}
	f.busy[key] = struct{}{}
	return true
}

func (f *inFlight) release(key string) {
	f.mu.Lock()
	delete(f.busy, key)
	f.mu.Unlock()
}
