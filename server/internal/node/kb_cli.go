package node

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// `personad kb put-doc` arrives on node.sock as kind nodeclient.KBPutDocKind with the marshalled kbwire.DocWrite
// as Input. The node is the same credential-free local channel `personad notify` uses: the socket is 0600 in the
// user's data directory, and the node forwards the call on its authenticated link to the machine's manager. The
// manager's knowledge module answers kb.cli_put_doc with the owner's PutUserDoc (writer "user"), reusing every
// #19192 contract; the node never inspects or rewrites the document fields.
//
// The call is not spooled or retried: a caller that got no reply must not send the write again automatically (the
// manager's SHA-256 idempotency makes an explicit retry safe, and the CLI reports the outcome).

// kbPutDocCallTimeout bounds the node→manager call; the CLI waits at least as long on its socket connection.
const kbPutDocCallTimeout = 5 * time.Minute

// kbPutDocSockReply is the one-line JSON answer the node writes back to `personad kb put-doc`. It is the local
// socket DTO for this command (the CLI decodes the same shape into its own unexported type); Result is the
// manager's kbwire.DocWriteResult JSON when OK.
type kbPutDocSockReply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Code   string          `json:"code,omitempty"`
}

// handleKBPutDocCLI forwards one `personad kb put-doc` request and wraps the manager's answer in the socket envelope.
func (n *Node) handleKBPutDocCLI(ctx context.Context, req sockRequest) kbPutDocSockReply {
	if n.peer == nil {
		return kbPutDocSockReply{OK: false, Code: "unavailable", Error: "this node is not connected to a hub"}
	}
	callCtx, cancel := context.WithTimeout(ctx, kbPutDocCallTimeout)
	defer cancel()
	var result json.RawMessage
	if err := n.peer.Call(callCtx, assistantwire.MethodKBCLIPutDoc, req.Input, &result); err != nil {
		code := "failed"
		var rpcErr *rpc.Error
		if errors.As(err, &rpcErr) && rpcErr.Code != "" {
			code = rpcErr.Code
		}
		n.logf("kb put-doc cli: %v", err)
		return kbPutDocSockReply{OK: false, Code: code, Error: err.Error()}
	}
	if len(result) == 0 {
		return kbPutDocSockReply{OK: false, Code: "unavailable", Error: "the hub answered the document write with no result"}
	}
	return kbPutDocSockReply{OK: true, Result: result}
}
