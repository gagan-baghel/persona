package botcard

import (
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/larkmeetingwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

type meetingCardLimits struct {
	attendees   int
	topics      int
	highlights  int
	conclusions int
	decisions   int
	actions     int
	openItems   int
	materials   int
	itemRunes   int
	noteRunes   int
}

var (
	meetingCardFullLimits = meetingCardLimits{
		attendees:   12,
		topics:      6,
		highlights:  6,
		conclusions: 6,
		decisions:   6,
		actions:     10,
		openItems:   4,
		materials:   10,
		itemRunes:   200,
		noteRunes:   120,
	}
	meetingCardCompactLimits = meetingCardLimits{
		attendees:   8,
		topics:      4,
		highlights:  4,
		conclusions: 4,
		decisions:   4,
		actions:     6,
		openItems:   2,
		materials:   6,
		itemRunes:   120,
		noteRunes:   80,
	}
	meetingCardTightLimits = meetingCardLimits{
		attendees:   5,
		topics:      3,
		highlights:  3,
		conclusions: 3,
		decisions:   2,
		actions:     4,
		openItems:   0,
		materials:   4,
		itemRunes:   80,
		noteRunes:   60,
	}
)

const meetingCardMaxBytes = assistantwire.AnswerCardMaxBytes - 1024

// BuildMeetingCard renders the live or final Feishu meeting-minutes card in Card JSON 2.0.
// It adapts gracefully to missing fields, enforces Feishu byte limits by stepping down item caps
// when content is long, and uses deeplink helpers without hard-coded hostnames.
func BuildMeetingCard(lang i18n.Lang, data larkmeetingwire.MeetingCard) *Card {
	resolved := meetingCardLang(lang)
	for _, lim := range []meetingCardLimits{meetingCardFullLimits, meetingCardCompactLimits, meetingCardTightLimits} {
		card := buildMeetingCardWithLimits(resolved, data, lim)
		if len(card.JSON()) <= meetingCardMaxBytes {
			return card
		}
	}
	return BuildMeetingSafeCard(resolved, data)
}

// BuildMeetingSafeCard renders a minimal content-free fallback card for Feishu content-audit
// rejections (code 230028), keeping the state, timing, and Persona deep link without raw notes.
func BuildMeetingSafeCard(lang i18n.Lang, data larkmeetingwire.MeetingCard) *Card {
	resolved := meetingCardLang(lang)
	title := i18n.T(resolved, "botcard-meeting.default_title")
	template, tagLabel, tagColor, summary := meetingCardHeaderMeta(resolved, data.State, title)
	card := NewCard(title, template, summary).Tag(tagLabel, tagColor)
	if sub := formatMeetingSubtitle(resolved, data); sub != "" {
		card.Subtitle(sub)
	}
	if data.State == larkmeetingwire.MeetingCardFinal {
		card.Note(i18n.T(resolved, "botcard-meeting.safe_final_note"))
	} else {
		card.Note(i18n.T(resolved, "botcard-meeting.safe_live_note"))
	}
	addMeetingOpenLink(card, resolved, data)
	return card
}

func buildMeetingCardWithLimits(lang i18n.Lang, data larkmeetingwire.MeetingCard, lim meetingCardLimits) *Card {
	title := oneLine(data.Title)
	if title == "" {
		title = i18n.T(lang, "botcard-meeting.default_title")
	}
	title = clipRunes(title, 60)

	template, tagLabel, tagColor, summary := meetingCardHeaderMeta(lang, data.State, title)
	card := NewCard(title, template, summary).Tag(tagLabel, tagColor)
	if sub := formatMeetingSubtitle(lang, data); sub != "" {
		card.Subtitle(sub)
	}

	recordingURL := meetingRecordingURL(data.WebBase, string(data.RecordingID))

	if attendees := formatMeetingAttendees(lang, data.Attendees, lim.attendees); attendees != "" {
		card.Markdown(attendees)
	}

	if data.State == larkmeetingwire.MeetingCardFinal {
		renderFinalMeetingBody(card, lang, data, recordingURL, lim)
	} else {
		renderLiveMeetingBody(card, lang, data, recordingURL, lim)
	}

	addMeetingAttendanceControl(card, lang, data)
	addMeetingOpenLink(card, lang, data)
	return card
}

func renderLiveMeetingBody(card *Card, lang i18n.Lang, data larkmeetingwire.MeetingCard, recordingURL string, lim meetingCardLimits) {
	hasNotes := false

	if block := formatMeetingTopics(lang, data.Topics, lim); block != "" {
		card.Markdown(block)
		hasNotes = true
	}
	if block := formatBulletSection(lang, i18n.T(lang, "botcard-meeting.section_highlights"), data.Highlights, lim.highlights, lim.itemRunes); block != "" {
		card.Markdown(block)
		hasNotes = true
	}
	if block := formatBulletSection(lang, i18n.T(lang, "botcard-meeting.section_decisions"), data.Decisions, lim.decisions, lim.itemRunes); block != "" {
		card.Markdown(block)
		hasNotes = true
	}
	if block := formatMeetingActions(lang, data.Actions, lim); block != "" {
		card.Markdown(block)
		hasNotes = true
	}

	switch data.State {
	case larkmeetingwire.MeetingCardTranscribing:
		card.Note(i18n.T(lang, "botcard-meeting.transcribing_note"))
	case larkmeetingwire.MeetingCardEnded:
		if !hasNotes {
			card.Note(i18n.T(lang, "botcard-meeting.ended_no_minutes"))
		}
	default: // MeetingCardRecording
		if !hasNotes {
			card.Note(i18n.T(lang, "botcard-meeting.live_waiting"))
		}
	}

	if block := formatMeetingMaterials(lang, i18n.T(lang, "botcard-meeting.section_materials"), data.Materials, recordingURL, lim); block != "" {
		card.HR()
		card.Markdown(block)
	}
}

func renderFinalMeetingBody(card *Card, lang i18n.Lang, data larkmeetingwire.MeetingCard, recordingURL string, lim meetingCardLimits) {
	hasBody := false

	if headline := clipRunes(oneLine(data.Headline), lim.itemRunes); headline != "" {
		card.Markdown("**" + EscapeMarkdown(headline) + "**")
		hasBody = true
	}

	conclusions := cleanNonEmptyLines(data.Conclusions)
	decisions := cleanNonEmptyLines(data.Decisions)
	if len(conclusions) == 0 && len(decisions) > 0 {
		conclusions = decisions
		decisions = nil
	} else if len(conclusions) > 0 && len(decisions) > 0 {
		decisions = subtractNormalized(decisions, conclusions)
	}

	if block := formatBulletSection(lang, i18n.T(lang, "botcard-meeting.section_conclusions"), conclusions, lim.conclusions, lim.itemRunes); block != "" {
		card.Markdown(block)
		hasBody = true
	}
	if block := formatBulletSection(lang, i18n.T(lang, "botcard-meeting.section_decisions"), decisions, lim.decisions, lim.itemRunes); block != "" {
		card.Markdown(block)
		hasBody = true
	}
	if block := formatMeetingActions(lang, data.Actions, lim); block != "" {
		card.Markdown(block)
		hasBody = true
	}
	if lim.openItems > 0 {
		if block := formatBulletSection(lang, i18n.T(lang, "botcard-meeting.section_open"), data.OpenItems, lim.openItems, lim.itemRunes); block != "" {
			card.Markdown(block)
			hasBody = true
		}
	}
	if block := formatMeetingMaterials(lang, i18n.T(lang, "botcard-meeting.section_references"), data.Materials, recordingURL, lim); block != "" {
		if hasBody {
			card.HR()
		}
		card.Markdown(block)
		hasBody = true
	}

	if !hasBody {
		card.Note(i18n.T(lang, "botcard-meeting.final_empty"))
	}
}

func meetingCardLang(l i18n.Lang) i18n.Lang {
	if r := i18n.Resolve(string(l)); r != "" {
		return r
	}
	return i18n.En
}

func meetingCardHeaderMeta(lang i18n.Lang, state larkmeetingwire.MeetingCardState, title string) (template, tagLabel, tagColor, summary string) {
	args := i18n.Args{"title": title}
	switch state {
	case larkmeetingwire.MeetingCardTranscribing:
		return Wathet, i18n.T(lang, "botcard-meeting.state_transcribing"), Blue, i18n.T(lang, "botcard-meeting.summary_transcribing", args)
	case larkmeetingwire.MeetingCardEnded:
		return Grey, i18n.T(lang, "botcard-meeting.state_ended"), Neutral, i18n.T(lang, "botcard-meeting.summary_ended", args)
	case larkmeetingwire.MeetingCardFinal:
		return Green, i18n.T(lang, "botcard-meeting.state_final"), Green, i18n.T(lang, "botcard-meeting.summary_final", args)
	default:
		return Blue, i18n.T(lang, "botcard-meeting.state_recording"), Blue, i18n.T(lang, "botcard-meeting.summary_recording", args)
	}
}

func formatMeetingSubtitle(lang i18n.Lang, data larkmeetingwire.MeetingCard) string {
	loc := data.Location
	if loc == nil {
		loc = time.UTC
	}
	var parts []string
	if !data.StartedAt.IsZero() {
		start := data.StartedAt.In(loc)
		if (data.State == larkmeetingwire.MeetingCardFinal || data.State == larkmeetingwire.MeetingCardEnded || data.State == larkmeetingwire.MeetingCardTranscribing) &&
			!data.EndedAt.IsZero() {
			end := data.EndedAt.In(loc)
			if start.Format("2006-01-02") == end.Format("2006-01-02") {
				parts = append(parts, start.Format("2006-01-02 15:04")+"–"+end.Format("15:04"))
			} else {
				parts = append(parts, start.Format("2006-01-02 15:04"))
			}
		} else {
			parts = append(parts, start.Format("2006-01-02 15:04"))
		}
	}
	elapsed := data.Elapsed
	if elapsed <= 0 && !data.StartedAt.IsZero() && !data.EndedAt.IsZero() && data.EndedAt.After(data.StartedAt) {
		elapsed = data.EndedAt.Sub(data.StartedAt)
	}
	if elapsed > 0 || !data.StartedAt.IsZero() {
		parts = append(parts, formatMeetingElapsed(lang, elapsed))
	}
	return strings.Join(parts, " · ")
}

func formatMeetingElapsed(lang i18n.Lang, d time.Duration) string {
	if d < time.Minute {
		return i18n.T(lang, "botcard-meeting.elapsed_lt_min")
	}
	totalMins := int(d / time.Minute)
	h := totalMins / 60
	m := totalMins % 60
	if h == 0 {
		return i18n.T(lang, "botcard-meeting.elapsed_min", i18n.Args{"m": m})
	}
	if m == 0 {
		return i18n.T(lang, "botcard-meeting.elapsed_hr", i18n.Args{"h": h})
	}
	return i18n.T(lang, "botcard-meeting.elapsed_hr_min", i18n.Args{"h": h, "m": m})
}

func formatMeetingAttendees(lang i18n.Lang, raw []string, limit int) string {
	seen := map[string]struct{}{}
	names := make([]string, 0, len(raw))
	for _, n := range raw {
		clean := oneLine(n)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		names = append(names, EscapeMarkdown(clipRunes(clean, 40)))
	}
	if len(names) == 0 {
		return ""
	}
	shown := names
	more := 0
	if limit > 0 && len(names) > limit {
		shown = names[:limit]
		more = len(names) - limit
	}
	sep := i18n.T(lang, "botcard-meeting.attendees_sep")
	line := "**" + EscapeMarkdown(i18n.T(lang, "botcard-meeting.attendees_label")) + ":** " + strings.Join(shown, sep)
	if more > 0 {
		line += " " + EscapeMarkdown(i18n.T(lang, "botcard-meeting.attendees_more", i18n.Args{"n": more}))
	}
	return line
}

func formatMeetingTopics(lang i18n.Lang, topics []larkmeetingwire.MeetingCardTopic, lim meetingCardLimits) string {
	clean := make([]larkmeetingwire.MeetingCardTopic, 0, len(topics))
	for _, t := range topics {
		title := clipRunes(oneLine(t.Title), 60)
		if title == "" {
			continue
		}
		clean = append(clean, larkmeetingwire.MeetingCardTopic{
			Title: title,
			State: larkmeetingwire.MeetingCardTopicState(strings.ToLower(strings.TrimSpace(string(t.State)))),
			Note:  clipRunes(oneLine(t.Note), lim.noteRunes),
		})
	}
	if len(clean) == 0 {
		return ""
	}
	selected := selectTopics(clean, lim.topics)
	lines := make([]string, 0, len(selected)+2)
	lines = append(lines, "**"+EscapeMarkdown(i18n.T(lang, "botcard-meeting.section_topics"))+"**")
	for _, t := range selected {
		var line string
		switch t.State {
		case larkmeetingwire.MeetingCardTopicCurrent:
			line = "- ▶ **" + EscapeMarkdown(t.Title) + "**"
		case larkmeetingwire.MeetingCardTopicDone:
			line = "- ✓ " + EscapeMarkdown(t.Title)
		default:
			line = "- ○ " + EscapeMarkdown(t.Title)
		}
		if t.Note != "" {
			line += " — " + EscapeMarkdown(t.Note)
		}
		lines = append(lines, line)
	}
	if extra := len(clean) - len(selected); extra > 0 {
		lines = append(lines, "_"+EscapeMarkdown(i18n.T(lang, "botcard-meeting.more_items", i18n.Args{"n": extra}))+"_")
	}
	return strings.Join(lines, "\n")
}

// selectTopics picks up to limit topics while guaranteeing the current topic is included.
func selectTopics(topics []larkmeetingwire.MeetingCardTopic, limit int) []larkmeetingwire.MeetingCardTopic {
	if limit <= 0 || len(topics) <= limit {
		return topics
	}
	curIdx := -1
	for i, t := range topics {
		if t.State == larkmeetingwire.MeetingCardTopicCurrent {
			curIdx = i
			break
		}
	}
	if curIdx < 0 || curIdx >= len(topics)-limit {
		return topics[len(topics)-limit:]
	}
	start := max(0, curIdx-1)
	if start+limit > len(topics) {
		start = len(topics) - limit
	}
	return topics[start : start+limit]
}

func formatBulletSection(lang i18n.Lang, heading string, items []string, limit, maxRunes int) string {
	clean := cleanNonEmptyLines(items)
	if len(clean) == 0 || limit <= 0 {
		return ""
	}
	shown := clean
	extra := 0
	if len(clean) > limit {
		shown = clean[:limit]
		extra = len(clean) - limit
	}
	lines := make([]string, 0, len(shown)+2)
	lines = append(lines, "**"+EscapeMarkdown(heading)+"**")
	for _, item := range shown {
		lines = append(lines, "- "+EscapeMarkdown(clipRunes(item, maxRunes)))
	}
	if extra > 0 {
		lines = append(lines, "_"+EscapeMarkdown(i18n.T(lang, "botcard-meeting.more_items", i18n.Args{"n": extra}))+"_")
	}
	return strings.Join(lines, "\n")
}

func formatMeetingActions(lang i18n.Lang, actions []larkmeetingwire.MeetingCardAction, lim meetingCardLimits) string {
	clean := make([]larkmeetingwire.MeetingCardAction, 0, len(actions))
	for _, a := range actions {
		what := clipRunes(oneLine(a.What), lim.itemRunes)
		if what == "" {
			continue
		}
		clean = append(clean, larkmeetingwire.MeetingCardAction{
			Who:  clipRunes(oneLine(a.Who), 40),
			What: what,
			By:   clipRunes(oneLine(a.By), 40),
		})
	}
	if len(clean) == 0 || lim.actions <= 0 {
		return ""
	}
	shown := clean
	extra := 0
	if len(clean) > lim.actions {
		shown = clean[:lim.actions]
		extra = len(clean) - lim.actions
	}
	lines := make([]string, 0, len(shown)+2)
	lines = append(lines, "**"+EscapeMarkdown(i18n.T(lang, "botcard-meeting.section_actions"))+"**")
	for _, a := range shown {
		var sb strings.Builder
		sb.WriteString("- ")
		if a.Who != "" {
			sb.WriteString("**")
			sb.WriteString(EscapeMarkdown(a.Who))
			sb.WriteString(":** ")
		}
		sb.WriteString(EscapeMarkdown(a.What))
		if a.By != "" {
			sb.WriteString(" (")
			sb.WriteString(EscapeMarkdown(a.By))
			sb.WriteString(")")
		}
		lines = append(lines, sb.String())
	}
	if extra > 0 {
		lines = append(lines, "_"+EscapeMarkdown(i18n.T(lang, "botcard-meeting.more_items", i18n.Args{"n": extra}))+"_")
	}
	return strings.Join(lines, "\n")
}

func formatMeetingMaterials(lang i18n.Lang, heading string, materials []larkmeetingwire.MeetingCardMaterial, recordingURL string, lim meetingCardLimits) string {
	if len(materials) == 0 || lim.materials <= 0 {
		return ""
	}
	shown := materials
	extra := 0
	if len(materials) > lim.materials {
		shown = materials[:lim.materials]
		extra = len(materials) - lim.materials
	}
	lines := make([]string, 0, len(shown)+2)
	lines = append(lines, "**"+EscapeMarkdown(heading)+"**")
	for _, m := range shown {
		label := materialKindLabel(lang, m.Kind)
		title := clipRunes(oneLine(m.Title), 80)
		if title == "" {
			title = i18n.T(lang, "botcard-meeting.material_untitled")
		}
		targetURL := strings.TrimSpace(m.URL)
		if targetURL == "" && m.HasImage && recordingURL != "" {
			targetURL = recordingURL
		}
		var titlePart string
		if targetURL != "" && MarkdownLinkOK(targetURL) {
			titlePart = fmt.Sprintf("[%s](%s)", EscapeMarkdown(title), linkAddress(targetURL))
		} else {
			titlePart = EscapeMarkdown(title)
		}
		line := "- [" + EscapeMarkdown(label) + "] " + titlePart
		if sharer := clipRunes(oneLine(m.Sharer), 32); sharer != "" {
			line += " · " + EscapeMarkdown(sharer)
		}
		if reason := clipRunes(oneLine(m.UnreadableReason), 80); reason != "" {
			line += " (" + EscapeMarkdown(reason) + ")"
		}
		lines = append(lines, line)
	}
	if extra > 0 {
		lines = append(lines, "_"+EscapeMarkdown(i18n.T(lang, "botcard-meeting.more_items", i18n.Args{"n": extra}))+"_")
	}
	return strings.Join(lines, "\n")
}

func materialKindLabel(lang i18n.Lang, kind recordingwire.ArtifactKind) string {
	switch recordingwire.ArtifactKind(strings.ToLower(strings.TrimSpace(string(kind)))) {
	case recordingwire.ArtifactDoc:
		return i18n.T(lang, "botcard-meeting.material_doc")
	case recordingwire.ArtifactImage:
		return i18n.T(lang, "botcard-meeting.material_image")
	case recordingwire.ArtifactFile:
		return i18n.T(lang, "botcard-meeting.material_file")
	default:
		return i18n.T(lang, "botcard-meeting.material_link")
	}
}

func meetingRecordingURL(webBase, recordingID string) string {
	id := strings.TrimSpace(recordingID)
	if id == "" || strings.TrimSpace(webBase) == "" {
		return ""
	}
	return deeplink.Web(webBase, deeplink.Recording(id))
}

func addMeetingAttendanceControl(card *Card, lang i18n.Lang, data larkmeetingwire.MeetingCard) {
	if data.State != larkmeetingwire.MeetingCardRecording || data.RecordingID == "" {
		return
	}
	if !data.CanSpeak {
		// Persona cannot speak in this meeting and knows why (#28501): say it can only listen, with no switch.
		if data.SpeakUnavailable != "" {
			card.Note(meetingListenOnlyNote(lang, data.SpeakUnavailable))
		}
		return
	}
	if data.Attendance == larkmeetingwire.MeetingCardAttendanceParticipant {
		card.Note(i18n.T(lang, "botcard-meeting.mode_participant"))
		card.Buttons(Btn(
			i18n.T(lang, "botcard-meeting.switch_to_listener"),
			Default,
			map[string]any{
				"a":   "meeting_attendance",
				"rec": string(data.RecordingID),
				"to":  string(larkmeetingwire.MeetingCardAttendanceListener),
			},
		))
		return
	}
	card.Note(i18n.T(lang, "botcard-meeting.mode_listener"))
	card.Buttons(Btn(
		i18n.T(lang, "botcard-meeting.switch_to_participant"),
		Primary,
		map[string]any{
			"a":   "meeting_attendance",
			"rec": string(data.RecordingID),
			"to":  string(larkmeetingwire.MeetingCardAttendanceParticipant),
		},
	))
}

// meetingListenOnlyNote is the live card's line for a meeting Persona can only listen to, for reason why (a reason
// this build does not know reads as the plain listen-only line).
func meetingListenOnlyNote(lang i18n.Lang, why recordingwire.SpeakUnavailable) string {
	switch why {
	case recordingwire.SpeakRealtimeRefused:
		return i18n.T(lang, "botcard-meeting.listen_only_realtime_refused")
	case recordingwire.SpeakVoiceOutdated:
		return i18n.T(lang, "botcard-meeting.listen_only_voice_outdated")
	}
	return i18n.T(lang, "botcard-meeting.listen_only")
}

func addMeetingOpenLink(card *Card, lang i18n.Lang, data larkmeetingwire.MeetingCard) {
	u := meetingRecordingURL(data.WebBase, string(data.RecordingID))
	if u == "" {
		return
	}
	label := i18n.T(lang, "botcard-meeting.open_live")
	if data.State == larkmeetingwire.MeetingCardFinal {
		label = i18n.T(lang, "botcard-meeting.open_minutes")
	}
	card.PageLink(label, u)
}

func cleanNonEmptyLines(items []string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if c := oneLine(s); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func subtractNormalized(items, exclude []string) []string {
	drop := make(map[string]struct{}, len(exclude))
	for _, s := range exclude {
		drop[strings.ToLower(oneLine(s))] = struct{}{}
	}
	out := make([]string, 0, len(items))
	for _, s := range items {
		if _, exists := drop[strings.ToLower(oneLine(s))]; !exists {
			out = append(out, s)
		}
	}
	return out
}
