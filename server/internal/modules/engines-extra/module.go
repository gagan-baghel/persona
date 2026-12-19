// Package enginesextra provides the manager manifest for the node's optional Tern and Rex drivers.
// The node composition root (internal/modules/all/node) registers the trusted ternhost and rexhost
// adapters through internal/node/engineport. Their CLI clients live in the standalone Go module
// at server/extensions/engines-extra.
//
//persona:layer library
package enginesextra

import (
	_ "embed"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/modapi"
)

//go:embed module.json
var manifest []byte

// Module is the extra terminal engines module's manager side.
type Module struct{}

// Info is the embedded manifest (module.json, checked against schema/module.schema.json).
func (Module) Info() modapi.Info {
	var info modapi.Info
	if err := json.Unmarshal(manifest, &info); err != nil {
		panic("engines-extra: module.json: " + err.Error()) // embedded and tested: never at run time
	}
	return info
}

// Register adds nothing: the kernel announces the module's flag (module.engines-extra); the module's terminal hosts
// run on the computers (internal/modules/all/node).
func (Module) Register(modapi.Host) error { return nil }
