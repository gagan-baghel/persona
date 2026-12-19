package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/inboxdelta"
)

func writeInboxSourceOptions(w http.ResponseWriter, answers []listAnswer) {
	type key struct{ source, label string }
	seen := make(map[key]bool)
	out := assistantwire.InboxSourceOptions{SourceOptions: []assistantwire.InboxSourceChoice{}}
	answered := false
	for _, answer := range answers {
		var options assistantwire.InboxSourceOptions
		if !answer.ok() || json.Unmarshal(answer.body, &options) != nil || options.SourceOptions == nil {
			continue
		}
		answered = true
		for _, option := range options.SourceOptions {
			k := key{option.Source, option.SourceLabel}
			if !seen[k] {
				seen[k] = true
				out.SourceOptions = append(out.SourceOptions, option)
			}
		}
	}
	if !answered {
		writeMerged(w, "source_options", answers)
		return
	}
	slices.SortFunc(out.SourceOptions, assistantwire.CompareInboxSourceOptions)
	writeJSON(w, out)
}

// inboxStoredSourceMerge reads only the managers' source-presence facts.
// A partial list cannot establish that an archive is empty.
func inboxStoredSourceMerge(key string, answers []listAnswer) map[string]json.RawMessage {
	if key != "items" {
		return nil
	}
	return inboxdelta.StoredSources(len(answers), func(i int) (json.RawMessage, bool) {
		a := &answers[i]
		if !a.ok() {
			return nil, false
		}
		s, use := a.rawScan(key)
		if use == scanDecode {
			return nil, bytes.Contains(a.body, []byte(`"stored_sources"`))
		}
		for _, member := range s.members {
			if string(member.key) == "stored_sources" {
				return member.val, true
			}
		}
		return nil, false
	})
}
