package transcript

import (
	"errors"
	"regexp"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	shareUserInputInclude = iota
	shareUserInputSkip
	shareUserInputInterrupt
	shareUserInputOmit
)

type shareUserInputResult struct {
	outcome   int
	text      string
	reason    string
	omissions []string
}

var (
	shareAgyUserRequestRe         = lazyre.New(`(?s)<USER_REQUEST>\s*(.*?)\s*</USER_REQUEST>`)
	shareAgyContextLabelRe        = lazyre.New(`(?m)^Content of persona-context://[^\s<>]+:\r?\n`)
	shareSystemReminderRe         = lazyre.New(`(?s)<system-reminder>.*?</system-reminder>`)
	shareSideConversationMarkerRe = lazyre.New(`<persona-side-conversation\s*/>`)
	shareContextPairTokenRe       = lazyre.New(`(?s)<` + compat.ContextPattern() + `(?:\s+[^<>]*)?/?>|</` + compat.ContextPattern() + `\s*>`)
	shareContextDanglingRe        = lazyre.New(`</?` + compat.ContextPattern() + `(?:\s+[^<>]*)?$`)
	shareFilePairTokenRe          = lazyre.New(`(?s)<` + compat.FilePattern() + `(?:\s+[^<>]*)?/?>|</` + compat.FilePattern() + `\s*>`)
	shareFileDanglingRe           = lazyre.New(`</?` + compat.FilePattern() + `(?:\s+[^<>]*)?$`)
	shareFileStripRe              = lazyre.New(`(?s)<` + compat.FilePattern() + `\b[^>]*?/?>(?:\s*</` + compat.FilePattern() + `>)?`)
	shareViewErrPairTokenRe       = lazyre.New(`(?s)<persona-view-errors(?:\s+[^<>]*)?/?>|</persona-view-errors\s*>`)
	shareViewErrDanglingRe        = lazyre.New(`</?persona-view-errors(?:\s+[^<>]*)?$`)
	shareImagesPairTokenRe        = lazyre.New(`(?s)<attached_images(?:\s+[^<>]*)?/?>|</attached_images\s*>`)
	shareImagesDanglingRe         = lazyre.New(`</?attached_images(?:\s+[^<>]*)?$`)
	shareImagesStripRe            = lazyre.New(`(?s)<attached_images>.*?</attached_images>`)
	shareImageNumStripRe          = lazyre.New(`\[Image #\d+\]\s?`)
	sharePastedCloseStripRe       = lazyre.New(`</[\\/]*pasted_content(?:\s+id="[^"]*")?\s*>`)
)

func shareBalancedTags(s string, tokRe, danglingRe *regexp.Regexp) bool {
	if danglingRe.MatchString(s) {
		return false
	}
	depth := 0
	for _, loc := range tokRe.FindAllStringIndex(s, -1) {
		tok := s[loc[0]:loc[1]]
		if strings.HasPrefix(tok, "</") {
			depth--
			if depth < 0 {
				return false
			}
			continue
		}
		if strings.HasSuffix(tok, "/>") {
			continue
		}
		depth++
	}
	return depth == 0
}

func shareHasUnclosedStructuralTag(s string) bool {
	if strings.Contains(s, "-context") && !shareBalancedTags(s, shareContextPairTokenRe.Regexp(), shareContextDanglingRe.Regexp()) {
		return true
	}
	if strings.Contains(s, "-file") && !shareBalancedTags(s, shareFilePairTokenRe.Regexp(), shareFileDanglingRe.Regexp()) {
		return true
	}
	if strings.Contains(s, "persona-view-errors") && !shareBalancedTags(s, shareViewErrPairTokenRe.Regexp(), shareViewErrDanglingRe.Regexp()) {
		return true
	}
	if strings.Contains(s, "attached_images") && !shareBalancedTags(s, shareImagesPairTokenRe.Regexp(), shareImagesDanglingRe.Regexp()) {
		return true
	}
	return false
}

func isShareLocalCLICommand(trimmed string) bool {
	return strings.HasPrefix(trimmed, "<command-name>") ||
		strings.HasPrefix(trimmed, "<command-message>") ||
		strings.HasPrefix(trimmed, "<local-command-stdout>") ||
		strings.HasPrefix(trimmed, "<local-command-stderr>") ||
		strings.HasPrefix(trimmed, "<bash-input>") ||
		strings.HasPrefix(trimmed, "<bash-stdout>") ||
		strings.HasPrefix(trimmed, "<bash-stderr>")
}

func shareAutomatedUserInputOmission(trimmed string) (string, bool) {
	if strings.HasPrefix(trimmed, "<CONTEXT_SUMMARY>") {
		return "compaction_summary", true
	}
	if strings.HasPrefix(trimmed, "<task-notification>") ||
		strings.HasPrefix(trimmed, queuedNoticePrefix) ||
		prompts.IsSuperviseRound(trimmed) {
		return "unattended_turn", true
	}
	if _, ok := codexHeartbeatPrompt(trimmed); ok {
		return "unattended_turn", true
	}
	if strings.Contains(trimmed, "<persona-approval-result") || strings.Contains(trimmed, "<persona-action") {
		return "card_or_approval", true
	}
	return "", false
}

// classifyAndCleanShareUserInput classifies a native runtime user input record,
// omits genuinely automated non-conversational inputs (compaction summaries,
// task notifications, queued notices, supervision rounds, heartbeats, and
// approval/action cards), unwraps relayed requester envelopes (cross-session,
// teammate, and Paseo agent-message) into ordinary user messages, strips
// Persona model-context envelopes, and redacts credentials before clipping.
func classifyAndCleanShareUserInput(raw string, isAgy bool) shareUserInputResult {
	s := raw
	if isAgy {
		if m := shareAgyUserRequestRe.FindStringSubmatch(s); m != nil {
			s = m[1]
		}
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return shareUserInputResult{outcome: shareUserInputSkip}
	}
	if trimmed == "[Request interrupted by user]" || trimmed == "[Request interrupted by user for tool use]" {
		return shareUserInputResult{outcome: shareUserInputInterrupt}
	}

	s = dropTagged(caveatRe, "<local-command-caveat>", s)
	s = dropTagged(shareSystemReminderRe, "<system-reminder>", s)
	trimmed = strings.TrimSpace(s)
	if trimmed == "" || isShareLocalCLICommand(trimmed) {
		return shareUserInputResult{outcome: shareUserInputSkip}
	}

	if reason, ok := shareAutomatedUserInputOmission(trimmed); ok {
		return shareUserInputResult{outcome: shareUserInputOmit, reason: reason}
	}

	var strippedOmissions []string
	if envelopes := paseoEnvelopes(trimmed); len(envelopes) > 0 {
		var bodies []string
		for _, env := range envelopes {
			switch env.kind {
			case "user-message", "agent-message":
				if body := strings.TrimSpace(env.body); body != "" {
					bodies = append(bodies, body)
				}
			default:
				strippedOmissions = append(strippedOmissions, "unattended_turn")
			}
		}
		if len(bodies) == 0 {
			if len(strippedOmissions) > 0 {
				return shareUserInputResult{outcome: shareUserInputOmit, reason: "unattended_turn"}
			}
			return shareUserInputResult{outcome: shareUserInputSkip}
		}
		s = strings.Join(bodies, "\n\n")
		trimmed = strings.TrimSpace(s)
	}
	if from, body, ok := CrossSession(trimmed); ok {
		if from == PersonaPeer {
			// A Persona-signed envelope carries either the owner head (the
			// owner's own words) or the relay head (someone else's words,
			// #25840). Relay content is not the owner's input (#25848).
			attribution := classifyPersonaPeerBody(body)
			if attribution.relay {
				return shareUserInputResult{outcome: shareUserInputOmit, reason: "relayed_turn"}
			}
			body = attribution.words
		}
		s = strings.TrimSpace(body)
		trimmed = s
		if trimmed == "" {
			return shareUserInputResult{outcome: shareUserInputSkip}
		}
	} else if m := teammateRe.FindStringSubmatch(trimmed); m != nil {
		s = strings.TrimSpace(m[2])
		trimmed = s
		if trimmed == "" {
			return shareUserInputResult{outcome: shareUserInputSkip}
		}
	}

	if reason, ok := shareAutomatedUserInputOmission(trimmed); ok {
		return shareUserInputResult{outcome: shareUserInputOmit, reason: reason}
	}

	// Fail closed on unclosed/truncated Persona structural envelopes rather than leaking context.
	if shareHasUnclosedStructuralTag(s) {
		return shareUserInputResult{outcome: shareUserInputOmit, reason: "component_incomplete"}
	}

	if strings.Contains(s, "<persona-view-errors") {
		replaced := ViewErrorsRe.Regexp().ReplaceAllString(s, "")
		if replaced != s {
			strippedOmissions = append(strippedOmissions, "context_snapshot")
			s = replaced
		}
	}
	if blocks := compat.FindContextBlocks(s); len(blocks) > 0 {
		var out strings.Builder
		out.Grow(len(s))
		prev := 0
		for _, b := range blocks {
			if b.Start() < prev {
				continue
			}
			before := s[prev:b.Start()]
			if isAgy && strings.Contains(before, "persona-context://") {
				if loc := shareAgyContextLabelRe.FindAllStringIndex(before, -1); len(loc) > 0 && loc[len(loc)-1][1] == len(before) {
					before = before[:loc[len(loc)-1][0]]
				}
			}
			out.WriteString(before)
			attrs := strings.TrimSpace(b.Attrs())
			if attrs == "" ||
				strings.Contains(attrs, `kind="side-conversation"`) ||
				strings.Contains(attrs, `kind='side-conversation'`) ||
				strings.Contains(attrs, `kind="message-source"`) ||
				strings.Contains(attrs, `kind='message-source'`) ||
				prompts.ParseRelaySource(s[b.Start():b.End()]) != nil {
				strippedOmissions = append(strippedOmissions, "context_snapshot")
			} else {
				strippedOmissions = append(strippedOmissions, "forwarded_content")
			}
			end := b.End()
			for end < len(s) && (s[end] == ' ' || s[end] == '\t' || s[end] == '\n' || s[end] == '\r') {
				end++
			}
			prev = end
		}
		out.WriteString(s[prev:])
		s = out.String()
	}
	s = dropTagged(shareSideConversationMarkerRe, "<persona-side-conversation", s)
	if replaced := shareFileStripRe.Regexp().ReplaceAllString(s, ""); replaced != s {
		strippedOmissions = append(strippedOmissions, "forwarded_content")
		s = replaced
	}
	if replaced := shareImagesStripRe.Regexp().ReplaceAllString(s, ""); replaced != s {
		strippedOmissions = append(strippedOmissions, "forwarded_content")
		s = replaced
	}
	if replaced := shareImageNumStripRe.Regexp().ReplaceAllString(s, ""); replaced != s {
		strippedOmissions = append(strippedOmissions, "forwarded_content")
		s = replaced
	}

	s = dropTagged(pastedRe, "pasted_content", s)
	s = dropTagged(sharePastedCloseStripRe, "pasted_content", s)
	s = WithoutInlineReferenceAnchors(s)
	s = strings.TrimSpace(s)
	if s == "" {
		if len(strippedOmissions) > 0 {
			return shareUserInputResult{outcome: shareUserInputOmit, reason: strippedOmissions[0]}
		}
		return shareUserInputResult{outcome: shareUserInputSkip}
	}

	clean, err := SanitizeShareText(s)
	if err != nil {
		return shareUserInputResult{outcome: shareUserInputOmit, reason: "component_limit"}
	}
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return shareUserInputResult{outcome: shareUserInputSkip}
	}
	return shareUserInputResult{
		outcome:   shareUserInputInclude,
		text:      ShareDisplayText(clean),
		omissions: strippedOmissions,
	}
}

func shareArgSanitizeOmission(err error) string {
	if errors.Is(err, ErrShareComponentLimit) {
		return "component_limit"
	}
	return "component_incomplete"
}
