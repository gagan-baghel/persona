package workspace

import (
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// maxUnpackZipFiles/maxUnpackZipBytes are the unpack-side bounds; the node root
// shares the same values for packing (filemake.go maxZipFiles/maxZipBytes).
const (
	maxUnpackZipFiles = 20000
	maxUnpackZipBytes = proto.MaxDirUploadBytes
)

func errNotAFolder(name string) error {
	data, _ := json.Marshal(map[string]any{"name": name})
	return &rpc.Error{Code: proto.CodeExists, Message: fmt.Sprintf("%s already exists and is not a folder", name), Data: data}
}

func errExists(name string) error {
	data, _ := json.Marshal(map[string]any{"name": name})
	return &rpc.Error{Code: proto.CodeExists, Message: fmt.Sprintf("%s already exists", name), Data: data}
}
