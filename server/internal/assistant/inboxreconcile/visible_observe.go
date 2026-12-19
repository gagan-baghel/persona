package inboxreconcile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

var (
	inboxObserveMu   sync.RWMutex
	inboxObserveLogf = log.Printf
)

// ObserveSuggestDraft evaluates an inbox_suggest draft against Persona's Layer 1 observation-only
// visible-write boundary. Only human-external reply drafts (kind == "reply") cross the boundary;
// non-reply kinds (agent, handoff, conclusion, todo, empty) return Checked() == false.
// changesJSON may be empty, a raw JSON array of change entries (`[{"value":"..."}]`), or a JSON
// object containing a `"changes"` array. Malformed JSON fails open so `text` is still observed.
func ObserveSuggestDraft(kind, text string, changesJSON []byte, opts ...visiblewrite.PrepareOption) visiblewrite.Result {
	if strings.TrimSpace(kind) != "reply" {
		return visiblewrite.Result{}
	}
	policy, ok := visiblewrite.LookupBuiltin("inbox_suggest")
	if !ok {
		return visiblewrite.Result{}
	}
	payload := buildInboxSuggestArgsJSON(text, changesJSON)
	allOpts := make([]visiblewrite.PrepareOption, 0, 1+len(opts))
	allOpts = append(allOpts, visiblewrite.WithArgsJSON(payload))
	allOpts = append(allOpts, opts...)
	return visiblewrite.PrepareVisibleWrite(policy, allOpts...)
}

// observeSuggestDraftLive runs Layer 1 observation on a validated inbox_suggest reply draft and
// emits strictly anonymous observation codes, counts, and short draft hash when findings are present.
func observeSuggestDraftLive(kind, text string) {
	res := ObserveSuggestDraft(kind, text, nil)
	if !res.HasFindings() {
		return
	}
	inboxObserveMu.RLock()
	logf := inboxObserveLogf
	inboxObserveMu.RUnlock()
	if logf == nil {
		return
	}
	obs := res.Observations()
	codes := make([]string, 0, len(obs))
	for _, o := range obs {
		codes = append(codes, fmt.Sprintf("%s:%d", o.Code, o.Count))
	}
	var extra []string
	if policy, ok := visiblewrite.LookupBuiltin("inbox_suggest"); ok {
		prep := visiblewrite.PrepareEnvelope(visiblewrite.NewEnvelope(policy, text))
		summary := prep.TelemetrySummary("")
		if h := summary.ShortDraftHash(); h != "" {
			extra = append(extra, "draft_hash="+h)
		}
		if n := summary.UnresolvedEntities(); n > 0 {
			extra = append(extra, fmt.Sprintf("unresolved_entities=%d", n))
		}
	}
	if len(extra) > 0 {
		logf("visiblewrite: surface=inbox_suggest tool=inbox_suggest observations=%s %s", strings.Join(codes, ","), strings.Join(extra, " "))
		return
	}
	logf("visiblewrite: surface=inbox_suggest tool=inbox_suggest observations=%s", strings.Join(codes, ","))
}

func buildInboxSuggestArgsJSON(text string, changesJSON []byte) []byte {
	doc := map[string]any{}
	if strings.TrimSpace(text) != "" {
		doc["text"] = text
	}
	trimmed := bytes.TrimSpace(changesJSON)
	if len(trimmed) > 0 {
		switch trimmed[0] {
		case '[':
			var arr []any
			if json.Unmarshal(trimmed, &arr) == nil && len(arr) > 0 {
				doc["changes"] = arr
			}
		case '{':
			var obj map[string]any
			if json.Unmarshal(trimmed, &obj) == nil {
				if rawChanges, ok := obj["changes"]; ok && rawChanges != nil {
					doc["changes"] = rawChanges
				}
				if _, hasText := doc["text"]; !hasText {
					if t, ok := obj["text"].(string); ok && strings.TrimSpace(t) != "" {
						doc["text"] = t
					}
				}
			}
		}
	}
	if len(doc) == 0 {
		return nil
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		return nil
	}
	return encoded
}
