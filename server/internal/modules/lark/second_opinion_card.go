package lark

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	// secondOpinionStampMaxBytes matches workbenchStampMost so stamping never crowds a decision card near Feishu's cap.
	secondOpinionStampMaxBytes  = workbenchStampMost
	secondOpinionMaxFindings    = 5
	secondOpinionMaxUncovered   = 5
	secondOpinionWorkerTimeout  = 90 * time.Second
	secondOpinionDeliverTimeout = 15 * time.Second
	// botSecondOpinionWindow deduplicates rapid double-taps and Feishu 3s redeliveries after completion;
	// in-flight concurrency is guarded separately by turns.secondOpinionInFlight for the full review duration.
	botSecondOpinionWindow = 15 * time.Second
)

type secondOpinionClipTier struct {
	summaryCap   int
	detailCap    int
	metaCap      int
	uncoveredCap int
	maxFindings  int
	includeMeta  bool
}

var secondOpinionClipTiers = []secondOpinionClipTier{
	{summaryCap: 600, detailCap: 600, metaCap: 240, uncoveredCap: 240, maxFindings: secondOpinionMaxFindings, includeMeta: true},
	{summaryCap: 400, detailCap: 300, metaCap: 140, uncoveredCap: 180, maxFindings: secondOpinionMaxFindings, includeMeta: true},
	{summaryCap: 300, detailCap: 160, metaCap: 100, uncoveredCap: 140, maxFindings: secondOpinionMaxFindings, includeMeta: false},
	{summaryCap: 200, detailCap: 100, metaCap: 0, uncoveredCap: 120, maxFindings: 3, includeMeta: false},
	{summaryCap: 160, detailCap: 0, metaCap: 0, uncoveredCap: 100, maxFindings: 0, includeMeta: false},
}

var secondOpinionTagLangs = []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja}

// secondOpinionDecisionButton builds the callback button that requests an advisory second opinion on a pending decision.
func secondOpinionDecisionButton(l i18n.Lang, todoID string) botcard.Button {
	todoID = strings.TrimSpace(todoID)
	if todoID == "" {
		return nil
	}
	return botcard.Btn(
		i18n.T(l, "assistant-feishu_cards.second_opinion_button"),
		botcard.Default,
		map[string]any{
			"a":       "second_opinion",
			"kind":    string(assistantwire.SecondOpinionKindDecision),
			"todo_id": todoID,
		},
	)
}

// stampSecondOpinionDecisionButton appends the one-click second-opinion button to an open needs_user decision card
// when the opt-in second-opinion port is available. Non-decision, closed, verification, already-stamped, or near-budget
// cards are returned untouched.
func (s core) stampSecondOpinionDecisionButton(ctx context.Context, card *botcard.Card) *botcard.Card {
	if card == nil {
		return nil
	}
	todoID, ok := pendingDecisionCardTodoID(card)
	if !ok {
		return card
	}
	port := s.h.SecondOpinion()
	if port == nil || !port.Available(ctx) {
		return card
	}
	if len(card.JSON()) >= secondOpinionStampMaxBytes {
		return card
	}
	l := s.botLang(ctx)
	btn := secondOpinionDecisionButton(l, todoID)
	if len(btn) == 0 {
		return card
	}
	cloned := card.Clone()
	cloned.AppendToLinks(btn)
	js := cloned.JSON()
	if len(js) > maxCardJSONBytes ||
		botcard.CountComponents(cloned.Body.Elements) > botcard.MaxFeishuCardComponents ||
		botcard.ValidateCardNesting(js) != nil {
		return card
	}
	return safeCard(l, cloned, nil)
}

func pendingDecisionCardTodoID(card *botcard.Card) (string, bool) {
	if card == nil || card.Header == nil || card.Header.Template != botcard.Orange {
		return "", false
	}
	if !hasPendingDecisionHeaderTag(card.Header) {
		return "", false
	}
	var st decisionCardScan
	scanCardCallbacks(card.Body.Elements, &st)
	if st.hasSecondOpinion || st.ambiguous || st.todoID == "" {
		return "", false
	}
	return st.todoID, true
}

func hasPendingDecisionHeaderTag(h *assistantwire.BotCardHeader) bool {
	if h == nil || len(h.TextTagList) == 0 {
		return false
	}
	hasDecision := false
	for _, raw := range h.TextTagList {
		label := strings.TrimSpace(headerTagLabel(raw))
		if label == "" {
			continue
		}
		if matchesCatalogKey(label, "assistant-reports.tag_accept") {
			return false
		}
		if matchesCatalogKey(label, "assistant-reports.tag_decision") {
			hasDecision = true
		}
	}
	return hasDecision
}

func matchesCatalogKey(label, key string) bool {
	for _, l := range secondOpinionTagLangs {
		if label == i18n.T(l, key) {
			return true
		}
	}
	return false
}

func headerTagLabel(raw any) string {
	m, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	switch t := m["text"].(type) {
	case assistantwire.BotCardText:
		return t.Content
	case map[string]any:
		s, _ := t["content"].(string)
		return s
	default:
		return ""
	}
}

type decisionCardScan struct {
	todoID           string
	ambiguous        bool
	hasSecondOpinion bool
}

func scanCardCallbacks(els []any, st *decisionCardScan) {
	for _, raw := range els {
		var m map[string]any
		switch x := raw.(type) {
		case map[string]any:
			m = x
		case botcard.Button:
			m = map[string]any(x)
		default:
			continue
		}
		tag, _ := m["tag"].(string)
		if tag == "button" || tag == "overflow" {
			behs, _ := m["behaviors"].([]any)
			for _, rawBeh := range behs {
				beh, ok := rawBeh.(map[string]any)
				if !ok || beh["type"] != "callback" {
					continue
				}
				val, ok := beh["value"].(map[string]any)
				if !ok {
					continue
				}
				action, _ := val["a"].(string)
				switch action {
				case "second_opinion":
					st.hasSecondOpinion = true
				case "accept":
					id, _ := val["id"].(string)
					id = strings.TrimSpace(id)
					if id == "" {
						continue
					}
					if st.todoID == "" {
						st.todoID = id
					} else if st.todoID != id {
						st.ambiguous = true
					}
				}
			}
		}
		switch tag {
		case "column_set":
			cols, _ := m["columns"].([]any)
			for _, rawCol := range cols {
				if col, ok := rawCol.(map[string]any); ok {
					if inner, ok := col["elements"].([]any); ok {
						scanCardCallbacks(inner, st)
					}
				}
			}
		case "collapsible_panel", "form", "interactive_container":
			if inner, ok := m["elements"].([]any); ok {
				scanCardCallbacks(inner, st)
			}
		}
	}
}

func (s core) tryAcquireSecondOpinion(key string) bool {
	s.t.mu.Lock()
	defer s.t.mu.Unlock()
	if s.t.secondOpinionInFlight == nil {
		s.t.secondOpinionInFlight = map[string]bool{}
	}
	if s.t.secondOpinionInFlight[key] {
		return false
	}
	s.t.secondOpinionInFlight[key] = true
	return true
}

func (s core) releaseSecondOpinion(key string) {
	s.t.mu.Lock()
	delete(s.t.secondOpinionInFlight, key)
	s.t.mu.Unlock()
}

// secondOpinionAction handles Feishu card callbacks with {"a":"second_opinion","kind":"decision"|"plan",...}.
// It returns a toast immediately within Feishu's 3s callback budget, guards concurrent in-flight runs via
// turns.secondOpinionInFlight and short post-completion replays via pressOnce, and posts the advisory result
// card (or a classified, path-free error note) under the pressed card.
func (s core) secondOpinionAction(ctx context.Context, a *botcard.CardAction) *botcard.CardResponse {
	l := s.botLang(ctx)
	kind := assistantwire.SecondOpinionKind(strings.TrimSpace(a.Str("kind")))
	var targetID string
	req := assistantwire.SecondOpinionRequest{Kind: kind, Lang: string(l)}
	switch kind {
	case assistantwire.SecondOpinionKindDecision:
		targetID = strings.TrimSpace(a.Str("todo_id"))
		req.TodoID = wireids.TodoID(targetID)
	case assistantwire.SecondOpinionKindPlan:
		targetID = strings.TrimSpace(a.Str("plan_id"))
		req.PlanID = assistantwire.PlanID(targetID)
	default:
		return toast("info", i18n.T(l, "assistant-feishu_cards.card_expired"))
	}
	if targetID == "" {
		return toast("info", i18n.T(l, "assistant-feishu_cards.card_expired"))
	}
	port := s.h.SecondOpinion()
	if port == nil || !port.Available(ctx) {
		return toast("warning", i18n.T(l, "assistant-feishu_cards.second_opinion_not_configured"))
	}
	base := s.runBaseCtx()
	if base.Err() != nil {
		return toast("warning", i18n.T(l, "assistant-feishu_cards.second_opinion_reviewer_unavailable"))
	}

	mid := strings.TrimSpace(a.Context.MessageID)
	pressKey := "so:" + string(kind) + ":" + targetID
	if !s.tryAcquireSecondOpinion(pressKey) {
		return toast("info", i18n.T(l, "assistant-feishu_cards.second_opinion_loading"))
	}
	pressed, pressedAt := s.pressOnce(mid, pressKey, s.timing("second_opinion_window"))
	if pressed {
		s.releaseSecondOpinion(pressKey)
		return toast("info", i18n.T(l, "assistant-feishu_cards.second_opinion_loading"))
	}

	to := feishuTarget{ChatID: strings.TrimSpace(a.Context.ChatID)}
	deliverTimeout := s.timing("second_opinion_deliver_timeout")
	if deliverTimeout <= 0 {
		deliverTimeout = secondOpinionDeliverTimeout
	}
	s.t.workers.Add(1)
	go func() {
		defer s.t.workers.Done()
		defer s.releaseSecondOpinion(pressKey)
		completed := false
		defer func() {
			if !completed {
				s.releasePress(mid, pressKey, pressedAt)
			}
		}()
		if base.Err() != nil {
			return
		}
		workerCtx, cancel := context.WithTimeout(base, secondOpinionWorkerTimeout)
		res, err := port.Review(workerCtx, assistantwire.SecondOpinionCaller{FromHTTP: true}, req)
		cancel()
		if err != nil {
			s.logf("bots: second opinion (%s %s): %v", kind, targetID, err)
			if base.Err() != nil {
				return
			}
			nctx, ncancel := context.WithTimeout(base, deliverTimeout)
			defer ncancel()
			s.botNoteTo(nctx, to, mid, secondOpinionErrorMessage(l, err))
			return
		}
		if base.Err() != nil {
			return
		}
		pctx, pcancel := context.WithTimeout(base, deliverTimeout)
		openBtn := s.secondOpinionOpenButton(pctx, l, kind, targetID)
		card, fallback := secondOpinionResultCard(l, res, openBtn)
		_, postErr := s.botPostTo(pctx, to, mid, card, fallback, "")
		pcancel()
		if postErr != nil {
			s.logf("bots: second opinion post (%s %s): %v", kind, targetID, postErr)
			if base.Err() != nil {
				return
			}
			nctx, ncancel := context.WithTimeout(base, deliverTimeout)
			defer ncancel()
			s.botNoteTo(nctx, to, mid, i18n.T(l, "assistant-feishu_cards.second_opinion_failed"))
			return
		}
		completed = true
	}()
	return toast("info", i18n.T(l, "assistant-feishu_cards.second_opinion_loading"))
}

func (s core) secondOpinionOpenButton(ctx context.Context, l i18n.Lang, kind assistantwire.SecondOpinionKind, targetID string) botcard.Button {
	web := strings.TrimRight(s.h.WebBase(ctx), "/")
	if web == "" {
		return nil
	}
	if kind == assistantwire.SecondOpinionKindDecision && targetID != "" {
		if u, ok := botcard.NormalizeVisualURL(s.h.TodoLink(web, targetID)); ok {
			return botcard.PageBtn(i18n.T(l, "assistant-feishu_cards.link_todo"), u)
		}
	}
	return s.h.OpenLinkButton(ctx, web)
}

// secondOpinionErrorMessage maps typed SecondOpinionError codes to safe localized copy without leaking
// internal error strings, stack traces, or filesystem paths.
func secondOpinionErrorMessage(l i18n.Lang, err error) string {
	var soErr *assistantwire.SecondOpinionError
	if errors.As(err, &soErr) && soErr != nil {
		switch soErr.Code {
		case assistantwire.SecondOpinionErrNotConfigured:
			return i18n.T(l, "assistant-feishu_cards.second_opinion_not_configured")
		case assistantwire.SecondOpinionErrQuotaExceeded:
			if soErr.Quota != nil && soErr.Quota.Limit > 0 {
				return i18n.T(l, "assistant-feishu_cards.second_opinion_quota_exceeded", i18n.Args{
					"used":  soErr.Quota.Used,
					"limit": soErr.Quota.Limit,
				})
			}
			return i18n.T(l, "assistant-feishu_cards.second_opinion_quota_exceeded_short")
		case assistantwire.SecondOpinionErrTargetNotFound:
			return i18n.T(l, "assistant-feishu_cards.second_opinion_target_not_found")
		case assistantwire.SecondOpinionErrReviewerUnavailable:
			return i18n.T(l, "assistant-feishu_cards.second_opinion_reviewer_unavailable")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return i18n.T(l, "assistant-feishu_cards.second_opinion_reviewer_unavailable")
	}
	return i18n.T(l, "assistant-feishu_cards.second_opinion_failed")
}

// secondOpinionResultCard renders a strictly flat Card 2.0 advisory review card (zero Form, Table, or
// Collapsible nesting; never Green header/tag; mandatory uncovered_scope and advisory-only footer; <= 24 KB).
func secondOpinionResultCard(l i18n.Lang, res assistantwire.SecondOpinionResponse, open botcard.Button) (*botcard.Card, string) {
	title := i18n.T(l, "assistant-feishu_cards.second_opinion_title_decision")
	if res.Kind == assistantwire.SecondOpinionKindPlan {
		title = i18n.T(l, "assistant-feishu_cards.second_opinion_title_plan")
	}
	headerColor, tagColor := botcard.Blue, botcard.Neutral
	tagLabel := i18n.T(l, "assistant-feishu_cards.second_opinion_tag_none")
	outcomeLabel := i18n.T(l, "assistant-feishu_cards.second_opinion_outcome_none")
	if res.Outcome == assistantwire.SecondOpinionBlockingFound {
		headerColor, tagColor = botcard.Orange, botcard.Orange
		tagLabel = i18n.T(l, "assistant-feishu_cards.second_opinion_tag_blocking")
		outcomeLabel = i18n.T(l, "assistant-feishu_cards.second_opinion_outcome_blocking")
	}

	uncovered := collectUncoveredScope(l, res.UncoveredScope)
	footer := secondOpinionFooterNote(l, res)
	fallback := secondOpinionFallbackText(l, title, outcomeLabel, res, uncovered, footer)

	var last *botcard.Card
	for _, tier := range secondOpinionClipTiers {
		c := buildSecondOpinionResultCard(l, title, headerColor, tagLabel, tagColor, outcomeLabel, res, uncovered, footer, open, tier)
		last = c
		js := c.JSON()
		if len(js) <= maxCardJSONBytes &&
			botcard.CountComponents(c.Body.Elements) <= botcard.MaxFeishuCardComponents &&
			botcard.ValidateCardNesting(js) == nil {
			return safeCard(l, c, open), fallback
		}
	}
	return safeCard(l, last, open), fallback
}

func buildSecondOpinionResultCard(
	l i18n.Lang,
	title, headerColor, tagLabel, tagColor, outcomeLabel string,
	res assistantwire.SecondOpinionResponse,
	uncovered []string,
	footer string,
	open botcard.Button,
	tier secondOpinionClipTier,
) *botcard.Card {
	c := botcard.NewCard(title, headerColor, outcomeLabel).Tag(tagLabel, tagColor)

	summary := strings.TrimSpace(oneLine(maskEmails(res.Summary)))
	if summary == "" {
		summary = outcomeLabel
	}
	summary = clip(summary, tier.summaryCap)
	c.Markdown(botcard.CardMarkdown("**" + botcard.EscapeMarkdownSafe(outcomeLabel) + "**\n" + botcard.EscapeMarkdownSafe(summary)))

	findings := res.Findings
	if len(findings) > secondOpinionMaxFindings {
		findings = findings[:secondOpinionMaxFindings]
	}
	if len(findings) > 0 && tier.maxFindings > 0 {
		shown := findings
		if len(shown) > tier.maxFindings {
			shown = shown[:tier.maxFindings]
		}
		var b strings.Builder
		fmt.Fprintf(&b, "**%s**", botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-feishu_cards.second_opinion_findings_heading")))
		for i, f := range shown {
			sev := secondOpinionSeverityToken(f.Severity)
			ftitle := clip(oneLine(maskEmails(strings.TrimSpace(f.Title))), 120)
			fdetail := ""
			if tier.detailCap > 0 {
				fdetail = clip(oneLine(maskEmails(strings.TrimSpace(f.Detail))), tier.detailCap)
			}
			if ftitle == "" {
				ftitle = fdetail
				fdetail = ""
			}
			fmt.Fprintf(&b, "\n%d. **[%s]** %s", i+1, sev, botcard.EscapeMarkdownSafe(ftitle))
			if fdetail != "" {
				fmt.Fprintf(&b, "\n    %s", botcard.EscapeMarkdownSafe(fdetail))
			}
			if tier.includeMeta && tier.metaCap > 0 {
				if ref := clip(oneLine(maskEmails(strings.TrimSpace(f.EvidenceRef))), tier.metaCap); ref != "" {
					fmt.Fprintf(&b, "\n    - %s", botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-feishu_cards.second_opinion_evidence_label", i18n.Args{"ref": ref})))
				}
				if chg := clip(oneLine(maskEmails(strings.TrimSpace(f.WhatWouldChangeDecision))), tier.metaCap); chg != "" {
					fmt.Fprintf(&b, "\n    - %s", botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-feishu_cards.second_opinion_change_label", i18n.Args{"text": chg})))
				}
			}
		}
		c.Markdown(botcard.CardMarkdown(b.String()))
	}

	var ub strings.Builder
	fmt.Fprintf(&ub, "**%s**", botcard.EscapeMarkdownSafe(i18n.T(l, "assistant-feishu_cards.second_opinion_uncovered_heading")))
	for _, item := range uncovered {
		fmt.Fprintf(&ub, "\n- %s", botcard.EscapeMarkdownSafe(clip(item, tier.uncoveredCap)))
	}
	c.Markdown(botcard.CardMarkdown(ub.String()))

	c.Note(footer)
	if len(open) > 0 {
		c.AppendToLinks(open)
	}
	return c
}

func collectUncoveredScope(l i18n.Lang, items []string) []string {
	out := make([]string, 0, min(len(items), secondOpinionMaxUncovered))
	for _, raw := range items {
		s := strings.TrimSpace(oneLine(maskEmails(raw)))
		if s == "" {
			continue
		}
		out = append(out, s)
		if len(out) >= secondOpinionMaxUncovered {
			break
		}
	}
	if len(out) == 0 {
		out = []string{i18n.T(l, "assistant-feishu_cards.second_opinion_uncovered_default")}
	}
	return out
}

func secondOpinionSeverityToken(sev assistantwire.FindingSeverity) string {
	switch sev {
	case assistantwire.FindingSeverityBlocking:
		return string(assistantwire.FindingSeverityBlocking)
	case assistantwire.FindingSeverityNote:
		return string(assistantwire.FindingSeverityNote)
	default:
		return string(assistantwire.FindingSeverityConcern)
	}
}

func secondOpinionFooterNote(l i18n.Lang, res assistantwire.SecondOpinionResponse) string {
	advisory := i18n.T(l, "assistant-feishu_cards.second_opinion_advisory_note")
	model := clip(strings.TrimSpace(oneLine(maskEmails(res.Model))), 80)
	if model == "" {
		model = clip(strings.TrimSpace(oneLine(maskEmails(res.Provider))), 80)
	}
	quota := ""
	if res.Quota.Limit > 0 {
		quota = i18n.T(l, "assistant-feishu_cards.second_opinion_quota_note", i18n.Args{
			"used":  res.Quota.Used,
			"limit": res.Quota.Limit,
		})
	}
	cached := ""
	if res.Cached {
		cached = i18n.T(l, "assistant-feishu_cards.second_opinion_cached_tag")
	}
	return clip(dotJoin(advisory, model, quota, cached), 240)
}

func secondOpinionFallbackText(l i18n.Lang, title, outcomeLabel string, res assistantwire.SecondOpinionResponse, uncovered []string, footer string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s", title, outcomeLabel)
	if summary := strings.TrimSpace(oneLine(maskEmails(res.Summary))); summary != "" {
		fmt.Fprintf(&b, "\n%s", clip(summary, 400))
	}
	for i, f := range res.Findings {
		if i >= secondOpinionMaxFindings {
			break
		}
		ftitle := clip(oneLine(maskEmails(strings.TrimSpace(f.Title))), 120)
		if ftitle != "" {
			fmt.Fprintf(&b, "\n%d. [%s] %s", i+1, secondOpinionSeverityToken(f.Severity), ftitle)
		}
	}
	fmt.Fprintf(&b, "\n%s: %s", i18n.T(l, "assistant-feishu_cards.second_opinion_uncovered_heading"), clip(strings.Join(uncovered, "; "), 300))
	fmt.Fprintf(&b, "\n%s", footer)
	return clip(b.String(), 1500)
}
