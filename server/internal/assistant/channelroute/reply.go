package channelroute

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

const ReplyTool = "channel_reply"

// ObserveReplyText evaluates a full, unsplit channel_reply text against Persona's Layer 1
// observation-only visible-write boundary using optional connector-manifest prefixes and autolinks.
func ObserveReplyText(text string, handlePrefixes, autolinks []string) visiblewrite.Result {
	return ObserveReplyEnvelope(text, handlePrefixes, autolinks).Result()
}

// ObserveReplyEnvelope runs deterministic airlock preparation over a channel_reply body and
// returns the full PreparedWrite (including anonymous payload hash and unresolved entity count).
func ObserveReplyEnvelope(text string, handlePrefixes, autolinks []string) visiblewrite.PreparedWrite {
	policy, ok := visiblewrite.LookupBuiltin(ReplyTool)
	if !ok {
		return visiblewrite.PreparedWrite{}
	}
	opts := []visiblewrite.EnvelopeOption{
		visiblewrite.WithChannel(visiblewrite.ChannelChannelReply),
	}
	if len(handlePrefixes) > 0 {
		opts = append(opts, visiblewrite.WithEnvelopeHandlePrefixes(handlePrefixes))
	}
	if len(autolinks) > 0 {
		opts = append(opts, visiblewrite.WithEnvelopeAutolinks(autolinks))
	}
	return visiblewrite.PrepareEnvelope(visiblewrite.NewEnvelope(policy, text, opts...))
}

func (anchors Anchors) SendReply(machine, session string, args []byte, send func(assistantwire.ChannelAnchor, string, channel.SendParams) error) (string, error) {
	text, ref, id, err := parseReply(args)
	if err != nil {
		return "", err
	}
	anchor, found := anchors.Resolve(machine, session, id)
	if !found {
		return "", errors.New("channel_reply requires the original channel anchor in this conversation")
	}
	reply := channel.SendParams{Ref: replyRef(anchor, ref), Text: text, Kind: channel.OutAnswer, ReplyTo: anchor.ReplyTo}
	if err := send(anchor, id, reply); err != nil {
		return "", err
	}
	return "Channel reply sent.", nil
}

func parseReply(data []byte) (text, ref, id string, err error) {
	var input struct {
		Text   string         `json:"text"`
		Ref    jsontext.Value `json:"ref"`
		Anchor jsontext.Value `json:"anchor"`
	}
	if err := jsonv2.Unmarshal(data, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		return "", "", "", errors.New("channel_reply accepts only text, anchor and ref")
	}
	if strings.TrimSpace(input.Text) == "" {
		return "", "", "", errors.New("channel_reply requires non-empty text")
	}
	if input.Ref != nil && (jsonv2.Unmarshal(input.Ref, &ref) != nil || strings.TrimSpace(ref) == "") {
		return "", "", "", errors.New("channel_reply ref must be non-empty")
	}
	if input.Anchor != nil && (jsonv2.Unmarshal(input.Anchor, &id) != nil || strings.TrimSpace(id) == "") {
		return "", "", "", errors.New("channel_reply anchor must be non-empty")
	}
	return input.Text, ref, id, nil
}

func replyRef(anchor assistantwire.ChannelAnchor, ref string) string {
	if ref == "" {
		return "channel-reply-" + rand.Text()
	}
	input := fmt.Appendf(nil, "%q:%q:%s", anchor.Contribution, anchor.ReplyTo, ref)
	return fmt.Sprintf("channel-reply-%x", sha256.Sum256(input))
}
