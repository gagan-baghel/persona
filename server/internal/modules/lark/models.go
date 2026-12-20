package lark

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func (s core) botModels(ctx context.Context, f FeishuFeatures, messageID, cmd, model, root, parent string) {
	l := s.botLang(ctx)
	note := func(key string, args ...i18n.Args) {
		s.botNote(ctx, messageID, i18n.T(l, "assistant-feishu_cards."+key, args...))
	}
	if !f.Main {
		note("main_off")
		return
	}
	t := s.botTargetFor(root, parent)
	if t.Kind != targetMain && t.Kind != targetPersona {
		note("model_unavailable")
		return
	}
	rt, err := s.h.ResolveTarget(ctx, t)
	if err != nil {
		note("model_unavailable")
		return
	}
	if rt.IsNew {
		note("model_new")
		return
	}
	t.MachineID, t.SessionID = rt.Machine, rt.Session.SessionID
	if cmd == "/modelchange" && model == "" {
		note("model_change_usage")
		return
	}
	ctx = i18n.With(ctx, l)
	cat, err := s.h.SessionModelCatalog(ctx, assistantwire.ChatModelQuery{IncludeListed: true, Target: t, Lang: string(l), Candidate: model})
	if err != nil {
		note("model_error", i18n.Args{"error": i18n.Localize(err, l)})
		return
	}
	if cmd == "/modelchange" {
		if !cat.CandidateListed {
			note("model_change_unknown", i18n.Args{"model": model})
			return
		}
		result, err := s.h.SwitchSessionModel(ctx, assistantwire.ChatModelSwitchReq{Target: t, MessageID: assistantwire.ChatMessageID(messageID), ListedLauncher: cat.Launcher, Patch: assistantwire.ChatModelPatch{Model: model}})
		if err != nil {
			note("model_error", i18n.Args{"error": i18n.Localize(err, l)})
			return
		}
		switch result.Outcome {
		case assistantwire.ChatSwitched:
			note("model_change_done", i18n.Args{"model": model})
		case assistantwire.ChatQueued:
			note("model_queued")
		case assistantwire.ChatSwitching:
			note("model_switching")
		default:
			text := i18n.T(l, cmp.Or(result.ReasonKey, "assistant-feishu_cards.model_refused"))
			for _, alt := range result.Alternatives {
				text += "\n• " + strings.TrimSpace(alt.Runtime+" "+alt.Model+" "+alt.Effort)
			}
			s.botNote(ctx, messageID, text)
		}
		return
	}
	launcher, current, res := cat.Launcher, cat.Current.Model, cat.Listed
	var b strings.Builder
	b.WriteString(i18n.T(l, "assistant-feishu_cards.model_list_title"))
	fmt.Fprintf(&b, "\n%s", i18n.T(l, "assistant-feishu_cards.model_list_launcher", i18n.Args{"launcher": launcher}))
	if current != "" {
		fmt.Fprintf(&b, "\n%s", i18n.T(l, "assistant-feishu_cards.model_list_current", i18n.Args{"model": current}))
	}
	if len(res.Models) == 0 {
		fmt.Fprintf(&b, "\n%s", i18n.T(l, "assistant-feishu_cards.model_list_empty"))
	} else {
		for _, m := range res.Models {
			if m.ID == "" {
				continue
			}
			line := "\n• " + m.ID
			if b.Len()+len(line) > 16000 {
				fmt.Fprintf(&b, "\n%s", i18n.T(l, "assistant-feishu_cards.model_list_truncated"))
				break
			}
			b.WriteString(line)
		}
	}
	fmt.Fprintf(&b, "\n%s", i18n.T(l, "assistant-feishu_cards.model_list_hint"))
	s.botNote(ctx, messageID, b.String())
}

type modelDelivery struct {
	target botTarget
	rt     resolvedTarget
	body   string
	start  *proto.ExecutionSpec
}

func (s core) handleModel(ctx context.Context, ev botcard.MessageEvent, content botcard.Content, t botTarget, topic *feishuTopic, f FeishuFeatures) bool {
	d, matched := s.prepareModel(ctx, ev, content, t, topic, f)
	if d == nil {
		return matched
	}
	content.Text = d.body
	l := s.botLang(ctx)
	if err := s.sendResolved(i18n.With(ctx, l), &ev, content, d.target, topic, d.rt, d.start); err != nil {
		s.logf("bots: model send: %v", err)
		s.botNoteTo(ctx, topic.target(), ev.Message.MessageID, modelSendFailure(l, err, len(content.Media) > 0))
	}
	return true
}

// A matched command with no delivery has already been answered. Otherwise
// callers can wrap the body for a to-do without resolving the target again.
func (s core) prepareModel(ctx context.Context, ev botcard.MessageEvent, content botcard.Content, t botTarget, topic *feishuTopic, f FeishuFeatures) (*modelDelivery, bool) {
	words := content.Text
	if topic != nil {
		words = openingCommandWords(ev, content)
	}
	if ev.Message.MessageType == "post" && len(content.Media) > 0 {
		// Inline media can touch the preceding command without a space.
		words = strings.NewReplacer("[图片]", " [图片]", "[视频]", " [视频]").Replace(words) // i18n-ignore: botcard media marker
	}
	word, _, ok := parseBotCommand(words)
	verb := modelWord(word)
	if !ok || reservedModelWord(verb) {
		return nil, false
	}
	l := s.botLang(ctx)
	id := ev.Message.MessageID
	note := func(text string) {
		if t.Kind == targetMain && topic != nil {
			text = i18n.T(l, "assistant-feishu.main_chat") + "\n" + text
		}
		s.botNoteTo(ctx, topic.target(), id, text)
	}
	explicit := modelVerb(verb)
	if t.Agent() {
		if word == "/rt" && topic == nil {
			note(i18n.T(l, "assistant-feishu_cards.model_unavailable"))
			return nil, true
		}
		return nil, false
	}
	if err := s.botAllowed(l, f, t); err != nil {
		if explicit {
			note(err.Error())
		}
		return nil, explicit
	}
	ctx = i18n.With(ctx, l)
	rt, err := s.resolveBotTarget(ctx, t)
	var cat assistantwire.ChatModelCatalog
	if err == nil {
		// The catalog needs the resolved machine. A new start still needs
		// the original binding to distinguish an automatic backup from a pin.
		query := t
		query.MachineID, query.SessionID = rt.Machine, rt.Session.SessionID
		if !rt.IsNew {
			t = query
		}
		cat, err = s.h.SessionModelCatalog(ctx, assistantwire.ChatModelQuery{Target: query, Lang: string(l), IncludeListed: false})
	}
	if err != nil {
		if explicit {
			note(i18n.T(l, "assistant-feishu_cards.model_unavailable"))
		}
		return nil, explicit
	}
	c, matched := modelCommandFor(words, cat)
	if !matched {
		return nil, false
	}
	payload := c.body != "" || len(content.Media) > 0
	switch {
	case c.problem != "":
		note(i18n.T(l, c.problem))
		return nil, true
	case c.query:
		if payload {
			note(i18n.T(l, "assistant-feishu_cards.model_invalid"))
		} else {
			note(renderModelCatalog(l, cat))
		}
		return nil, true
	}
	var start *proto.ExecutionSpec
	if !c.literal {
		if rt.IsNew {
			if !payload {
				note(i18n.T(l, "assistant-feishu_cards.model_first"))
				return nil, true
			}
			if !c.reset {
				start = &c.patch
			}
		} else {
			res, err := s.h.SwitchSessionModel(ctx, assistantwire.ChatModelSwitchReq{Target: t, MessageID: assistantwire.ChatMessageID(id), Reset: c.reset, Patch: assistantwire.ChatModelPatch(c.patch)})
			if err != nil {
				res = assistantwire.ChatModelSwitchResult{ReasonKey: modelErrorKey(err)}
			}
			reply := modelReceipt(l, res)
			allowed := res.Outcome == assistantwire.ChatSwitched || res.Outcome == assistantwire.ChatSwitching
			if payload && !allowed {
				reply += "\n" + i18n.T(l, "assistant-feishu_cards.model_unsent")
			}
			note(reply)
			if !allowed || !payload {
				return nil, true
			}
		}
	}
	return &modelDelivery{target: t, rt: rt, body: c.body, start: start}, true
}

// Transport errors can contain private paths or provider responses.
func modelSendFailure(l i18n.Lang, err error, media bool) string {
	var m *i18n.Message
	text := i18n.T(l, "assistant-feishu_cards.model_unsent")
	if errors.As(err, &m) {
		if strings.HasPrefix(m.Key, "assistant-feishu_cards.model_") {
			return i18n.T(l, m.Key) + "\n" + text
		}
		if len(m.Args) == 0 {
			return clip(oneLine(m.Text(l)), 200) + "\n" + text
		}
	}
	if media {
		return i18n.T(l, "assistant-feishu_cards.model_media_failed") + "\n" + text
	}
	return text
}

func modelErrorKey(err error) string {
	var m *i18n.Message
	if errors.As(err, &m) && strings.HasPrefix(m.Key, "assistant-feishu_cards.model_") {
		return m.Key
	}
	return "assistant-feishu_cards.model_refused"
}

func modelSpecText(s proto.ExecutionSpec) string {
	part := func(v string) string {
		if v == "" {
			return "–"
		}
		return v
	}
	return strings.Join([]string{part(s.Runtime), channelSelector(s.Channel), part(s.Model), part(s.Effort)}, " · ")
}

func modelReceipt(l i18n.Lang, r assistantwire.ChatModelSwitchResult) string {
	switch r.Outcome {
	case assistantwire.ChatSwitched:
		return i18n.T(l, "assistant-feishu_cards.model_applied")
	case assistantwire.ChatSwitching:
		return i18n.T(l, "assistant-feishu_cards.model_switching")
	case assistantwire.ChatQueued:
		return i18n.T(l, "assistant-feishu_cards.model_queued")
	}
	key := r.ReasonKey
	if !strings.HasPrefix(key, "assistant-feishu_cards.model_") {
		key = "assistant-feishu_cards.model_refused"
	}
	return i18n.T(l, key) + modelAlternatives(r.Alternatives)
}

func modelAlternatives(alts []proto.ExecutionSpec) string {
	var out string
	for _, a := range alts[:min(3, len(alts))] {
		out += "\n→ " + modelSpecText(a)
	}
	return out
}

func renderModelCatalog(l i18n.Lang, cat assistantwire.ChatModelCatalog) string {
	state := i18n.T(l, "assistant-feishu_cards.model_fixed")
	if cat.Default {
		state = i18n.T(l, "assistant-feishu_cards.model_default")
	}
	if cat.Running {
		state += " · " + i18n.T(l, "assistant-feishu_cards.model_running")
	}
	if cat.Switching {
		state += " · " + i18n.T(l, "assistant-feishu_cards.model_transferring")
	}
	var names []string
	for _, a := range cat.Aliases {
		word := "/" + a.Name
		if !reservedModelWord(word) && !modelVerb(word) && !slices.Contains(names, word) {
			names = append(names, word)
		}
	}
	var b strings.Builder
	b.WriteString(i18n.T(l, "assistant-feishu_cards.model_summary", i18n.Args{"state": state, "current": modelSpecText(cat.Current), "efforts": strings.Join(cat.Efforts, " / "), "aliases": cmp.Or(strings.Join(names, " "), "–")}))
	for _, row := range modelRows(cat.Choices) {
		spec := row.spec
		spec.Effort = strings.Join(row.efforts, "/")
		line := "\n• " + modelSpecText(spec)
		if row.blocked {
			reason := cmp.Or(row.reason, i18n.T(l, "assistant-feishu_cards.model_blocked"))
			line += " · " + reason + modelAlternatives(row.alts)
		}
		if b.Len()+len(line) > 16000 {
			return b.String() + "\n" + i18n.T(l, "assistant-feishu_cards.model_list_truncated")
		}
		b.WriteString(line)
	}
	return b.String()
}

type modelRow struct {
	spec    proto.ExecutionSpec
	blocked bool
	efforts []string
	reason  string
	alts    []proto.ExecutionSpec
}

// Keep catalog order within each group and list usable choices first.
func modelRows(choices []proto.CombinationVerdict) []modelRow {
	var rows []modelRow
	for _, blocked := range []bool{false, true} {
		index := map[proto.ExecutionSpec]int{}
		for _, v := range choices {
			if (v.Level == proto.CombinationBlocked) != blocked {
				continue
			}
			spec := v.Spec
			spec.Effort = ""
			i, ok := index[spec]
			if !ok {
				i = len(rows)
				index[spec] = i
				rows = append(rows, modelRow{spec: spec, blocked: blocked})
			}
			row := &rows[i]
			if e := v.Spec.Effort; e != "" && !slices.Contains(row.efforts, e) {
				row.efforts = append(row.efforts, e)
			}
			if !blocked {
				continue
			}
			if len(v.Reasons) > 0 && row.reason == "" {
				row.reason = strings.TrimSpace(v.Reasons[0].Text)
				if spec.Channel != "" {
					row.reason = strings.ReplaceAll(row.reason, spec.Channel, channelSelector(spec.Channel))
				}
			}
			for _, alt := range v.Alternatives {
				if len(row.alts) == 3 {
					break
				}
				if !slices.Contains(row.alts, alt) {
					row.alts = append(row.alts, alt)
				}
			}
		}
	}
	return rows
}
