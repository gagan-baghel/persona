package node

import (
	"bytes"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textlang"
	"github.com/nwverse/persona/server/internal/transcript"
)

// markTextLang marks each assistant reply in items with the language it is written in (proto.Item.TextLang,
// textlang.Of; #21695): an app offers Translate under a reply only when it is not in the app's language. The node
// marks it on every path that hands items to the hub (pages, single items, windows, live pushes, a runtime's batches);
// the hub only forwards it, as its program does not link textlang (depguard). Read off the text, so old lines get it
// too; a clipped reply is read without the clip note. A quiet heartbeat's text is rewritten by the hub in the reader's
// language, so it is left unmarked. It reports whether it marked any.
func markTextLang(items []proto.Item) bool {
	marked := false
	for i := range items {
		it := &items[i]
		if it.Role != "assistant" || it.Kind != proto.KindText || it.Text == "" || it.CodexHeartbeatQuiet || it.TextLang != "" {
			continue
		}
		if lang := textlang.Of(transcript.Unclipped(*it)); lang != "" {
			it.TextLang = lang
			marked = true
		}
	}
	return marked
}

// markTextLangRaw is markTextLang for the items under field of a runtime's batch; a batch with no assistant item,
// or one that does not read as items, passes as it came.
func markTextLangRaw(raw json.RawMessage, field string) json.RawMessage {
	if !bytes.Contains(raw, []byte(`"assistant"`)) {
		return raw
	}
	var batch map[string]json.RawMessage
	var items []proto.Item
	if json.Unmarshal(raw, &batch) != nil || json.Unmarshal(batch[field], &items) != nil || !markTextLang(items) {
		return raw
	}
	b, err := json.Marshal(items)
	if err != nil {
		return raw
	}
	batch[field] = b
	out, err := json.Marshal(batch)
	if err != nil {
		return raw
	}
	return out
}
