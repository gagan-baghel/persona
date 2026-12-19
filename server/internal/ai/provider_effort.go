package ai

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// ProviderModelCapabilities returns the declared thinking levels (AllEfforts when present, else Efforts) and
// explicit NoEffort flag for model from the provider's catalog. An unlisted model or empty list means unknown.
func ProviderModelCapabilities(models []proto.ProviderModel, model string) (efforts []string, noEffort bool) {
	for _, candidate := range models {
		if candidate.ID != model {
			continue
		}
		if candidate.NoEffort {
			return nil, true
		}
		if len(candidate.AllEfforts) > 0 {
			return slices.Clone(candidate.AllEfforts), false
		}
		if len(candidate.Efforts) > 0 {
			return slices.Clone(candidate.Efforts), false
		}
		return nil, false
	}
	return nil, false
}

// ProviderModelMaxOutputTokens returns the declared maximum output token limit for model from the provider's catalog.
// Returns 0 when the model is unlisted or declares no positive limit.
func ProviderModelMaxOutputTokens(models []proto.ProviderModel, model string) int {
	for _, candidate := range models {
		if candidate.ID != model {
			continue
		}
		if candidate.MaxOutputTokens > 0 {
			return candidate.MaxOutputTokens
		}
		return 0
	}
	return 0
}

// ProviderModelNoImageInput reports whether the provider's catalog explicitly marks model as not accepting image input
// (ImageInput != nil && !*ImageInput). Unlisted models or models with nil ImageInput return false (unknown).
func ProviderModelNoImageInput(models []proto.ProviderModel, model string) bool {
	for _, candidate := range models {
		if candidate.ID != model {
			continue
		}
		return candidate.ImageInput != nil && !*candidate.ImageInput
	}
	return false
}

// MessagesEffortForModel applies the provider's declared model capabilities on the Messages API.
// Three capability states apply when thinking-off is requested:
//  1. NoEffort == true: omit thinking and output_config.
//  2. Declared efforts non-empty: Claude models and models whose declared catalog explicitly lists off/none/disabled
//     preserve "off" (thinking.disabled, or Claude's model-specific fallback); other non-Claude models degrade to the
//     lowest declared Messages-supported level rather than thinking.disabled.
//  3. Unknown catalog (unlisted model or empty efforts with !NoEffort): preserve the requested effort so "off" sends
//     thinking.disabled and relies on the HTTP 400 strip-and-retry cache if a gateway rejects it.
func MessagesEffortForModel(models []proto.ProviderModel, model, effort string) string {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return ""
	}
	for _, candidate := range models {
		if candidate.ID != model {
			continue
		}
		if candidate.NoEffort {
			return ""
		}
		levels := candidate.Efforts
		if len(candidate.AllEfforts) > 0 {
			levels = candidate.AllEfforts
		}
		if len(levels) == 0 {
			return effort
		}
		if ChatNoThinking(effort) {
			if MessagesClaudeModel(model) || slices.ContainsFunc(levels, ChatNoThinking) {
				return effort
			}
			return MessagesLowestEffort(levels)
		}
		if slices.ContainsFunc(levels, func(v string) bool { return strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(effort)) }) {
			return effort
		}
		return ""
	}
	return effort
}

// ChatEffortForModel applies the provider's declared model capabilities without treating an empty list as a
// declaration of "no efforts" (empty currently means unknown). NoEffort is explicit and always wins. AllEfforts is
// the direct API's complete list when present; older Efforts-only entries keep off as a separate control.
func ChatEffortForModel(models []proto.ProviderModel, model, effort string) string {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return ""
	}
	for _, candidate := range models {
		if candidate.ID != model {
			continue
		}
		if candidate.NoEffort {
			return ""
		}
		levels, direct := candidate.Efforts, len(candidate.AllEfforts) > 0
		if direct {
			levels = candidate.AllEfforts
		}
		if len(levels) == 0 {
			return effort
		}
		if ChatNoThinking(effort) {
			if !direct || slices.ContainsFunc(levels, ChatNoThinking) {
				return effort
			}
			return ""
		}
		if slices.ContainsFunc(levels, func(v string) bool { return strings.EqualFold(strings.TrimSpace(v), effort) }) {
			return effort
		}
		return ""
	}
	return effort
}
