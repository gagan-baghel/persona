package lark

// Feishu-PR3a semantic card design system (Orca-finalized 2026-12-05): domain card constructors
// built only over internal/botcard primitives. Every domain type here is unexported so the
// internal/modules/lark domain_layers ratchet (app-exported-record is at its 1/1 quota) stays
// flat; the package's exported surface is unchanged.
//
// The visual language is the card header's state color (docs/extensions/bots.md "Cards"):
// red = failed run / decision the owner must make, orange = action waiting on the owner,
// blue = information / under way, green = done, grey = silent/routine. The same levels drive the
// header template, the header tag and the root table's options tags.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	cardLevelError  = "error"
	cardLevelAction = "action"
	cardLevelInfo   = "info"
	cardLevelDone   = "done"
	cardLevelSilent = "silent"

	// cardTitleRunes is the ≤24-rune one-line title helper for table titles and panel headers.
	cardTitleRunes = 24
	// cardTableRowsMost is the Feishu table page_size hard cap (platform limit 1..10).
	cardTableRowsMost = 10
)

// panelAnswerCaps is the per-panel full-answer clip sequence tried from most complete to most
// clipped; 0 carries the answer whole. The first cap whose rendered card fits the 200-component
// and 28 KB budgets wins; if none fits, the builder drops panels entirely and finally the table.
var panelAnswerCaps = []int{0, 4000, 2000, 1000, 500, 250, 120}

// cardEmailAddressRe is the conventional email shape Feishu's 230028 content audit flags as
// EMAIL_ADDRESS (same shape as the outbound tone invariant's detector).
var cardEmailAddressRe = lazyre.New(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// maskEmails replaces every email address in card text with a fixed placeholder that no longer
// matches the EMAIL_ADDRESS PII detector. It is the proactive half of the 230028 mitigation; the
// send guard in core.botPostTo sends a content-free fallback card if a rejection still reaches
// the transport.
func maskEmails(s string) string {
	if s == "" || !strings.Contains(s, "@") {
		return s
	}
	return cardEmailAddressRe.ReplaceAllString(s, "[email]")
}

// clipCardTitle is the ≤24-rune one-line title helper: emails are masked first, control/line
// breaks are folded by oneLine and the result is rune-clipped to at most cardTitleRunes runes
// (the ellipsis counts as one rune, mirroring botcard.clipRunes).
func clipCardTitle(s string) string {
	s = oneLine(maskEmails(s))
	r := []rune(s)
	if len(r) <= cardTitleRunes {
		return s
	}
	return string(r[:cardTitleRunes-1]) + "…"
}

// cardStatusColor maps a semantic level to a legal Feishu header/tag/table-option color.
func cardStatusColor(level string) string {
	switch level {
	case cardLevelError:
		return botcard.Red
	case cardLevelAction:
		return botcard.Orange
	case cardLevelInfo:
		return botcard.Blue
	case cardLevelDone:
		return botcard.Green
	case cardLevelSilent:
		return botcard.Grey
	default:
		return botcard.Blue
	}
}

// cardStatusLabel returns the localized status tag text for a level.
func cardStatusLabel(l i18n.Lang, level string) string {
	key := "assistant-feishu_cards.task_status_"
	switch level {
	case cardLevelError:
		key += "error"
	case cardLevelAction:
		key += "action"
	case cardLevelInfo:
		key += "info"
	case cardLevelDone:
		key += "done"
	case cardLevelSilent:
		key += "silent"
	default:
		key += "info"
	}
	return i18n.T(l, key)
}

// taskResultLevel classifies one retained task run from its answer text. The digest window only
// receives routine turns (Core routes decisions, asks and P0/error turns to the immediate Mirror
// path), so the default is done; the "API Error:" prefix the Mirror/first-card header already
// treats as orange marks a run needing the owner, and explicit failure markers mark red errors.
func taskResultLevel(answer string) string {
	t := strings.TrimSpace(answer)
	low := strings.ToLower(t)
	switch {
	case strings.HasPrefix(t, "API Error:") || strings.HasPrefix(low, "api error:"):
		return cardLevelAction
	case strings.HasPrefix(t, "❌") || strings.HasPrefix(t, "⚠️") ||
		strings.HasPrefix(t, "失败") || strings.HasPrefix(t, "错误") || // i18n-ignore: Chinese failure words matched against the model's original answer, not card copy
		strings.Contains(low, "traceback") || strings.Contains(low, "panic:") ||
		strings.Contains(low, "fatal error"):
		return cardLevelError
	default:
		return cardLevelDone
	}
}

// cardHeaderLevel picks the card header state from its rows: any red error wins, then an orange
// action; an all-routine digest is blue (information).
func cardHeaderLevel(levels []string) string {
	for _, lv := range levels {
		if lv == cardLevelError {
			return cardLevelError
		}
	}
	for _, lv := range levels {
		if lv == cardLevelAction {
			return cardLevelAction
		}
	}
	return cardLevelInfo
}

// taskMetricAge renders the age of the oldest retained run as a compact localized duration using
// the board card's existing wait keys.
func taskMetricAge(l i18n.Lang, entries []taskResultEntry, now time.Time) string {
	var oldest time.Time
	for _, e := range entries {
		if e.at.IsZero() {
			continue
		}
		if oldest.IsZero() || e.at.Before(oldest) {
			oldest = e.at
		}
	}
	if oldest.IsZero() || now.IsZero() || now.Before(oldest) {
		return i18n.T(l, "assistant-feishu_cards.board_wait_now")
	}
	d := now.Sub(oldest)
	switch {
	case d < time.Minute:
		return i18n.T(l, "assistant-feishu_cards.board_wait_now")
	case d < time.Hour:
		return i18n.T(l, "assistant-feishu_cards.board_wait_minutes", i18n.Args{"count": int(d.Minutes())})
	case d < 24*time.Hour:
		return i18n.T(l, "assistant-feishu_cards.board_wait_hours", i18n.Args{"count": int(d.Hours())})
	default:
		return i18n.T(l, "assistant-feishu_cards.board_wait_days", i18n.Args{"count": int(d.Hours() / 24)})
	}
}

// taskWhenCell renders the table's machine·time cell (numeric time is locale-neutral and safe in
// a table lark_md cell; the column's string escaping handles the rest).
func taskWhenCell(e taskResultEntry, now time.Time) string {
	machine := oneLine(e.machine)
	if machine == "" {
		machine = "—"
	}
	if e.at.IsZero() {
		return machine
	}
	loc := time.UTC
	if !now.IsZero() && now.Location() != nil {
		loc = now.Location()
	}
	t := e.at.In(loc)
	clock := "15:04"
	if now.IsZero() || t.Year() != now.Year() || t.YearDay() != now.YearDay() {
		clock = "01-02 15:04"
	}
	return machine + " · " + t.Format(clock)
}

// taskResultEntry is one run/row of a taskResultCard: its semantic status level, the ≤24-rune
// title with a validated deep link, the machine and arrival time for the meta column, and the
// full answer Markdown carried in the row's folded panel.
type taskResultEntry struct {
	level   string
	title   string
	link    string
	machine string
	at      time.Time
	answer  string
}

// taskResultInput is the projection the task digest driver supplies to taskResultCard.
type taskResultInput struct {
	lang    i18n.Lang
	now     time.Time
	title   string // card header title (localized digest title · count)
	tag     string // optional header tag label; empty derives from the header level
	total   int    // total arrivals in the window (may exceed len(entries))
	entries []taskResultEntry
	primary botcard.Button // separated primary callback (e.g. switch-to-conversation)
	page    botcard.Button // separated PageBtn deep link
}

// taskResultCard builds the PR3a task result card and its plain-text fallback. The layout is the
// Orca S1 ruling: priority-color header + tag, one-line conclusion, MetricColumnsRow metric
// header (total/runs/errors/age), a root-level native table (options status tags, lark_md
// title+deep link, machine·time, page_size≤10), one collapsible panel per row with the FULL
// answer (email-masked, panel-legal Markdown), and a separated action row (primary callback +
// PageBtn). Budgets are enforced with the degradation order shorten panels → drop panels →
// compact card.
func taskResultCard(in taskResultInput) (*botcard.Card, string) {
	l := in.lang
	levels := make([]string, len(in.entries))
	errs := 0
	for i, e := range in.entries {
		levels[i] = e.level
		if levels[i] == "" {
			levels[i] = taskResultLevel(e.answer)
		}
		if levels[i] == cardLevelError {
			errs++
		}
	}
	color := cardStatusColor(cardHeaderLevel(levels))
	tag := strings.TrimSpace(in.tag)
	if tag == "" {
		tag = cardStatusLabel(l, cardHeaderLevel(levels))
	}
	ageText := taskMetricAge(l, in.entries, in.now)
	conclusion := i18n.T(l, "assistant-feishu_cards.task_result_conclusion", i18n.Args{
		"total":  in.total,
		"errors": errs,
	})

	// Try the full panels first, shortening each panel answer until the card fits.
	for _, cap := range panelAnswerCaps {
		card, _ := buildTaskResultCard(in, levels, errs, ageText, conclusion, color, tag, cap, true)
		if cardFitsFeishu(card) {
			return card, taskResultFallbackText(l, in, levels, errs)
		}
	}
	// Panels cannot fit even at the smallest clip: keep metrics + table + actions and point to App.
	card, _ := buildTaskResultCard(in, levels, errs, ageText, conclusion, color, tag, 0, false)
	if cardFitsFeishu(card) {
		return card, taskResultFallbackText(l, in, levels, errs)
	}
	// Last tier: a compact card with the conclusion and the separated action row.
	return buildCompactTaskResultCard(in, color, tag, conclusion), taskResultFallbackText(l, in, levels, errs)
}

// cardFitsFeishu checks the deterministic platform budgets: ~28 KB JSON (the hub's margin under
// Feishu's ~30 KB rejection), the 200-component cap and legal nesting.
func cardFitsFeishu(card *botcard.Card) bool {
	if card == nil {
		return false
	}
	raw := card.JSON()
	if len(raw) > answerCardMaxBytes {
		return false
	}
	if botcard.CountComponents(card.Body.Elements) > botcard.MaxFeishuCardComponents {
		return false
	}
	return botcard.ValidateCardNesting(raw) == nil
}

// buildTaskResultCard lays out one candidate task result card. panelCap 0 carries panel answers
// whole; a positive cap rune-clips each answer and adds the "only the beginning" note when any
// answer was cut. withPanels false omits the folded panels and adds the in-app note.
func buildTaskResultCard(in taskResultInput, levels []string, errs int, ageText, conclusion, color, tag string, panelCap int, withPanels bool) (*botcard.Card, bool) {
	l := in.lang
	card := botcard.NewCard(in.title, color, in.title).Tag(tag, color)
	card.Markdown(conclusion)

	labels := []string{
		i18n.T(l, "assistant-feishu_cards.task_metric_total"),
		i18n.T(l, "assistant-feishu_cards.task_metric_runs"),
		i18n.T(l, "assistant-feishu_cards.task_metric_errors"),
		i18n.T(l, "assistant-feishu_cards.task_metric_age"),
	}
	values := []string{
		strconv.Itoa(in.total),
		strconv.Itoa(len(in.entries)),
		strconv.Itoa(errs),
		ageText,
	}
	if hdr := botcard.MetricColumnsRow(labels, nil, true); hdr != nil {
		card.Body.Elements = append(card.Body.Elements, hdr)
	}
	if row := botcard.MetricColumnsRow(values, nil, false); row != nil {
		card.Body.Elements = append(card.Body.Elements, row)
	}

	// Root-level native table (table is forbidden inside panels/containers by Feishu).
	cols := []botcard.TableColumn{
		botcard.NewTableColumnWith("status", i18n.T(l, "assistant-feishu_cards.task_col_status"),
			botcard.WithTableColumnDataType("options")),
		botcard.NewTableColumn("title", i18n.T(l, "assistant-feishu_cards.task_col_run")),
		botcard.NewTableColumn("when", i18n.T(l, "assistant-feishu_cards.task_col_when")),
	}
	rows := make([]map[string]any, 0, len(in.entries))
	for i, e := range in.entries {
		level := levels[i]
		rows = append(rows, map[string]any{
			"status": botcard.NewTableOptionCell(cardStatusLabel(l, level), cardStatusColor(level)),
			"title":  botcard.NewTableLinkCell(clipCardTitle(e.title), e.link),
			"when":   taskWhenCell(e, in.now),
		})
	}
	rootTables := 0
	if len(rows) > 0 {
		rootTables = 1
		pageSize := max(1, min(cardTableRowsMost, len(rows)))
		if tbl := botcard.TableBlock(cols, rows, botcard.WithTablePageSize(pageSize)); tbl != nil {
			card.Body.Elements = append(card.Body.Elements, tbl)
		}
	}

	// Deterministic table-count budget against Feishu's 230099 card table limit: the root table
	// takes one slot, and every GFM pipe table a panel answer's markdown renders counts as another
	// (the same MaxCardTables budget the answer renderer splits cards at). Tables beyond the budget
	// are converted to bullet text, preserving their rows instead of rejecting the whole card.
	panelTableBudget := botcard.MaxCardTables - rootTables
	panelTablesUsed := 0

	clippedAny := false
	if withPanels {
		for i, e := range in.entries {
			md := botcard.PersonaCards(maskEmails(e.answer))
			if panelCap > 0 && len([]rune(md)) > panelCap {
				md = clip(md, panelCap)
				clippedAny = true
			}
			md, kept := botcard.LimitMarkdownTables(md, panelTableBudget-panelTablesUsed)
			panelTablesUsed += kept
			// Stable plain-Markdown panel title: bold localized status + the escaped row title.
			// A <text_tag> inside collapsible_panel.header.title is not guaranteed to render on
			// every Feishu client; the row's colored options tag in the root table already carries
			// the status color authoritatively.
			panelTitle := "**" + botcard.EscapeMarkdown(cardStatusLabel(l, levels[i])) + "** · " +
				botcard.EscapeMarkdown(clipCardTitle(e.title))
			card.PanelElements(panelTitle, false, botcard.MarkdownBlock(botcard.CardMarkdown(md)))
		}
		if clippedAny {
			card.Note(i18n.T(l, "assistant-feishu_cards.only_beginning"))
		}
	} else {
		card.Note(i18n.T(l, "assistant-feishu_cards.task_result_in_app"))
	}

	// Separated action row: a primary callback (switch the reply target to this task) and the
	// PageBtn deep link. Empty/nil buttons are dropped by Card.Buttons.
	card.Buttons(in.primary, in.page)
	return card, clippedAny
}

// buildCompactTaskResultCard is the last-resort tier when even the table cannot fit: header,
// conclusion, the in-app note and the action row only.
func buildCompactTaskResultCard(in taskResultInput, color, tag, conclusion string) *botcard.Card {
	card := botcard.NewCard(in.title, color, in.title).Tag(tag, color).Markdown(conclusion)
	card.Note(i18n.T(in.lang, "assistant-feishu_cards.task_result_in_app"))
	card.Buttons(in.primary, in.page)
	return card
}

// taskResultFallbackText is the plain-text rendering used if the hub's transport degrades the card
// to rich text/plain; emails are masked and each answer is bounded like the PR1 digest fallback.
func taskResultFallbackText(l i18n.Lang, in taskResultInput, levels []string, errs int) string {
	var b strings.Builder
	b.WriteString(in.title + "\n")
	b.WriteString(i18n.T(l, "assistant-feishu_cards.task_result_conclusion", i18n.Args{
		"total":  in.total,
		"errors": errs,
	}) + "\n")
	for i, e := range in.entries {
		b.WriteString("· " + cardStatusLabel(l, levels[i]) + " " + clipCardTitle(e.title) + "\n")
		if text := strings.TrimSpace(oneLine(maskEmails(e.answer))); text != "" {
			b.WriteString(clip(text, 240) + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// sensitiveFallbackCard is the deterministic, content-free card sent when Feishu rejects a card
// with the 230028 content-audit / EMAIL_ADDRESS class. It carries no user content: only the
// localized notice ("内容含敏感信息，请到 Persona/App 查看" in zh-Hans) and a deep link to
// Persona/App. The returned string is its plain-text fallback.
func sensitiveFallbackCard(l i18n.Lang, deepLink string) (*botcard.Card, string) {
	title := i18n.T(l, "assistant-feishu_cards.sensitive_card_title")
	notice := i18n.T(l, "assistant-feishu_cards.sensitive_card_notice")
	card := botcard.NewCard(title, botcard.Orange, title).
		Tag(i18n.T(l, "assistant-feishu_cards.sensitive_card_tag"), botcard.Orange).
		Markdown(botcard.EscapeMarkdown(notice))
	if u, ok := botcard.NormalizeVisualURL(strings.TrimSpace(deepLink)); ok {
		card.Buttons(botcard.PageBtn(i18n.T(l, "assistant-feishu_cards.task_result_open_app"), u))
	}
	return card, notice
}

// sensitiveAppLink resolves the Persona web base for the 230028 fallback deep link: the host's
// configured WebBase first, then the paired bot status's PublicURL (the test host leaves WebBase
// empty and serves PublicURL through FeishuStatusGet).
func (s core) sensitiveAppLink(ctx context.Context) string {
	if u := strings.TrimRight(strings.TrimSpace(s.h.WebBase(ctx)), "/"); u != "" {
		return u
	}
	if st, err := s.feishuStatus(ctx); err == nil {
		if u := strings.TrimRight(strings.TrimSpace(st.PublicURL), "/"); u != "" {
			return u
		}
	}
	return ""
}
