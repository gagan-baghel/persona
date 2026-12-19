package assistantwire

import (
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/kbwire"
)

const (
	// MethodKBPutDoc creates or updates a controlled knowledge-base document (kb.write).
	MethodKBPutDoc = "kb.put_doc"
	// MethodKBExtensionPutDoc is how the manager hands the assistant an extension's kb.put_doc in a
	// KBExtensionUpdate envelope naming the extension. Not on the extension allowlist.
	MethodKBExtensionPutDoc = "kb.extension_put_doc"
	// MethodKBCLIPutDoc is `personad kb put-doc`: the owner's official credential-free CLI write from a script on a
	// computer. The CLI reaches the local node's socket (nodeclient.KBPutDocKind, the same string), the node forwards
	// the call on its authenticated link, and the knowledge module answers it with the owner's PutUserDoc (writer
	// "user") — the same engine contract as PUT /api/v1/kb/docs/{id}/content with a full role (#19192). It is not an
	// extension call and never carries an extension identity.
	MethodKBCLIPutDoc = "kb.cli_put_doc"
)

// KBExtensionPutDocMethod carries a kbwire.DocWrite in the manager's envelope.
var KBExtensionPutDocMethod = buswire.Method[KBExtensionUpdate, kbwire.DocWriteResult]{Name: MethodKBExtensionPutDoc}

// KBCLIPutDocMethod carries a kbwire.DocWrite directly (the CLI builds the same payload the HTTP route accepts).
var KBCLIPutDocMethod = buswire.Method[kbwire.DocWrite, kbwire.DocWriteResult]{Name: MethodKBCLIPutDoc}

func init() {
	Routes = append(Routes, "PUT /api/v1/kb/docs/{id}/content")
}
