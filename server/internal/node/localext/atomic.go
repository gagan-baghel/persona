package localext

import (
	"bytes"

	"github.com/nwverse/persona/server/internal/localpath"
)

// WriteAtomic writes b to path through a temporary file beside it. It is the
// same atomic-write seam the node root uses (localpath.WriteAtomic), so the
// dream/card cores keep their exact publish behavior without importing the
// node root.
func WriteAtomic(path string, b []byte) error { return localpath.WriteAtomic(path, bytes.NewReader(b)) }

// OK is the node RPC success envelope the memory operations return.
func OK(err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}
