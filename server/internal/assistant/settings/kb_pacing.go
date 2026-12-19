package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
)

// KBRewritePacingKey is the knowledge base's rewrite pacing (kb/pacing.go): how often its background steps may rewrite
// chat, project and topic summaries. The document lives in the settings table on its own row, which the knowledge
// component reads (knowledge/kb_pacing.go), so the assistant's root package keeps no field for it; this file holds its
// get and its change for persona_settings. A literal, as the catalog's guards read its keys from the source; it is
// kb.PacingSettingKey (TestKBRewritePacingSetting).
const KBRewritePacingKey = "assistant.kb_rewrite_pacing"

// KBRewritePacing is the pacing in force as its document, every field filled in.
func KBRewritePacing(ctx context.Context, st platform.Store) (string, error) {
	pace, err := storedKBPacing(ctx, st)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(pace)
	return string(raw), err
}

// storedKBPacing is the stored document over the defaults (the defaults without a database or a document).
func storedKBPacing(ctx context.Context, st platform.Store) (kb.Pacing, error) {
	raw, err := storedKBPacingDoc(ctx, st)
	if err != nil {
		return kb.Pacing{}, err
	}
	return kb.ParsePacing(raw)
}

// storedKBPacingDoc is the stored document as stored: nil without a database or a document, an error only when the
// store could not be read.
func storedKBPacingDoc(ctx context.Context, st platform.Store) (json.RawMessage, error) {
	if st == nil {
		return nil, nil
	}
	var raw json.RawMessage
	if _, err := st.Setting(ctx, KBRewritePacingKey, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// SetKBRewritePacing builds the change for assistant.kb_rewrite_pacing (adaptSettingsChange's shape): the document
// replaces the stored one, and a field it leaves out takes its default. On a no-op it returns a summary and no card.
func SetKBRewritePacing(ctx context.Context, raw json.RawMessage, st platform.Store) (summary string, cardText func(i18n.Lang) string, apply func(context.Context) (string, error), err error) {
	next, err := kb.ParsePacing(raw)
	if err != nil {
		return "", nil, nil, err
	}
	stored, err := storedKBPacingDoc(ctx, st)
	if err != nil { // the store could not be read: what the change replaces is unknown, so it is not made
		return "", nil, nil, err
	}
	will, _ := json.Marshal(next)
	before, err := kb.ParsePacing(stored)
	unreadable := err != nil // a stored document this version cannot read is replaced, even by the defaults it runs by
	was, _ := json.Marshal(before)
	if !unreadable && bytes.Equal(was, will) {
		return KBRewritePacingKey + " is unchanged", nil, nil, nil
	}
	if st == nil {
		return "", nil, nil, errors.New("no database on this hub")
	}
	cardText = func(l i18n.Lang) string {
		if unreadable {
			return i18n.T(l, "assistant-settings_tool.replace_kb_rewrite_pacing", i18n.Args{"settings": kbPacingChanges(nil, will)})
		}
		return i18n.T(l, "assistant-settings_tool.change_kb_rewrite_pacing", i18n.Args{"changes": kbPacingChanges(was, will)})
	}
	apply = func(ctx context.Context) (string, error) {
		if err := st.PutSetting(ctx, KBRewritePacingKey, json.RawMessage(will)); err != nil {
			return "", err
		}
		return KBRewritePacingKey + " saved; the knowledge base goes by it within five minutes.", nil
	}
	return "", cardText, apply, nil
}

// KBRewritePacingGet is persona_settings' get of assistant.kb_rewrite_pacing over the store store returns.
func KBRewritePacingGet(store func() platform.Store) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) { return KBRewritePacing(ctx, store()) }
}

// KBRewritePacingSet is persona_settings' set of assistant.kb_rewrite_pacing: SetKBRewritePacing over the store store
// returns, its change made by adapt (the root's adaptSettingsChange, whose change type this package does not name).
func KBRewritePacingSet[C any](store func() platform.Store, adapt func(string, func(i18n.Lang) string, func(context.Context) (string, error), error) (C, error)) func(context.Context, json.RawMessage) (C, error) {
	return func(ctx context.Context, raw json.RawMessage) (C, error) {
		return adapt(SetKBRewritePacing(ctx, raw, store()))
	}
}

// kbPacingChanges is what a change sets differently, field by field in the document's order, as the approval card
// says it: "project_cooldown: 4h → 2h; merge_batch: 20 → 10" (durations without their zero minutes and seconds).
// Without was (nothing readable to change), every field as it will be: "chat_min_interval: 3h; chat_min_lines: 50; …".
func kbPacingChanges(was, will []byte) string {
	before := map[string]any{}
	_ = json.Unmarshal(was, &before)
	dec := json.NewDecoder(bytes.NewReader(will))
	var parts []string
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return string(will)
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		key, _ := tok.(string)
		var after any
		if dec.Decode(&after) != nil {
			break
		}
		if was == nil {
			parts = append(parts, fmt.Sprintf("%s: %s", key, shortPacingValue(after)))
		} else if old := before[key]; fmt.Sprint(old) != fmt.Sprint(after) {
			parts = append(parts, fmt.Sprintf("%s: %s → %s", key, shortPacingValue(old), shortPacingValue(after)))
		}
	}
	return strings.Join(parts, "; ")
}

// shortPacingValue writes a duration as people do ("3h", "1h30m", "45m", "0s"), any other value as it is.
func shortPacingValue(v any) string {
	s := fmt.Sprint(v)
	if _, ok := v.(string); ok && strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
		if strings.HasSuffix(s, "h0m") {
			s = strings.TrimSuffix(s, "0m")
		}
	}
	return s
}
