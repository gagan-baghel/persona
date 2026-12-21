// Package feishubot talks to a Feishu / Lark open platform app (a custom app with a bot): its long connection for
// events and card callbacks, and the REST calls a bot makes (send, reply, update a card, reactions, resources).
// It knows nothing of the hub; the hub decides what a message means (docs/extensions/bots.md).
package feishubot

import "github.com/nwverse/persona/server/extensions/lark/botcodec"

type Frame = botcodec.Frame
type Header = botcodec.Header

const (
	frameControl = botcodec.FrameControl
	frameData    = botcodec.FrameData
)

func UnmarshalFrame(b []byte) (*Frame, error) { return botcodec.UnmarshalFrame(b) }
