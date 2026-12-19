package builtinext

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/moduleswitch"
)

type StandardExtension = struct {
	Module                string
	Subcommand            string
	Summary               string
	Manifest              []byte
	Locales               map[string][]byte
	Run                   Program
	EnabledByDefault      bool
	DisableBuiltinHandoff bool
}

var standards []StandardExtension

func RegisterStandard(desc StandardExtension) {
	name := desc.Subcommand
	if strings.TrimSpace(name) == "" || desc.Run == nil {
		panic("builtinext: a standard extension needs a subcommand and runner")
	}
	AddProgram(desc.Module, name, desc.Summary, desc.Run)
	standards = append(standards, desc)
	if desc.Module != "" {
		moduleswitch.Provided("builtinext.RegisterStandard", desc.Module, func(switches moduleswitch.Set) bool {
			return slices.ContainsFunc(StandardExtensions(switches), func(active StandardExtension) bool {
				return active.Subcommand == name
			})
		})
	}
}

func StandardExtensions(switches moduleswitch.Set) []StandardExtension {
	var active []StandardExtension
	for _, desc := range standards {
		if !ProgramOff(switches, desc.Subcommand) {
			active = append(active, desc)
		}
	}
	return active
}
