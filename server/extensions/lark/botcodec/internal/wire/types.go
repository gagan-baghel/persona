// Package wire defines Lark bot event envelopes and encoded card writes.
//
//persona:layer contract
package wire

// PayloadType is field 7 of a frame. Keep unrecognized values verbatim so
// acknowledgements echo the original envelope even for newer peers.
type PayloadType string

const (
	PayloadUnspecified PayloadType = ""
	PayloadJSON        PayloadType = "json"
)

func (p PayloadType) Valid() bool {
	return p == PayloadUnspecified || p == PayloadJSON
}

// Frame is a pbbp2.Frame on the bot's long connection.
type Frame struct {
	SeqID           uint64
	LogID           uint64
	Service         int32
	Method          int32 // FrameControl | FrameData
	Headers         []Header
	PayloadEncoding string
	PayloadType     PayloadType
	Payload         []byte
	LogIDNew        string
}

type Header struct {
	Key, Value string
}

const (
	FrameControl = 0
	FrameData    = 1
)

// CardWrite pairs the escaped path relative to the cards endpoint with
// its JSON body. The UUID uses the original, unescaped card ID.
type CardWrite struct {
	Path string
	Body []byte
}
