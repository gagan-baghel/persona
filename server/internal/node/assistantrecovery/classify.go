package assistantrecovery

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
)

// Internal second error-kind entries carried alongside the session's published TurnErrorKind. The record kind is the
// agent's own classification (kinds[0] is the TurnErrorKind; "" for none) and is the whole answer on a usage limit
// when the record classified the failed turn (#3788). The model-service kind is Codex's structured proof of a
// 429/5xx even when its human-readable message contains no status.
const (
	RecordKind          = "record"
	ModelServiceFailure = "model-service"
)

var (
	// ServerErrorRe matches a 5xx status token.
	ServerErrorRe = lazyre.New(`\b5[0-9][0-9]\b`)
	// RateLimitRe matches a 429 status token.
	RateLimitRe = lazyre.New(`\b429\b`)
	// ClientErrorRe matches every 4xx but 429.
	ClientErrorRe = lazyre.New(`\b4(?:0[0-9]|1[0-9]|2[0-8]|[3-9][0-9])\b`) // every 4xx but 429
)

// SafeguardsRefusal reports whether the provider's safeguards refused the turn. Newer CLIs do not name the safeguard:
// they stop on a frontier model's refusal and tell the user to start a new session, the refused prompt being stuck in
// the resumed context.
func SafeguardsRefusal(result string) bool {
	t := strings.ToLower(result)
	return strings.Contains(t, "safeguards flagged") ||
		strings.Contains(t, "can't help with this") && strings.Contains(t, "start a new session to continue")
}

// RecoverableError is deliberately narrower than the Agents' transient-continuation rule. Only the failure classes in
// #3204 replay a request: an upstream safeguards refusal, throttling, or a 5xx. In particular, the hub's own 400s,
// authentication, model routing, usage limits and over-context requests remain the user's to fix. limitWords: the
// words may tell a usage limit, as they must when no record classified the failure. With a record, a gateway's
// "upstream account quota usage limit has been reached" 429 is an ordinary throttle another model gets past (#3788).
func RecoverableError(failed bool, result string, limitWords bool) bool {
	if !failed {
		return false
	}
	t := strings.ToLower(strings.TrimSpace(result))
	if SafeguardsRefusal(t) {
		return true // the provider's transient refusal may itself be an HTTP 400 (#3204)
	}
	if limitWords && (strings.Contains(t, "usage limit") || strings.Contains(t, "usage_limit") || strings.Contains(t, "account_quota_exhausted")) {
		return false // no record to say otherwise: a subscription reset is not an ordinary 429 retry
	}
	if ClientErrorRe.MatchString(t) {
		return false // a 400, 401, 403…: ours or the user's to fix, even when the detail mentions an upstream 5xx (#3495)
	}
	return RateLimitRe.MatchString(t) || strings.Contains(t, "rate limit") || strings.Contains(t, "rate_limit") ||
		strings.Contains(t, "too many requests") || ServerErrorRe.MatchString(t)
}

// ModelUnavailable reports whether the model asked for does not exist there, or this account cannot use it (Claude
// Code's "There's an issue with the selected model (…). It may not exist or you may not have access to it.",
// model_not_found).
func ModelUnavailable(result string) bool {
	t := strings.ToLower(result)
	return strings.Contains(t, "issue with the selected model") || strings.Contains(t, "model_not_found") ||
		strings.Contains(t, "model not found") || strings.Contains(t, "model does not exist")
}

// ModelRouteRe matches gateway model-routing rejections beyond literal model_not_found strings (matching
// assistant/models/launcher_health.go's errKindModelRoute).
var ModelRouteRe = lazyre.New(`(?i)bare claude model name|cannot be routed|no account match|model[^.\n]{0,60}(not found|not supported|not available|does not exist|unknown)|unknown model|invalid model`)

// ModelRouteUnavailable reports whether a failed turn's error says the requested model does not exist or cannot be
// routed on this launcher (model_not_found / model_route), excluding tool-search refusals and transient upstream
// outages/pool exhaustion.
func ModelRouteUnavailable(result string) bool {
	if ModelUnavailable(result) {
		return true
	}
	if assistantwire.ToolSearchRefused(result) || modelretry.AccountExhausted(result) || modelretry.UpstreamServerError(result) {
		return false
	}
	return ModelRouteRe.MatchString(result)
}

// Recoverable reports whether a failed turn is replayed, from its words and the kinds the agent's record gives
// (kinds[0] is the session's TurnErrorKind). The structured kind wins over the words (#3495): a usage limit has its own
// continuation that an immediate retry cannot spend back, and authentication, a model route or a bad request are the
// user's. Only a safeguards refusal, which may itself come as a bad request, is replayed whatever the kind.
func Recoverable(failed bool, result string, kinds []string) bool {
	if !failed {
		return false
	}
	if len(kinds) > 0 {
		switch kinds[0] {
		case proto.TurnErrorUsageLimit:
			return false
		case proto.TurnErrorUser:
			if !SafeguardsRefusal(result) {
				return false
			}
		}
	}
	return RecoverableError(failed, result, !slices.Contains(kinds, RecordKind)) ||
		slices.Contains(kinds, ModelServiceFailure)
}

// Reason classifies the failure that moved a conversation off its configured model, as the recovery marker names it.
func Reason(result string) string {
	t := strings.ToLower(strings.TrimSpace(result))
	switch {
	case SafeguardsRefusal(result):
		return proto.ModelRecoveryReasonSafeguards
	case strings.Contains(t, "model_not_found") || strings.Contains(t, "model not found") ||
		strings.Contains(t, "model does not exist") || strings.Contains(t, "issue with the selected model"):
		return proto.ModelRecoveryReasonUnavailable
	case ServerErrorRe.MatchString(t):
		return proto.ModelRecoveryReasonServer
	case RateLimitRe.MatchString(t) || strings.Contains(t, "rate limit") || strings.Contains(t, "rate_limit") ||
		strings.Contains(t, "too many requests"):
		if strings.Contains(t, "quota_exhausted") || strings.Contains(t, "quota usage limit") || strings.Contains(t, "usage limit") {
			return proto.ModelRecoveryReasonQuota
		}
		return proto.ModelRecoveryReasonRateLimit
	default:
		return proto.ModelRecoveryReasonServer
	}
}

// Explanation is the public, non-internal reason text for a recovery reason enum.
func Explanation(reason string) string {
	switch reason {
	case proto.ModelRecoveryReasonSafeguards:
		return "the model's safety classifier refused the request"
	case proto.ModelRecoveryReasonQuota:
		return "the account's quota was exhausted"
	case proto.ModelRecoveryReasonRateLimit:
		return "the model service was rate limited"
	case proto.ModelRecoveryReasonUnavailable:
		return "the model was not available on the gateway"
	default:
		return "the model service failed"
	}
}
