package ownerstyle

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	outboundTonePurpose       = "inbox.triage"
	outboundToneOperation     = "outbound_tone_adapt"
	maxOutboundToneBodyBytes  = 32 << 10 // generous JSON envelope around the 16 KiB text bound
	maxOutboundToneRunes      = 8000
	maxOutboundToneOwnerRunes = 80
	outboundToneMinMaxTokens  = 512
	outboundToneCapMaxTokens  = 12288       // enough headroom for long CJK drafts (up to ~5,333 CJK chars) under BoundOutput
	maxOutboundToneInFlight   = 6           // non-blocking cap protecting shared inbox.triage capacity & M4b breaker
	outboundToneCardTag       = "tone-card" // the tag of the tone card's block in the system prompt (prompts/tone/card.md)
)

var (
	// outboundToneTimeout bounds a single interactive tone-adaptation model call.
	// Variable so tests can tighten it deterministically without sleeping.
	outboundToneTimeout = 15 * time.Second

	errOutboundToneInvalidRequest  = i18n.Err("assistant-outbound.tone_adapt_invalid_request")
	errOutboundToneSameIdentity    = i18n.Err("assistant-outbound.tone_adapt_same_identity")
	errOutboundToneUnavailable     = i18n.Err("assistant-outbound.tone_adapt_unavailable")
	errOutboundToneInvariantFailed = i18n.Err("assistant-outbound.tone_adapt_invariant_failed")

	// CommonMark fenced code block openers: 0-3 leading spaces, >=3 backticks (info string without backticks)
	// or >=3 tildes (arbitrary info string).
	toneBacktickFenceRe = lazyre.New("^ {0,3}(`{3,})([^`]*)$")
	toneTildeFenceRe    = lazyre.New("^ {0,3}(~{3,})(.*)$")
	toneAtTagSpanRe     = lazyre.New(`(?is)<at(?:\s[^>]*)?>.*?</at>`)
	toneEmailAddressRe  = lazyre.New(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
)

type outboundToneChatModel interface {
	Chat(ctx context.Context, req ai.Request) (ai.Reply, error)
}

// outboundToneLimiter provides a zero-value-safe non-blocking concurrency semaphore.
type outboundToneLimiter struct {
	mu  sync.Mutex
	sem chan struct{}
	cap int // 0 uses maxOutboundToneInFlight; tests may override
}

func (l *outboundToneLimiter) tryAcquire() bool {
	l.mu.Lock()
	if l.sem == nil {
		n := l.cap
		if n <= 0 {
			n = maxOutboundToneInFlight
		}
		l.sem = make(chan struct{}, n)
	}
	sem := l.sem
	l.mu.Unlock()
	select {
	case sem <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *outboundToneLimiter) release() {
	l.mu.Lock()
	sem := l.sem
	l.mu.Unlock()
	if sem != nil {
		<-sem
	}
}

func normalizeOutboundToneIdentity(raw string) (connectorwire.OutboundIdentity, bool) {
	switch strings.TrimSpace(raw) {
	case string(connectorwire.OutboundIdentityBot):
		return connectorwire.OutboundIdentityBot, true
	case string(connectorwire.OutboundIdentityUser), "self":
		return connectorwire.OutboundIdentityUser, true
	default:
		return "", false
	}
}

func normalizeOutboundToneLocale(raw string) (i18n.Lang, bool) {
	switch strings.TrimSpace(raw) {
	case "":
		return "", true
	case "en":
		return i18n.Lang("en"), true
	case "zh-Hans":
		return i18n.Lang("zh-Hans"), true
	case "ja":
		return i18n.Lang("ja"), true
	default:
		return "", false
	}
}

func outboundTonePromptLanguage(l i18n.Lang) string {
	switch l {
	case "zh-Hans":
		return "Simplified Chinese"
	case "ja":
		return "Japanese"
	case "en":
		return "English"
	default:
		return ""
	}
}

func newOutboundToneDraftTag(draft string, samples []string, profile string, extra ...string) string {
	combined := make([]string, 0, len(samples)+len(extra)+2)
	combined = append(combined, draft, profile)
	combined = append(combined, samples...)
	combined = append(combined, extra...)
	return newIsolatedStyleNonceTag("draft_", nil, combined)
}

func (c *Component) resolveOutboundToneModel(ctx context.Context) (outboundToneChatModel, error) {
	if c.toneAdaptModel != nil {
		return c.toneAdaptModel, nil
	}
	client, cfg, err := c.host.Models().ResolveDirectPurposeClientFailFast(ctx, outboundTonePurpose, outboundToneOperation)
	if err != nil {
		return nil, err
	}
	if client == nil || !cfg.Configured() || cfg.RunLauncher != "" {
		return nil, nil
	}
	return client, nil
}

func outboundToneMaxTokens(origRunes int) int {
	n := origRunes*2 + 256
	if n < outboundToneMinMaxTokens {
		return outboundToneMinMaxTokens
	}
	if n > outboundToneCapMaxTokens {
		return outboundToneCapMaxTokens
	}
	return n
}

func validateOutboundToneConversation(source string, conv assistantwire.OutboundConversationID) (string, string, bool) {
	if source == "" && conv == "" {
		return "", "", true
	}
	if source == "" || conv == "" {
		return "", "", false
	}
	rawConv := string(conv)
	if !outboundvoice.ValidOutboundChannel(source) || !outboundvoice.ValidOutboundTarget(rawConv) {
		return "", "", false
	}
	if strings.HasPrefix(rawConv, "larkcli:chat:") && outboundvoice.MessageTarget(rawConv) == "" {
		return "", "", false
	}
	if strings.HasPrefix(rawConv, "chat:") {
		if _, ok := outboundvoice.LarkChatFeed(rawConv); !ok {
			return "", "", false
		}
	}
	return source, rawConv, true
}

func formatOutboundToneUserPrompt(draftTag, draft, styleTag string, styleSamples []string, profileTag, styleProfile string) string {
	draftBlock := "<" + draftTag + ">\n" + draft + "\n</" + draftTag + ">"
	hasSamples := styleTag != "" && len(styleSamples) > 0
	hasProfile := profileTag != "" && styleProfile != ""
	if !hasSamples && !hasProfile {
		return draftBlock
	}
	var b strings.Builder
	if hasSamples {
		b.WriteString("<")
		b.WriteString(styleTag)
		b.WriteString(">\n")
		for _, sample := range styleSamples {
			b.WriteString("- ")
			b.WriteString(prompts.StyleSampleBody(sample, styleTag, profileTag, draftTag))
			b.WriteByte('\n')
		}
		b.WriteString("</")
		b.WriteString(styleTag)
		b.WriteString(">\n\n")
	}
	if hasProfile {
		b.WriteString("<")
		b.WriteString(profileTag)
		b.WriteString(">\n- ")
		b.WriteString(prompts.StyleSampleBody(styleProfile, styleTag, profileTag, draftTag))
		b.WriteString("\n</")
		b.WriteString(profileTag)
		b.WriteString(">\n\n")
	}
	b.WriteString(draftBlock)
	return b.String()
}

func (c *Component) Routes() {
	c.host.Handle(assistantwire.RouteOutboundAdaptTone, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.OwnFullDevice(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		var req assistantwire.OutboundToneAdaptRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOutboundToneBodyBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneInvalidRequest)
			return
		}
		var trailing any
		if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneInvalidRequest)
			return
		}
		if !utf8.ValidString(req.Text) || strings.TrimSpace(req.Text) == "" ||
			len(req.Text) > outboundtext.MaxMessageBytes || utf8.RuneCountInString(req.Text) > maxOutboundToneRunes {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneInvalidRequest)
			return
		}
		fromID, okFrom := normalizeOutboundToneIdentity(req.FromIdentity)
		toID, okTo := normalizeOutboundToneIdentity(req.ToIdentity)
		if !okFrom || !okTo {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneInvalidRequest)
			return
		}
		if fromID == toID {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneSameIdentity)
			return
		}
		locale, okLocale := normalizeOutboundToneLocale(req.Locale)
		if !okLocale {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneInvalidRequest)
			return
		}
		convSource, convID, okConv := validateOutboundToneConversation(req.Source, req.ConversationID)
		if !okConv {
			apierr.WriteCode(w, http.StatusBadRequest, assistantwire.CodeToneAdaptInvalidRequest, errOutboundToneInvalidRequest)
			return
		}

		// Fail-fast under concurrency pressure BEFORE hello/KB/sent_as_user lookups or touching
		// upstream / shared M4b circuit-breaker probe state.
		if !c.toneAdaptLimiter.tryAcquire() {
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeToneAdaptUnavailable, errOutboundToneUnavailable)
			return
		}
		defer c.toneAdaptLimiter.release()

		ctx := r.Context()
		// Fetch hello, style samples, and render the prompt BEFORE resolving the model
		// (which may acquire a half-open circuit-breaker probe), avoiding extra RPCs under a probe.
		hello := c.host.Hello(ctx)
		if locale == "" {
			locale = i18n.OfWriter(w)
			if locale == "" {
				locale = i18n.Lang(hello.Locale).Or(i18n.Default)
			}
		}

		// Owner display name is strictly derived on the server (never from client input).
		ownerName := outboundtext.SanitizeDisplay(strings.TrimSpace(hello.Owner), maxOutboundToneOwnerRunes)
		direction := "user_to_bot"
		if fromID == connectorwire.OutboundIdentityBot && toID == connectorwire.OutboundIdentityUser {
			direction = "bot_to_user"
		}
		if cleaned, ok := outboundvoice.TryShortCleanNoOp(req.Text, direction, ownerName); ok {
			apierr.WriteJSON(w, assistantwire.OutboundToneAdaptResponse{Text: cleaned})
			return
		}
		var styleGuidance Guidance
		if direction == "bot_to_user" && convSource != "" && convID != "" {
			target := NormalizeTarget(convSource, convID)
			target.TargetLang = outboundvoice.InferTargetLang(req.Text)
			target.Surface = assistantwire.ToneSurfaceToneAdapt
			styleGuidance = c.GuidanceForTarget(ctx, target, nil, false)
		} else if direction == "bot_to_user" {
			// No conversation (the web sends none): only a card bound to the surface itself can apply.
			styleGuidance = c.toneCard(ctx, assistantwire.TonePlace{Surface: assistantwire.ToneSurfaceToneAdapt}, false)
		}
		toneCard := styleGuidance.Card
		draftTag := newOutboundToneDraftTag(req.Text, styleGuidance.Samples, styleGuidance.Profile, toneCard)
		var styleSamplesTag string
		var styleProfileTag string
		if len(styleGuidance.Samples) > 0 {
			styleSamplesTag = newOutboundToneStyleTag(draftTag, req.Text, styleGuidance.Samples, styleGuidance.Profile, toneCard)
		}
		if styleGuidance.Profile != "" {
			styleProfileTag = newOutboundToneStyleProfileTag(draftTag, styleSamplesTag, req.Text, styleGuidance.Samples, styleGuidance.Profile, toneCard)
		}
		systemPrompt := prompts.RenderAssistantOutboundToneAdapt(prompts.AssistantOutboundToneAdapt{
			Direction:       direction,
			OwnerName:       ownerName,
			Language:        outboundTonePromptLanguage(locale),
			DraftTag:        draftTag,
			StyleSamplesTag: styleSamplesTag,
			StyleProfileTag: styleProfileTag,
			ToneCard:        toneCard,
		})
		userPrompt := formatOutboundToneUserPrompt(draftTag, req.Text, styleSamplesTag, styleGuidance.Samples, styleProfileTag, styleGuidance.Profile)

		model, err := c.resolveOutboundToneModel(ctx)
		if err != nil {
			if errors.Is(err, models.ErrPurposeCircuitOpen) {
				c.host.Logf("outbound_tone_adapt: purpose=%q circuit open (fail-fast)", outboundTonePurpose)
			} else {
				c.host.Logf("outbound_tone_adapt: resolve model: %v", err)
			}
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeToneAdaptUnavailable, errOutboundToneUnavailable)
			return
		}
		if model == nil {
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeToneAdaptUnavailable, errOutboundToneUnavailable)
			return
		}

		callCtx, cancel := context.WithTimeout(ctx, outboundToneTimeout)
		defer cancel()

		reply, err := model.Chat(callCtx, ai.Request{
			System:          systemPrompt,
			Messages:        []ai.Message{{Role: ai.RoleUser, Content: userPrompt}},
			MaxTokens:       outboundToneMaxTokens(utf8.RuneCountInString(req.Text)),
			BoundOutput:     true,
			DisableThinking: true,
		})
		if err != nil {
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				// Caller aborted the request; write 503 cleanly without noise.
				apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeToneAdaptUnavailable, errOutboundToneUnavailable)
				return
			}
			c.host.Logf("outbound_tone_adapt: model error: %s", ai.LogReason(err))
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeToneAdaptUnavailable, errOutboundToneUnavailable)
			return
		}
		if reply.Truncated {
			apierr.WriteCode(w, http.StatusUnprocessableEntity, assistantwire.CodeToneAdaptInvariantFailed, errOutboundToneInvariantFailed)
			return
		}

		cleaned, ok := validateAdaptedOutboundTone(req.Text, reply.Text, ownerName, draftTag, styleSamplesTag, styleProfileTag, toneCard != "")
		if !ok {
			apierr.WriteCode(w, http.StatusUnprocessableEntity, assistantwire.CodeToneAdaptInvariantFailed, errOutboundToneInvariantFailed)
			return
		}
		c.adapted(cleaned, styleGuidance.Tone, time.Now()) // a send of it names the card it was written with (adapted.go)
		apierr.WriteJSON(w, assistantwire.OutboundToneAdaptResponse{Text: cleaned})
	})
}

// ---- Deterministic sanitization & invariant verification guard ----

type outboundToneInvariants struct {
	fencedBlocks map[string]int
	inlineCode   map[string]int
	atTags       map[string]int
	urls         map[string]int
	emails       map[string]int
	mentions     map[string]int
	numTokens    map[string]int
	rawAtCount   int
}

func (a outboundToneInvariants) equal(b outboundToneInvariants) bool {
	return a.rawAtCount == b.rawAtCount &&
		stringCountsEqual(a.fencedBlocks, b.fencedBlocks) &&
		stringCountsEqual(a.inlineCode, b.inlineCode) &&
		stringCountsEqual(a.atTags, b.atTags) &&
		stringCountsEqual(a.urls, b.urls) &&
		stringCountsEqual(a.emails, b.emails) &&
		stringCountsEqual(a.mentions, b.mentions) &&
		stringCountsEqual(a.numTokens, b.numTokens)
}

func stringCountsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func normalizeToneNewlines(s string) string   { return outboundvoice.NormalizeToneNewlines(s) }
func stripUnsafeToneControls(s string) string { return outboundvoice.StripUnsafeToneControls(s) }

func matchToneFenceOpen(line string) (fence string, ok bool) {
	if m := toneBacktickFenceRe.FindStringSubmatch(line); m != nil {
		return m[1], true
	}
	if m := toneTildeFenceRe.FindStringSubmatch(line); m != nil {
		return m[1], true
	}
	return "", false
}

func StartsWithToneFence(s string) bool {
	trimmed := strings.TrimSpace(normalizeToneNewlines(s))
	if trimmed == "" {
		return false
	}
	firstLine, _, _ := strings.Cut(trimmed, "\n")
	_, ok := matchToneFenceOpen(firstLine)
	return ok
}

func isMatchingToneFenceClose(line string, ch byte, minLen int) bool {
	// CommonMark allows 0-3 leading spaces and trailing spaces/tabs on closing fences.
	leading := 0
	for leading < len(line) && leading < 3 && line[leading] == ' ' {
		leading++
	}
	trimmed := strings.TrimRight(line[leading:], " \t")
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

// stripOuterCodeFence removes a single outer markdown code fence that an LLM
// mistakenly wrapped around its entire reply, only when the original draft did
// not begin with a fence and unwrapping restores the original fenced block count.
func stripOuterCodeFence(original, reply string) string {
	if StartsWithToneFence(original) {
		return reply
	}
	trimmed := strings.TrimSpace(reply)
	lines := strings.Split(trimmed, "\n")
	if len(lines) < 3 {
		return reply
	}
	fence, ok := matchToneFenceOpen(lines[0])
	if !ok {
		return reply
	}
	if !isMatchingToneFenceClose(lines[len(lines)-1], fence[0], len(fence)) {
		return reply
	}
	unwrapped := strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
	origBlocks, _ := SplitToneFencedBlocks(normalizeToneNewlines(original))
	unwrappedBlocks, _ := SplitToneFencedBlocks(unwrapped)
	if len(origBlocks) == len(unwrappedBlocks) {
		return unwrapped
	}
	return reply
}

// validateAdaptedOutboundTone sanitizes rawReply and deterministically verifies
// that all invariant tokens from original are preserved without loss, mutation,
// delimiter leakage, or fabrication. Invariants are extracted strictly from
// original (never from style samples), so any fact/number/URL/mention copied
// from style samples fails validation.
func validateAdaptedOutboundTone(original, rawReply, ownerName, draftTag, styleSamplesTag, styleProfileTag string, toneCard bool) (string, bool) {
	normOrig := normalizeToneNewlines(original)
	cleaned := stripUnsafeToneControls(normalizeToneNewlines(rawReply))
	cleaned = stripOuterCodeFence(normOrig, cleaned)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" || !utf8.ValidString(cleaned) {
		return "", false
	}
	lowerCleaned := strings.ToLower(cleaned)
	if draftTag != "" && strings.Contains(lowerCleaned, strings.ToLower(draftTag)) {
		return "", false
	}
	if styleSamplesTag != "" && strings.Contains(lowerCleaned, strings.ToLower(styleSamplesTag)) {
		return "", false
	}
	if styleProfileTag != "" && strings.Contains(lowerCleaned, strings.ToLower(styleProfileTag)) {
		return "", false
	}
	// The system prompt's tone card block: a reply that spells its tag (and a draft that did not) leaked it.
	if toneCard && strings.Contains(lowerCleaned, outboundToneCardTag) && !strings.Contains(strings.ToLower(normOrig), outboundToneCardTag) {
		return "", false
	}
	origRunes := utf8.RuneCountInString(strings.TrimSpace(normOrig))
	cleanRunes := utf8.RuneCountInString(cleaned)
	if len(cleaned) > outboundtext.MaxMessageBytes || cleanRunes > maxOutboundToneRunes {
		return "", false
	}
	maxExpanded := max(origRunes*2+120, 160)
	if cleanRunes > maxExpanded {
		return "", false
	}
	origInv := extractToneInvariants(normOrig, ownerName)
	cleanInv := extractToneInvariants(cleaned, ownerName)
	if !origInv.equal(cleanInv) {
		return "", false
	}
	return cleaned, true
}

// SplitToneFencedBlocks extracts closed fenced code blocks (``` or ~~~) and
// returns the remaining non-fenced chunks.
func SplitToneFencedBlocks(text string) (blocks []string, nonFenced []string) {
	lines := outboundtext.SplitLines(text)
	chunkStart := 0
	for i := 0; i < len(lines); {
		if fence, ok := matchToneFenceOpen(lines[i].Body); ok {
			j := i + 1
			for j < len(lines) && !isMatchingToneFenceClose(lines[j].Body, fence[0], len(fence)) {
				j++
			}
			if j < len(lines) {
				if lines[i].Start > chunkStart {
					nonFenced = append(nonFenced, text[chunkStart:lines[i].Start])
				}
				blocks = append(blocks, strings.TrimRight(text[lines[i].Start:lines[j].End], "\n"))
				chunkStart = lines[j].End
				i = j + 1
				continue
			}
		}
		i++
	}
	if chunkStart < len(text) {
		nonFenced = append(nonFenced, text[chunkStart:])
	}
	return blocks, nonFenced
}

func extractToneInvariants(text, ownerName string) outboundToneInvariants {
	inv := outboundToneInvariants{
		fencedBlocks: map[string]int{},
		inlineCode:   map[string]int{},
		atTags:       map[string]int{},
		urls:         map[string]int{},
		emails:       map[string]int{},
		mentions:     map[string]int{},
		numTokens:    map[string]int{},
	}
	blocks, nonFenced := SplitToneFencedBlocks(text)
	for _, b := range blocks {
		inv.fencedBlocks[b]++
	}
	ownerNorm := strings.TrimSpace(normalizeToneSymbols(ownerName))
	ownerMaskEnabled := ownerNorm != "" && stringContainsDigit(ownerNorm) && ContainsLetter(ownerNorm)

	for _, chunk := range nonFenced {
		prose := scanToneChunkSpans(chunk, &inv)
		for _, p := range prose {
			extractToneProseInvariants(p, ownerNorm, ownerMaskEnabled, &inv)
		}
	}
	return inv
}

// scanToneChunkSpans extracts inline backtick code spans, <at ...>...</at> tags,
// Markdown links, and bare HTTP(S) URLs from a non-fenced chunk, returning only
// the remaining prose segments for email, @mention, and numeric/ID scanning.
func scanToneChunkSpans(s string, inv *outboundToneInvariants) []string {
	var prose []string
	proseStart := 0
	flushProse := func(end int) {
		if end > proseStart {
			seg := s[proseStart:end]
			prose = append(prose, seg)
			inv.rawAtCount += len(outboundtext.RawAtTagRe.FindAllStringIndex(seg, -1))
		}
	}

	for i := 0; i < len(s); {
		// 1. Inline backtick code span (single or multi-backtick, single line).
		if s[i] == '`' {
			ticks := 0
			for i+ticks < len(s) && s[i+ticks] == '`' {
				ticks++
			}
			lineEnd := strings.IndexByte(s[i+ticks:], '\n')
			limit := len(s)
			if lineEnd >= 0 {
				limit = i + ticks + lineEnd
			}
			closeAt := findMatchingBackticks(s, i+ticks, limit, ticks)
			if closeAt > i+ticks {
				flushProse(i)
				inv.inlineCode[s[i:closeAt+ticks]]++
				i = closeAt + ticks
				proseStart = i
				continue
			}
			i += ticks
			continue
		}

		// 2. <at ...>...</at> XML mention tags.
		if s[i] == '<' && (len(s)-i >= 3) && (s[i+1] == 'a' || s[i+1] == 'A') && (s[i+2] == 't' || s[i+2] == 'T') {
			if loc := toneAtTagSpanRe.FindStringIndex(s[i:]); loc != nil && loc[0] == 0 {
				flushProse(i)
				tag := s[i : i+loc[1]]
				inv.atTags[tag]++
				inv.rawAtCount += len(outboundtext.RawAtTagRe.FindAllStringIndex(tag, -1))
				i += loc[1]
				proseStart = i
				continue
			}
		}

		// 3. Markdown link [label](https://...) — keep label in prose and pin the exact URL
		// inside parentheses without trimming trailing punctuation.
		if s[i] == '[' {
			if labelEnd, urlStart, urlEnd, ok := matchMarkdownHTTPURL(s, i); ok {
				flushProse(i)
				label := s[i+1 : labelEnd]
				if label != "" {
					prose = append(prose, scanToneChunkSpans(label, inv)...)
				}
				if rawURL := s[urlStart:urlEnd]; rawURL != "" {
					inv.urls[rawURL]++
				}
				i = urlEnd + 1 // past ')'
				proseStart = i
				continue
			}
		}

		// 4. Bare HTTP(S) URL.
		if (s[i] == 'h' || s[i] == 'H') && hasHTTPPrefix(s[i:]) {
			end := scanBareURL(s, i)
			if rawURL := trimURLTrailingPunct(s[i:end]); rawURL != "" {
				flushProse(i)
				inv.urls[rawURL]++
				i = i + len(rawURL)
				proseStart = i
				continue
			}
		}

		i++
	}
	flushProse(len(s))
	return prose
}

func findMatchingBackticks(s string, start, limit, ticks int) int {
	for j := start; j < limit; {
		if s[j] != '`' {
			j++
			continue
		}
		run := 0
		for j+run < limit && s[j+run] == '`' {
			run++
		}
		if run == ticks {
			return j
		}
		j += run
	}
	return -1
}

func hasHTTPPrefix(s string) bool {
	if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		return true
	}
	return len(s) >= 7 && strings.EqualFold(s[:7], "http://")
}

func matchMarkdownHTTPURL(s string, start int) (labelEnd, urlStart, urlEnd int, ok bool) {
	// Find closing ']' on the same line without nested '['.
	i := start + 1
	for i < len(s) && s[i] != ']' && s[i] != '\n' {
		if s[i] == '[' {
			return 0, 0, 0, false
		}
		i++
	}
	if i >= len(s) || s[i] != ']' || i+1 >= len(s) || s[i+1] != '(' {
		return 0, 0, 0, false
	}
	uStart := i + 2
	if !hasHTTPPrefix(s[uStart:]) {
		return 0, 0, 0, false
	}
	depth := 1
	j := uStart
	for j < len(s) {
		r, size := utf8.DecodeRuneInString(s[j:])
		if unicode.IsSpace(r) || r == '<' || r == '>' || r == '"' {
			return 0, 0, 0, false
		}
		if r == '(' {
			depth++
		} else if r == ')' {
			depth--
			if depth == 0 {
				return i, uStart, j, j > uStart
			}
		}
		j += size
	}
	return 0, 0, 0, false
}

func isFullwidthURLStopRune(r rune) bool {
	switch r {
	case '，', '。', '！', '？', '、', '；', '：', '“', '”', '‘', '’', '（', '）', '【', '】', '《', '》', '「', '」', '『', '』', '·', '—', '…', '\u3000':
		return true
	}
	return false
}

// scanBareURL scans a bare HTTP(S) URL, keeping hosts strictly ASCII while
// permitting valid non-whitespace, non-punctuation IRI characters in the path,
// query, and fragment (e.g. https://example.com/docs/设计方案).
func scanBareURL(s string, start int) int {
	schemeLen := 7
	if len(s)-start >= 8 && strings.EqualFold(s[start:start+8], "https://") {
		schemeLen = 8
	}
	i := start + schemeLen
	inPath := false
	parens := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			r == '<' || r == '>' || r == '"' || r == '\'' || r == '`' || r == '[' || r == ']' || r == '{' || r == '}' ||
			isFullwidthURLStopRune(r) {
			break
		}
		if !inPath {
			if r == '/' || r == '?' || r == '#' {
				inPath = true
			} else if r > 0x7e {
				break
			}
		}
		if r == '(' {
			parens++
		} else if r == ')' {
			if parens == 0 {
				break
			}
			parens--
		}
		i += size
	}
	return i
}

func trimURLTrailingPunct(raw string) string {
	for len(raw) > 0 {
		last := raw[len(raw)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', '\'', '"':
			raw = raw[:len(raw)-1]
		case ')':
			if strings.Count(raw, ")") > strings.Count(raw, "(") {
				raw = raw[:len(raw)-1]
				continue
			}
			return raw
		default:
			return raw
		}
	}
	return raw
}

func extractToneProseInvariants(prose, ownerNorm string, ownerMaskEnabled bool, inv *outboundToneInvariants) {
	if prose == "" {
		return
	}
	// Mask out emails first so user@example.com is neither split as @mention nor double-counted in numTokens.
	masked := []byte(prose)
	for _, loc := range toneEmailAddressRe.FindAllStringIndex(prose, -1) {
		inv.emails[prose[loc[0]:loc[1]]]++
		for k := loc[0]; k < loc[1]; k++ {
			masked[k] = ' '
		}
	}
	rem := string(masked)

	// Extract @mentions and mask them out. ASCII/Latin mentions stop immediately at CJK
	// boundaries (e.g. "请@Alice帮Owner看下进度" -> "@Alice"), aligning with outboundtext.
	masked2 := []byte(rem)
	for i := 0; i < len(rem); {
		if rem[i] == '@' && (i == 0 || !outboundtext.IsEmailLocalChar(rem[i-1])) {
			j := i + 1
			if j < len(rem) {
				firstRune, _ := utf8.DecodeRuneInString(rem[j:])
				stopOnCJK := !outboundtext.IsCJK(firstRune)
				for j < len(rem) {
					r, size := utf8.DecodeRuneInString(rem[j:])
					if isMentionStopRune(r) || (stopOnCJK && outboundtext.IsCJK(r)) {
						break
					}
					j += size
				}
			}
			token := strings.TrimRight(rem[i:j], ".-")
			if len(token) > 1 {
				inv.mentions[token]++
				for k := i; k < i+len(token); k++ {
					masked2[k] = ' '
				}
				i += len(token)
				continue
			}
		}
		i++
	}

	// Normalize fullwidth digits/currency/percent and Unicode minus, then mask exact bounded prose
	// occurrences of digit-bearing ownerName (e.g. "Owner 2", "张三2", "Alice2") so owner self-reference
	// changes never cause false positives while unrelated numbers remain strictly protected.
	numProse := normalizeToneSymbols(string(masked2))
	if ownerMaskEnabled {
		numProse = maskBoundedOwnerName(numProse, ownerNorm)
	}
	extractToneNumericTokens(numProse, inv.numTokens)
}

func asciiLowerPreserveBytes(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// maskBoundedOwnerName replaces exact prose occurrences of ownerNorm with spaces
// while respecting ASCII alphanumeric boundaries on both ends (so "Owner 2" never
// matches inside "Owner 20" or "MyOwner 2", while "张三2这边" matches "张三2").
func maskBoundedOwnerName(prose, ownerNorm string) string {
	if ownerNorm == "" || len(prose) < len(ownerNorm) {
		return prose
	}
	lowProse := asciiLowerPreserveBytes(prose)
	lowOwner := asciiLowerPreserveBytes(ownerNorm)
	startsASCIIAlnum := isASCIIAlphaNum(lowOwner[0])
	endsASCIIAlnum := isASCIIAlphaNum(lowOwner[len(lowOwner)-1])

	out := []byte(prose)
	changed := false
	for off := 0; off <= len(lowProse)-len(lowOwner); {
		idx := strings.Index(lowProse[off:], lowOwner)
		if idx < 0 {
			break
		}
		pos := off + idx
		end := pos + len(lowOwner)
		leftOK := !startsASCIIAlnum || pos == 0 || !isASCIIAlphaNum(lowProse[pos-1])
		rightOK := !endsASCIIAlnum || end == len(lowProse) || (!isASCIIAlphaNum(lowProse[end]) && !(lowProse[end] == '.' && end+1 < len(lowProse) && isASCIIDigit(lowProse[end+1])))
		if leftOK && rightOK {
			for k := pos; k < end; k++ {
				out[k] = ' '
			}
			changed = true
			off = end
		} else {
			off = pos + 1
		}
	}
	if !changed {
		return prose
	}
	return string(out)
}

func isMentionStopRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', ';', ':', '!', '?', '(', ')', '[', ']', '{', '}', '<', '>', '"', '\'', '/', '\\', '|', '`', '~', '@',
		'，', '。', '！', '？', '、', '；', '：', '“', '”', '‘', '’', '（', '）', '【', '】', '《', '》', '「', '」', '『', '』', '·', '—', '…':
		return true
	}
	return false
}

// normalizeToneSymbols normalizes fullwidth ASCII digits (０-９), fullwidth currency/percent
// symbols (￥, ＄, ％), and Unicode minus (− U+2212) to their canonical forms.
func normalizeToneSymbols(s string) string {
	needs := false
	for _, r := range s {
		if (r >= '０' && r <= '９') || r == '￥' || r == '＄' || r == '％' || r == '\u2212' {
			needs = true
			break
		}
	}
	if !needs {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '０' && r <= '９':
			b.WriteByte(byte('0' + (r - '０')))
		case r == '￥':
			b.WriteRune('¥')
		case r == '＄':
			b.WriteByte('$')
		case r == '％':
			b.WriteByte('%')
		case r == '\u2212':
			b.WriteByte('-')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func stringContainsDigit(s string) bool {
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= '０' && r <= '９') {
			return true
		}
	}
	return false
}

func ContainsLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func isCurrencyPrefixRune(r rune) bool {
	return r == '$' || r == '¥' || r == '€' || r == '£' || r == '#'
}

func hasDigitOrDotDigit(s string) bool {
	if s == "" {
		return false
	}
	if isASCIIDigit(s[0]) {
		return true
	}
	return s[0] == '.' && len(s) >= 2 && isASCIIDigit(s[1])
}

func extractToneNumericTokens(s string, out map[string]int) {
	for i := 0; i < len(s); {
		start := i
		hasOuterSign := false
		hasCurrency := false

		// 1. Optional leading sign (-5, +3, -$100, +$50, -.25).
		if (s[i] == '-' || s[i] == '+') && (i == 0 || !isASCIIAlphaNum(s[i-1])) {
			j := i + 1
			if j < len(s) {
				if hasDigitOrDotDigit(s[j:]) {
					hasOuterSign = true
					i = j
				} else if r, sz := utf8.DecodeRuneInString(s[j:]); isCurrencyPrefixRune(r) && j+sz < len(s) && hasDigitOrDotDigit(s[j+sz:]) {
					hasOuterSign = true
					i = j
				}
			}
		}

		// 2. Optional currency/hash prefix ($100, ¥200, #42, $-100, $.50).
		if i < len(s) {
			if r, sz := utf8.DecodeRuneInString(s[i:]); isCurrencyPrefixRune(r) {
				after := i + sz
				if after < len(s) {
					if isASCIIAlphaNum(s[after]) || (s[after] == '.' && after+1 < len(s) && isASCIIDigit(s[after+1])) {
						hasCurrency = true
						i = after
					} else if !hasOuterSign && (s[after] == '-' || s[after] == '+') && after+1 < len(s) && hasDigitOrDotDigit(s[after+1:]) {
						hasCurrency = true
						i = after + 1
					}
				}
			}
		}

		// 3. Optional leading decimal point (.5%, -.25, $.50, $-.50).
		if i < len(s) && s[i] == '.' && i+1 < len(s) && isASCIIDigit(s[i+1]) &&
			(hasOuterSign || hasCurrency || i == 0 || !isASCIIAlphaNum(s[i-1])) {
			i++
		}

		if i >= len(s) || !isASCIIAlphaNum(s[i]) {
			_, sz := utf8.DecodeRuneInString(s[start:])
			i = start + sz
			continue
		}

		// 4. Consume ASCII alphanumeric body:
		//    - '.' and ':' only continue before a digit (keeps 3.14, v1.2.3, 14:30:05 intact while
		//      preventing missing-space prose like "14:30.Owner" or "v2:I" from absorbing words).
		//    - '_', '-', '/' continue before any ASCII alnum (keeps 2026-12-02, PR-123, oc_abc123).
		//    - ',' continues for thousands groups ",ddd" not followed by another digit.
		for i < len(s) {
			if isASCIIAlphaNum(s[i]) {
				i++
				continue
			}
			if (s[i] == '.' || s[i] == ':') && i+1 < len(s) && isASCIIDigit(s[i+1]) {
				i++
				continue
			}
			if (s[i] == '_' || s[i] == '-' || s[i] == '/') && i+1 < len(s) && isASCIIAlphaNum(s[i+1]) {
				i++
				continue
			}
			if s[i] == ',' && i > start && isASCIIDigit(s[i-1]) && i+3 < len(s) &&
				isASCIIDigit(s[i+1]) && isASCIIDigit(s[i+2]) && isASCIIDigit(s[i+3]) &&
				(i+4 >= len(s) || !isASCIIDigit(s[i+4])) {
				i += 4
				continue
			}
			break
		}

		// 5. Optional trailing percent sign.
		if i < len(s) && s[i] == '%' {
			i++
		}

		tok := strings.TrimRight(s[start:i], ".,:/-")
		if tok == "" || !stringContainsDigit(tok) {
			continue
		}
		out[tok]++
	}
}
