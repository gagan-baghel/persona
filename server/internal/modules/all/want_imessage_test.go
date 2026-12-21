//go:build !persona_without_imessage && !persona_core_only

package all

import (
	"bytes"
	"testing"

	"github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { wantModules = append(wantModules, "imessage") }

func TestIMessageStandardRegistration(t *testing.T) {
	info := (messagesMetadata{}).Info()
	if info.ID != imessage.ID || info.Origin != "builtin" || info.API != 1 || info.Feature != "module."+imessage.ID ||
		info.HostTarget == nil || info.HostTarget.ID != imessage.ID || len(info.HubRoutes)+len(info.MCPTools)+len(info.Settings)+len(info.I18nNamespaces) != 0 {
		t.Fatalf("unexpected Messages host registration: %+v", info)
	}
	count := 0
	for _, desc := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if desc.Module != imessage.ID {
			continue
		}
		count++
		if desc.Subcommand != imessage.ID || desc.EnabledByDefault || desc.DisableBuiltinHandoff || !bytes.Equal(desc.Manifest, imessage.ManagerProgram().Manifest) {
			t.Fatal("Messages must use the shipped connector, start off and allow an official handoff")
		}
	}
	if count != 1 || !builtinext.ProgramOff(moduleswitch.Off(imessage.ID), imessage.ID) {
		t.Fatalf("expected one switchable Messages program, got %d", count)
	}
}
