package inboxcontext

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/proto"
)

// HandoffOpSeed builds the deterministic client-op fallback seed for an inbox hand-off.
// When images is empty, the seed is unchanged for backward compatibility with text-only callers.
// When images is non-empty, each image's mime and data are length-framed into SHA-256 without copying.
func HandoffOpSeed(id, text string, images []proto.Image) string {
	base := "inbox handoff\n" + id + "\n" + text
	if len(images) == 0 {
		return base
	}
	h := sha256.New()
	var buf [8]byte
	writeLen := func(n int) {
		binary.BigEndian.PutUint64(buf[:], uint64(n))
		_, _ = h.Write(buf[:])
	}
	writeLen(len(images))
	for _, img := range images {
		writeLen(len(img.Mime))
		_, _ = io.WriteString(h, img.Mime)
		writeLen(len(img.Data))
		_, _ = io.WriteString(h, img.Data)
	}
	return base + "\nimages:" + hex.EncodeToString(h.Sum(nil))
}

// DecodeHandoffBody decodes a hand-off JSON body up to proto.MessageBodyLimit (writing 413/400 on error).
func DecodeHandoffBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := reqbody.DecodeLarge(w, r, dst, proto.MessageBodyLimit); err != nil {
		reqbody.WriteErr(w, err, err)
		return false
	}
	return true
}

// HandoffSendParams builds the session.send_once parameter map for a hand-off, attaching images only when non-empty.
func HandoffSendParams(sessionID, text, op string, images []proto.Image) map[string]any {
	p := map[string]any{"session_id": sessionID, "text": text, "client_msg_id": op}
	if len(images) > 0 {
		p["images"] = images
	}
	return p
}
