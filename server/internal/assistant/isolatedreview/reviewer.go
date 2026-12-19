package isolatedreview

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	minDynamicMaxTokens = 512
	defaultFallback     = 4096
	defaultCeiling      = 16384
)

var (
	// ErrUnavailable reports that the configured reviewer or its trusted relay computer is unavailable.
	ErrUnavailable = errors.New("isolated reviewer unavailable")
	// ErrInvalidReviewer reports an invalid reviewer selection.
	ErrInvalidReviewer = errors.New("invalid isolated reviewer")
	// ErrLocalReviewerUnsupported reports that local subscription CLI zero-tool review is not yet implemented.
	ErrLocalReviewerUnsupported = errors.New("local zero-tool reviewer is not supported")
)

// Fleet is the manager's inventory, live node connections and fresh Hub trust list.
type Fleet interface {
	Summary(string) (devices.Summary, bool)
	ConnectedNodeIDs() []string
	PendingMachineIDs(context.Context) ([]string, error)
	CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error)
}

// Reviewer executes one zero-tool isolated review call without reusing any main
// conversation or Task Leader session state.
type Reviewer interface {
	Review(ctx context.Context, req assistantwire.IsolatedReviewRequest) (assistantwire.IsolatedReviewReply, error)
}

// LocalZeroToolRunner is the extension seam for future subscription CLI zero-tool review runners.
type LocalZeroToolRunner interface {
	RunZeroTool(ctx context.Context, req assistantwire.IsolatedReviewRequest) (assistantwire.IsolatedReviewReply, error)
}

// DynamicMaxTokens computes an output token limit from cfg.ModelMaxOutputTokens,
// falling back to fallback when unknown, and clamping the result to [512, ceiling].
func DynamicMaxTokens(cfg ai.Config, fallback, ceiling int) int {
	limit := cfg.ModelMaxOutputTokens
	if limit <= 0 {
		limit = fallback
	}
	if ceiling < minDynamicMaxTokens {
		ceiling = minDynamicMaxTokens
	}
	if limit < minDynamicMaxTokens {
		limit = minDynamicMaxTokens
	}
	if limit > ceiling {
		limit = ceiling
	}
	return limit
}

// NewSessionID generates a fresh isolated session identifier (so_<32-hex>) so each review
// turn uses its own gateway cache partition and never touches main conversation state.
func NewSessionID() assistantwire.IsolatedReviewSessionID {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "so_fallback"
	}
	return assistantwire.IsolatedReviewSessionID("so_" + hex.EncodeToString(raw[:]))
}

// TrustedMachine finds an online computer that the Hub confirms is trusted.
func TrustedMachine(ctx context.Context, fleet Fleet, machine string) (devices.Summary, bool) {
	if fleet == nil || machine == "" {
		return devices.Summary{}, false
	}
	s, ok := fleet.Summary(machine)
	if !ok || !slices.Contains(fleet.ConnectedNodeIDs(), s.ID) {
		return devices.Summary{}, false
	}
	pending, err := fleet.PendingMachineIDs(ctx)
	return s, err == nil && !slices.Contains(pending, s.ID)
}

// Trusted reports whether machine is currently online and confirmed trusted by Hub.
func Trusted(ctx context.Context, fleet Fleet, machine string) bool {
	s, ok := TrustedMachine(ctx, fleet, machine)
	return ok && s.ID == machine
}

// ValidModel reports whether model is empty or passes proto.ValidModelID.
func ValidModel(model string) bool {
	return model == "" || proto.ValidModelID(model)
}

// ValidAPIEffort reports whether effort is a valid direct API reasoning effort.
func ValidAPIEffort(effort string) bool {
	return effort == "" || effort == "off" || slices.Contains(proto.EffortWords, effort)
}

// SupportsAPIEffort checks an explicit review effort against the resolved API config.
func SupportsAPIEffort(cfg ai.Config, effort string) bool {
	if !ValidAPIEffort(effort) || cfg.ModelNoEffort || cfg.ReasoningEffort == "" {
		return false
	}
	if len(cfg.ModelEfforts) > 0 && !slices.Contains(cfg.ModelEfforts, effort) && !ai.ChatNoThinking(effort) {
		return false
	}
	return ai.ApplyReasoningEffort(map[string]any{}, cfg.API, cfg.Model, cfg.ReasoningEffort)
}

type apiReviewer struct {
	fleet   Fleet
	resolve func(context.Context) (ai.Config, error)
	client  func(ai.Config) *ai.Client
}

// NewAPIReviewer returns a zero-tool direct-API Reviewer backed by ai.Client.Chat.
// Every call uses a fresh ephemeral SessionID and enforces trusted-machine checks
// before and after execution when cfg.ViaMachine is configured.
func NewAPIReviewer(fleet Fleet, resolve func(context.Context) (ai.Config, error), client func(ai.Config) *ai.Client) Reviewer {
	return &apiReviewer{fleet: fleet, resolve: resolve, client: client}
}

func (r *apiReviewer) Review(ctx context.Context, req assistantwire.IsolatedReviewRequest) (assistantwire.IsolatedReviewReply, error) {
	if r.resolve == nil || r.client == nil {
		return assistantwire.IsolatedReviewReply{}, ErrUnavailable
	}
	cfg, err := r.resolve(ctx)
	if err != nil || cfg.RunLauncher != "" || !cfg.Configured() {
		return assistantwire.IsolatedReviewReply{}, ErrUnavailable
	}
	if cfg.ViaMachine != "" {
		machine, ok := TrustedMachine(ctx, r.fleet, cfg.ViaMachine)
		if !ok {
			return assistantwire.IsolatedReviewReply{}, ErrUnavailable
		}
		cfg.ViaMachine = machine.ID
	}
	sid := req.SessionID
	if sid == "" {
		sid = NewSessionID()
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DynamicMaxTokens(cfg, cmp.Or(req.FallbackTokens, defaultFallback), cmp.Or(req.CeilingTokens, defaultCeiling))
	}
	reply, err := r.client(cfg).Chat(ctx, ai.Request{
		System:          req.System,
		Messages:        []ai.Message{{Role: ai.RoleUser, Content: req.User}},
		MaxTokens:       maxTokens,
		BoundOutput:     req.BoundOutput,
		DisableThinking: req.DisableThinking,
		SessionID:       string(sid),
	})
	if cfg.ViaMachine != "" && !Trusted(ctx, r.fleet, cfg.ViaMachine) {
		return assistantwire.IsolatedReviewReply{}, ErrUnavailable
	}
	if err != nil {
		return assistantwire.IsolatedReviewReply{}, err
	}
	return assistantwire.IsolatedReviewReply{
		Text:      reply.Text,
		Truncated: reply.Truncated,
		Model:     cmp.Or(reply.Model, cfg.Model),
		SessionID: sid,
		MachineID: wireids.MachineID(cfg.ViaMachine),
	}, nil
}

type localReviewerStub struct{}

// NewLocalReviewerStub returns the default LocalZeroToolRunner stub that always
// reports ErrLocalReviewerUnsupported until a subscription CLI runner is wired.
func NewLocalReviewerStub() LocalZeroToolRunner {
	return localReviewerStub{}
}

func (localReviewerStub) RunZeroTool(context.Context, assistantwire.IsolatedReviewRequest) (assistantwire.IsolatedReviewReply, error) {
	return assistantwire.IsolatedReviewReply{}, ErrLocalReviewerUnsupported
}

type localReviewerAdapter struct {
	runner LocalZeroToolRunner
}

// NewLocalReviewer wraps runner as a Reviewer, falling back to NewLocalReviewerStub when nil.
func NewLocalReviewer(runner LocalZeroToolRunner) Reviewer {
	if runner == nil {
		runner = NewLocalReviewerStub()
	}
	return localReviewerAdapter{runner: runner}
}

func (l localReviewerAdapter) Review(ctx context.Context, req assistantwire.IsolatedReviewRequest) (assistantwire.IsolatedReviewReply, error) {
	return l.runner.RunZeroTool(ctx, req)
}
