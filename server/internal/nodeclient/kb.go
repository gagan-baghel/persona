package nodeclient

import "github.com/nwverse/persona/server/internal/assistantwire"

// `personad kb put-doc` (internal/kbcli) reaches the resident node through node.sock like `personad notify` and
// `personad ask`: the short-lived CLI sends one request line and reads one answer line. The socket file is 0600 in
// the user's data directory, so only processes running as the same user can call it; the node then forwards the
// write on its authenticated link to the manager, which applies the owner's PutUserDoc contract. The command never
// reads a hub token or hub.json.
//
// KBPutDocKind is the node.sock request kind; the node forwards the same name as the node-link bus method
// (assistantwire.MethodKBCLIPutDoc), the same shared-name pattern direction.file uses (DirectionFileKind). The
// one-line reply envelope is a local socket DTO owned by the two ends (internal/kbcli and internal/node) as
// unexported types, so this frozen-count package gains no exported record.
const KBPutDocKind = assistantwire.MethodKBCLIPutDoc
