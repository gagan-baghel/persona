package codereview

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	ToolName = "persona_session_review"

	CardTTL = 7 * 24 * time.Hour

	AskTurns       = 40
	AskMaxRunes    = 2_000
	AsksMaxCount   = 12
	AskBudgetRunes = 6_000

	AnswerSend    = "send"
	AnswerDismiss = "dismiss"
	AnswerResume  = "resume"

	maxRequestBytes      = 4096
	fallbackBodyMaxRunes = 1700
)

var reviewMarker = lazyre.New(`(?i)<review-findings\b[^<>]*/>`)

// T formats an assistant-session_review catalog key in l.
func T(l i18n.Lang, name string, args ...i18n.Args) string {
	return i18n.T(l, "assistant-session_review."+name, args...)
}

// Err returns an error carrying an assistant-session_review catalog message in l.
func Err(l i18n.Lang, name string, args ...i18n.Args) error {
	return errors.New(T(l, name, args...))
}

// NewUUID returns a random RFC 4122 v4 UUID for a fresh reviewer session.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// DecodeRequest decodes an optional POST /review JSON body. An empty body (or io.EOF) returns the zero request.
// When provider is supplied it must start with "launcher.", and when both provider and launcher are supplied they must
// name the same launcher.
func DecodeRequest(r *http.Request) (assistantwire.SessionReviewRequest, error) {
	if r == nil || r.Body == nil {
		return assistantwire.SessionReviewRequest{}, nil
	}
	var req assistantwire.SessionReviewRequest
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			return assistantwire.SessionReviewRequest{}, nil
		}
		return assistantwire.SessionReviewRequest{}, err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return assistantwire.SessionReviewRequest{}, errors.New("unexpected trailing request body")
	}
	for _, f := range []*string{&req.Provider, &req.Launcher, &req.Model, &req.Effort} {
		*f = strings.TrimSpace(*f)
		if strings.ContainsAny(*f, "\r\n\x00") || len(*f) > 512 {
			return assistantwire.SessionReviewRequest{}, errors.New("invalid review request field")
		}
	}
	if req.Provider != "" {
		name, ok := strings.CutPrefix(req.Provider, "launcher.")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return assistantwire.SessionReviewRequest{}, errors.New("provider must start with launcher.")
		}
		if req.Launcher != "" && req.Launcher != name {
			return assistantwire.SessionReviewRequest{}, errors.New("provider and launcher must name the same launcher")
		}
		req.Launcher = name
	}
	if err := models.CheckModelID(req.Model); err != nil {
		return assistantwire.SessionReviewRequest{}, err
	}
	if req.Effort != "" && req.Effort != "auto" && !slices.Contains(proto.CodexEffortLevels, req.Effort) {
		return assistantwire.SessionReviewRequest{}, errors.New("unsupported effort level")
	}
	return req, nil
}

// ResolveTarget applies the 3-tier reviewer selection precedence:
//  1. One-shot request override (req)
//  2. Configured review.code model binding (reviewCode)
//  3. Source session launcher fallback (cmp.Or(sourceLauncher, "claude"))
//
// When req switches to a different launcher than reviewCode, reviewCode's model and effort are not carried over.
func ResolveTarget(req assistantwire.SessionReviewRequest, reviewCode assistantwire.ModelBinding, sourceLauncher string) assistantwire.SessionReviewTarget {
	reqLauncher := strings.TrimSpace(req.Launcher)
	if reqLauncher == "" && req.Provider != "" {
		if cut, ok := strings.CutPrefix(strings.TrimSpace(req.Provider), "launcher."); ok {
			reqLauncher = strings.TrimSpace(cut)
		}
	}
	reqModel := strings.TrimSpace(req.Model)
	reqEffort := strings.TrimSpace(req.Effort)

	cfgLauncher := ""
	if cut, ok := strings.CutPrefix(strings.TrimSpace(reviewCode.Provider), "launcher."); ok {
		cfgLauncher = strings.TrimSpace(cut)
	}
	cfgModel := strings.TrimSpace(reviewCode.Model)
	cfgEffort := strings.TrimSpace(reviewCode.Effort)

	if reqLauncher != "" {
		if reqLauncher == cfgLauncher {
			return assistantwire.SessionReviewTarget{
				Launcher: reqLauncher,
				Model:    cmp.Or(reqModel, cfgModel),
				Effort:   cmp.Or(reqEffort, cfgEffort),
			}
		}
		return assistantwire.SessionReviewTarget{
			Launcher: reqLauncher,
			Model:    reqModel,
			Effort:   reqEffort,
		}
	}
	if cfgLauncher != "" {
		return assistantwire.SessionReviewTarget{
			Launcher: cfgLauncher,
			Model:    cmp.Or(reqModel, cfgModel),
			Effort:   cmp.Or(reqEffort, cfgEffort),
		}
	}
	return assistantwire.SessionReviewTarget{
		Launcher: cmp.Or(strings.TrimSpace(sourceLauncher), "claude"),
		Model:    reqModel,
		Effort:   reqEffort,
	}
}

// ValidateReadonlyReviewer verifies before worktree.snapshot that the resolved launch enforces read-only execution.
// Desktop apps, no-mode agents (traex, omp), work-only agents (pi, cursor), non-companion Antigravity, unknown/other
// runtimes, and launchers whose advertised permission modes omit plan are refused with rpc.Error code
// "readonly_unsupported".
func ValidateReadonlyReviewer(resolved assistantwire.ResolvedLaunchWire, startAgent models.StartAgent) error {
	launcher := cmp.Or(resolved.LegacyLauncher, resolved.Runtime)
	src := compat.Source(startAgent.Source)
	if src == proto.SourceClaudeDesktop || src == proto.SourceCodexApp ||
		launcher == models.ClaudeDesktopLauncher || launcher == "codex-app" {
		return &rpc.Error{Code: "readonly_unsupported", Message: "desktop apps do not support enforced read-only reviews"}
	}
	agent := cmp.Or(startAgent.Agent, resolved.Runtime)
	if proto.IsNoModeAgentType(agent) {
		return &rpc.Error{Code: "readonly_unsupported", Message: agent + " does not support enforced read-only reviews"}
	}
	switch agent {
	case "claude", "codex":
		if models.RuntimeSource(startAgent.Source) {
			return &rpc.Error{Code: "readonly_unsupported", Message: launcher + " runtime does not support enforced read-only reviews"}
		}
		if startAgent.PermissionModes != 0 && !startAgent.SupportsPermissionMode(proto.ModePlan) {
			return &rpc.Error{Code: "readonly_unsupported", Message: launcher + " does not support read-only plan mode"}
		}
		return nil
	case "agy":
		if resolved.Host != "companion" {
			return &rpc.Error{Code: "readonly_unsupported", Message: "Antigravity read-only reviews require the Antigravity companion"}
		}
		if startAgent.PermissionModes != 0 && !startAgent.SupportsPermissionMode(proto.ModePlan) {
			return &rpc.Error{Code: "readonly_unsupported", Message: launcher + " does not support read-only plan mode"}
		}
		return nil
	default:
		return &rpc.Error{Code: "readonly_unsupported", Message: cmp.Or(agent, launcher, "launcher") + " does not support enforced read-only reviews"}
	}
}

// ReviewerDisplayName formats the reviewer name shown in error messages (never the source session's title).
func ReviewerDisplayName(launcher string, startAgent models.StartAgent) string {
	if name := strings.TrimSpace(launcher); name != "" {
		switch name {
		case "claude", "codex", "agy":
			return models.AgentDisplayName(name)
		default:
			return name
		}
	}
	if a := strings.TrimSpace(startAgent.Agent); a != "" {
		return models.AgentDisplayName(a)
	}
	return "reviewer"
}

// ListReadonlyReviewers filters a machine's configured launchers and in-scope managed Messages API providers down to
// read-only-capable code reviewers, preserving order and deduplicating by launcher name.
func ListReadonlyReviewers(
	launchers []assistantwire.ConfiguredLauncher,
	stored []models.StoredLauncher,
	hidden []string,
	scopeOK func(models.StoredLauncher) bool,
) []assistantwire.SessionReviewOption {
	hasCompanion := slices.ContainsFunc(launchers, func(l assistantwire.ConfiguredLauncher) bool {
		return cmp.Or(l.AgentType, l.Agent) == "agy" && (compat.Source(l.Source) == proto.HostAgy || l.BuiltinCompanion)
	})
	hasClaude := false
	seen := map[string]bool{}
	var out []assistantwire.SessionReviewOption
	for _, l := range launchers {
		name := strings.TrimSpace(l.Name)
		if name == "" || seen[name] || proto.IsExternalLauncher(name) || l.Source == proto.ExternalLauncherSource {
			continue
		}
		src := compat.Source(l.Source)
		if src == proto.SourceClaudeDesktop || src == proto.SourceCodexApp {
			continue
		}
		agent := cmp.Or(l.AgentType, l.Agent)
		if agent == "" {
			switch name {
			case "codex", "traex", "agy", "omp", "pi", "cursor":
				agent = name
			default:
				if !models.RuntimeSource(l.Source) {
					agent = "claude"
				}
			}
		}
		if proto.IsNoModeAgentType(agent) {
			continue
		}
		if l.PermissionModes != 0 && !models.PermissionModeSupported(agent, l.PermissionModes, proto.ModePlan) {
			continue
		}
		switch agent {
		case "claude":
			if models.RuntimeSource(l.Source) {
				continue
			}
			if src != "persona" {
				hasClaude = true
			}
		case "codex":
			if models.RuntimeSource(l.Source) {
				continue
			}
		case "agy":
			if src != proto.HostAgy && !l.BuiltinCompanion && !(src == "persona" && hasCompanion) {
				continue
			}
		default:
			continue
		}
		seen[name] = true
		out = append(out, assistantwire.SessionReviewOption{
			Launcher: name,
			Label:    cmp.Or(strings.TrimSpace(l.DisplayName), models.AgentDisplayName(name)),
			Agent:    agent,
		})
	}
	if hasClaude {
		for _, m := range stored {
			name := strings.TrimSpace(m.Name)
			if name == "" || seen[name] || m.Kind != "api" || !models.MessagesAPI(m.API) ||
				proto.IsExternalLauncher(name) || slices.Contains(hidden, name) {
				continue
			}
			if scopeOK != nil && !scopeOK(m) {
				continue
			}
			seen[name] = true
			out = append(out, assistantwire.SessionReviewOption{
				Launcher: name,
				Label:    cmp.Or(strings.TrimSpace(m.DisplayName), name),
				Agent:    "claude",
			})
		}
	}
	return out
}

// ExtractUserAsks keeps only genuine user inputs from items, never assistant text, reasoning, injected follow-ups or
// peer messages, clipped to AskMaxRunes per ask and AskBudgetRunes total.
func ExtractUserAsks(items []proto.Item) string {
	cloned := slices.Clone(items)
	for i := range cloned {
		if cloned[i].ID == "" {
			cloned[i].ID = cmp.Or(cloned[i].ClientMsgID, fmt.Sprintf("seq:%d:%d", cloned[i].Seq, i))
		}
	}
	allowed := map[string]bool{}
	for _, p := range transcript.UserInputPositions(cloned) {
		allowed[p.ID] = true
	}
	var asks []string
	for _, it := range cloned {
		if it.Kind == proto.KindText && it.Role == "user" && allowed[it.ID] && strings.TrimSpace(it.Text) != "" {
			asks = append(asks, textfmt.Clip(strings.TrimSpace(it.Text), AskMaxRunes))
		}
	}
	if len(asks) > AsksMaxCount {
		asks = asks[len(asks)-AsksMaxCount:]
	}
	total := 0
	for i := len(asks) - 1; i >= 0; i-- {
		total += len([]rune(asks[i]))
		if total > AskBudgetRunes {
			asks = asks[i+1:]
			break
		}
	}
	return strings.Join(asks, "\n\n")
}

// reviewerLabel formats launcher and model into a short display tag (e.g. "codex (gpt-5)" or "claude").
func reviewerLabel(launcher, model string) string {
	launcher = strings.TrimSpace(launcher)
	model = strings.TrimSpace(model)
	switch {
	case launcher != "" && model != "" && model != launcher:
		return launcher + " (" + model + ")"
	case launcher != "":
		return launcher
	default:
		return model
	}
}

// Summary formats a concise single-line review summary with counts, blocking count (when > 0), and reviewer identity.
func Summary(lang i18n.Lang, findingsCount, blockingCount *int, launcher, model string) string {
	lang = lang.Or(i18n.Default)
	var base string
	switch {
	case findingsCount == nil:
		base = T(lang, "review_complete")
	case *findingsCount == 1:
		base = T(lang, "finding_one")
	default:
		base = T(lang, "findings", i18n.Args{"count": *findingsCount})
	}
	parts := []string{base}
	if blockingCount != nil && *blockingCount > 0 {
		parts = append(parts, T(lang, "blocking", i18n.Args{"count": *blockingCount}))
	}
	if rev := reviewerLabel(launcher, model); rev != "" {
		parts = append(parts, rev)
	}
	return strings.Join(parts, " · ")
}

func stripReviewMarkers(s string) string {
	for {
		next := reviewMarker.ReplaceAllString(s, "")
		if next == s {
			return strings.TrimSpace(next)
		}
		s = next
	}
}

// FormatFallbackMarkdown builds the cross-client fallback question text for clients that render persona_session_review
// as an ordinary Markdown question card:
//   - Line 1: short localized title (Web SessionReviewCard extracts this as its card title)
//   - Line 2: reviewer and finding/blocking count summary
//   - Blank line + deterministically clipped Markdown body (~1700 runes), with any <review-findings .../> markers stripped.
func FormatFallbackMarkdown(in assistantwire.SessionReviewCardInput) string {
	lang := i18n.Lang(in.Language).Or(i18n.Default)
	title := textfmt.OneLine(T(lang, "card_title"))
	meta := textfmt.OneLine(Summary(lang, in.FindingsCount, in.BlockingCount, in.Launcher, in.Model))
	cleanBody := stripReviewMarkers(in.Findings)
	if cleanBody == "" {
		return title + "\n" + meta
	}
	clipped := textfmt.ClipMarkdown(cleanBody, fallbackBodyMaxRunes)
	return title + "\n" + meta + "\n\n" + clipped
}

// BuildInteraction constructs the manager-owned proto.Interaction for a finished explicit review, carrying both the
// full structured review fields and the cross-client Markdown fallback question.
func BuildInteraction(in assistantwire.SessionReviewCardInput) proto.Interaction {
	lang := i18n.Lang(in.Language).Or(i18n.Default)
	return proto.Interaction{
		ID:           string(in.ID),
		MachineID:    string(in.MachineID),
		SessionID:    string(in.SessionID),
		SessionTitle: in.SessionTitle,
		Cwd:          in.Cwd,
		Kind:         proto.IxQuestion,
		ToolName:     ToolName,
		Format:       "markdown",
		Summary:      Summary(lang, in.FindingsCount, in.BlockingCount, in.Launcher, in.Model),
		CreatedAt:    in.CreatedAt,
		ExpiresAt:    in.CreatedAt.Add(CardTTL),
		Resumable:    true,
		NoHandBack:   true,
		Questions: []proto.Question{{
			Question: FormatFallbackMarkdown(in),
			Header:   T(lang, "review_complete"),
			Options: []proto.QuestionOption{
				{Label: T(lang, "send_to_agent")},
				{Label: T(lang, "dismiss"), Action: proto.QuestionOptionDefer},
			},
		}},
		ReviewReport:        in.Findings,
		ReviewCount:         in.FindingsCount,
		ReviewBlockingCount: in.BlockingCount,
		ReviewerSessionID:   string(in.ReviewerSessionID),
		ReviewerLauncher:    in.Launcher,
		ReviewerModel:       in.Model,
	}
}

// ClassifyAnswer maps an incoming Resolution on a session-review card to AnswerSend, AnswerDismiss, or "".
func ClassifyAnswer(ix proto.Interaction, r proto.Resolution) string {
	if r.Dismiss || r.Cancel || r.Action == AnswerDismiss {
		return AnswerDismiss
	}
	if r.Action == AnswerSend {
		return AnswerSend
	}
	if len(ix.Questions) == 1 {
		q := ix.Questions[0]
		answer := r.Answers[q.Question]
		for _, option := range q.Options {
			if option.Label != answer {
				continue
			}
			if option.Action == proto.QuestionOptionDefer {
				return AnswerDismiss
			}
			return AnswerSend
		}
	}
	return ""
}
