package feishubot

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/extensions/lark/botcodec"
)

// CardKit (open.feishu.cn "Card entity"): a card made first and sent by its id (CardEntityContent as an interactive
// message's content), which can then be written into without sending the message again: the progress card's live text
// is streamed into it and comes in letter by letter (the module's stream.go). Every write carries a sequence
// that must grow for the card and a uuid; a message sent with an entity is still updated whole by UpdateCard (PATCH on
// the message), which replaces the entity's content too. Needs the app's cardkit:card:write.

// codeUUIDUsed: a write's uuid was used a moment ago, so this is a retry of one that landed.
const codeUUIDUsed = 200770

const cardsPath = "/open-apis/cardkit/v1/cards"
const cardContentType = "application/json; charset=utf-8"

// CardCreate makes a card entity of card (its JSON 2.0) and returns its id. An entity never sent costs nothing, so a
// create that is retried is harmless.
func (c *Client) CardCreate(ctx context.Context, card string) (string, error) {
	var out struct {
		CardID string `json:"card_id"`
	}
	err := c.callBody(ctx, "create card", http.MethodPost, cardsPath,
		botcodec.CardCreate(card), cardContentType, &out, true)
	return out.CardID, err
}

// CardUpdate writes the whole card into entity id.
func (c *Client) CardUpdate(ctx context.Context, id, card string, seq int64) error {
	return c.cardWrite(ctx, "update card entity", http.MethodPut, botcodec.CardUpdate(id, card, seq))
}

// CardStream writes text, the element's whole text, into element of entity id while it streams: what text adds to
// what the element had shows letter by letter.
func (c *Client) CardStream(ctx context.Context, id, element, text string, seq int64) error {
	return c.cardWrite(ctx, "stream card", http.MethodPut, botcodec.CardStream(id, element, text, seq))
}

// CardSettings turns entity id's streaming on or off.
func (c *Client) CardSettings(ctx context.Context, id string, streaming bool, seq int64) error {
	return c.cardWrite(ctx, "card settings", http.MethodPatch, botcodec.CardSettings(id, streaming, seq))
}

// cardWrite is one write into an entity; a retry finding its uuid used landed the first time.
func (c *Client) cardWrite(ctx context.Context, op, method string, write botcodec.CardWrite) error {
	err := c.callBody(ctx, op, method, cardsPath+write.Path, write.Body, cardContentType, nil, true)
	if errorCode(err) == codeUUIDUsed {
		return nil
	}
	return err
}
