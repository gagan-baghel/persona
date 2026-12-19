package builtinext

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func TestStandardExtensions(t *testing.T) {
	previous, commands := standards, programs
	standards, programs = nil, map[string]program{}
	t.Cleanup(func() { standards, programs = previous, commands })
	var version string
	run := func(_ context.Context, build string) error { version = build; return nil }
	fixed := StandardExtension{Subcommand: "fixed", Run: run}
	sample := StandardExtension{Module: "optional", Subcommand: "sample", Summary: "Run sample", Run: run}
	RegisterStandard(sample)
	RegisterStandard(fixed)
	off := moduleswitch.Off("optional")
	if got := StandardExtensions(off); len(got) != 1 || got[0].Subcommand != "fixed" || ProgramOff(off, "fixed") {
		t.Fatalf("wrong active programs: %+v", got)
	}
	if len(StandardExtensions(moduleswitch.Set{})) != 2 || !ProgramOff(off, "sample") || !strings.Contains(ProgramUsage("personad"), "Run sample") {
		t.Fatal("registration did not follow the program switch or usage")
	}
	program, ok := LookupProgram("sample")
	if !ok || program(t.Context(), "1.2.3") != nil || version != "1.2.3" {
		t.Fatal("the registered subcommand did not run")
	}
	for _, invalid := range []StandardExtension{{Run: run}, {Subcommand: "missing"}, sample} {
		func() {
			defer func() {
				if recover() == nil || len(StandardExtensions(moduleswitch.Set{})) != 2 {
					t.Errorf("accepted an invalid program: %+v", invalid)
				}
			}()
			RegisterStandard(invalid)
		}()
	}
}
