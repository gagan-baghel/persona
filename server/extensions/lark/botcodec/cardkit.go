package botcodec

import (
	"encoding/json"
	"net/url"
	"strconv"

	"github.com/nwverse/persona/server/extensions/lark/botcodec/internal/wire"
)

// CardKit embeds Card JSON 2.0 as a string in both create and update.
func cardData(card string) map[string]string {
	return map[string]string{"type": "card_json", "data": card}
}

// CardCreate encodes a new card entity.
func CardCreate(card string) []byte {
	b, _ := json.Marshal(cardData(card))
	return b
}

type CardWrite = wire.CardWrite

// CardUpdate encodes a replacement for the entire card.
func CardUpdate(id, card string, seq int64) CardWrite {
	return cardWrite(id, "", seq, "card", cardData(card))
}

// CardStream encodes the full text of one streaming element.
func CardStream(id, element, text string, seq int64) CardWrite {
	suffix := "/elements/" + url.PathEscape(element) + "/content"
	return cardWrite(id, suffix, seq, "content", text)
}

// CardSettings encodes streaming mode as a nested JSON string.
func CardSettings(id string, streaming bool, seq int64) CardWrite {
	settings, _ := json.Marshal(map[string]map[string]bool{"config": {"streaming_mode": streaming}})
	return cardWrite(id, "/settings", seq, "settings", string(settings))
}

func cardWrite(id, suffix string, seq int64, field string, value any) CardWrite {
	uuid := "ck-" + id + "-" + strconv.FormatInt(seq, 10)
	b, _ := json.Marshal(map[string]any{field: value, "sequence": seq, "uuid": uuid})
	return CardWrite{Path: "/" + url.PathEscape(id) + suffix, Body: b}
}
