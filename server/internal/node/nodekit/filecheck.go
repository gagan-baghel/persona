package nodekit

import (
	"os"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// SameFileRead reports whether two file info values name the same file at the same revision for a read: identity
// plus mode, size and modification time.
func SameFileRead(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// ErrFileChanged is the file is not at the revision a download (or a transfer) pinned. The message is what older hubs
// show; the code lets a transfer say so in its own words (docs/protocol/file-transfer.md). It is the shared sentinel
// the node root's file transfers and the computer-use browser downloads return.
var ErrFileChanged = &rpc.Error{Code: proto.CodeFileChanged, Message: "file changed during download; reopen it to try again"}
