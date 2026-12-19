// Package office keeps the module.office switch and catalog metadata. The node composition root registers the command.
//
//persona:layer library
package office

import (
	_ "embed"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/modapi"
)

//go:embed module.json
var manifest []byte

type Metadata struct{}

// Info is the embedded manifest (module.json, checked against schema/module.schema.json).
func (Metadata) Info() modapi.Info {
	var info modapi.Info
	if err := json.Unmarshal(manifest, &info); err != nil {
		panic("office: module.json: " + err.Error()) // embedded and tested: never at run time
	}
	return info
}

// Register adds nothing: the kernel announces the module's flag (module.office); the module's command runs on the
// computers (internal/modules/all/node).
func (Metadata) Register(modapi.Host) error { return nil }
