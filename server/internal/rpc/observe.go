package rpc

import "bytes"

// FrameKind identifies the envelope on one side of a Peer.
type FrameKind string

const (
	FrameRequest FrameKind = "request"
	FrameEvent   FrameKind = "event"
	FrameReply   FrameKind = "reply"
	frameMessage FrameKind = "message"
)

// FrameObservation describes one complete RPC envelope, regardless of how it was transported.
// Bytes excludes line delimiters and the headers of negotiated lane frames.
type FrameObservation struct {
	Inbound      bool
	Kind         FrameKind
	Name, Detail string // Name is the method or event, empty for replies without a pending request
	Bytes        int
}

type frameLabel struct {
	kind         FrameKind
	name, detail string
	unmatchedID  MessageID // only used by the legacy write-rejection diagnostic
}

func (l frameLabel) output(size int) FrameObservation {
	return FrameObservation{Kind: l.kind, Name: l.name, Detail: l.detail, Bytes: size}
}

func (l frameLabel) rejectedOp() string {
	if l.unmatchedID != "" {
		return string(l.unmatchedID)
	}
	return l.name
}

func (m message) writeLabel(detail string) frameLabel {
	switch {
	case m.Method != "":
		return frameLabel{kind: FrameRequest, name: m.Method, detail: detail}
	case m.Event != "":
		return frameLabel{kind: FrameEvent, name: m.Event}
	case m.ID != "":
		return frameLabel{kind: FrameReply, unmatchedID: m.ID}
	default:
		return frameLabel{kind: frameMessage}
	}
}

func (p *Peer) observeInput(observe func(FrameObservation), m message, size int) {
	frame := m.writeLabel("").output(size)
	frame.Inbound = true
	if frame.Kind == FrameReply {
		p.mu.Lock()
		call := p.pending[string(m.ID)]
		frame.Name, frame.Detail = call.method, call.detail
		if frame.Name == "" && string(m.ID) == p.lanesCall {
			frame.Name = lanesMethod
		}
		p.mu.Unlock()
	}
	observe(frame)
}

func trimLineBreak(b []byte) []byte {
	if line, ok := bytes.CutSuffix(b, newline); ok {
		return dropCR(line)
	}
	return b
}
