//go:build !persona_without_office && !persona_core_only

package all

import "github.com/nwverse/persona/server/internal/modules/office"

func init() { modules = append(modules, office.Metadata{}) }
