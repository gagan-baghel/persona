//go:build !persona_without_knowledge_history && !persona_without_knowledge_ui && !persona_core_only

package all

import (
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func init() { wantStandards = append(wantStandards, "knowledge-history") }

func TestKnowledgeHistoryHasOneStandardProducer(test *testing.T) {
	count := 0
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module != "knowledge-history" {
			continue
		}
		count++
		manifest, err := extension.Parse(program.Manifest)
		if err != nil || manifest.ID != program.Module || program.Subcommand != manifest.ID || program.Run == nil || !program.EnabledByDefault || len(program.Locales) != 3 {
			test.Fatalf("invalid standard history program: %v", err)
		}
	}
	if count != 1 {
		test.Fatalf("got %d standard history producers", count)
	}
	for _, module := range Builtin() {
		if module.Info().ID == "knowledge-history" {
			test.Fatal("history still registered in the module kernel")
		}
	}
}
