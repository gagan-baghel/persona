package builtinext

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func TestProgramsAndVoice(t *testing.T) {
	savedVoice := voice
	voice = moduleswitch.NewPort[Voice]("builtinext.test")
	t.Cleanup(func() { programs, voice = map[string]program{}, savedVoice })
	if _, ok := LookupProgram("x"); ok {
		t.Fatal("an unknown program was found")
	}
	if ProgramUsage("personad") != "" {
		t.Fatal("usage lines without a program")
	}
	if ProgramOff(moduleswitch.Off("xm"), "x") {
		t.Fatal("a program no module provides is off")
	}
	AddProgram("xm", "x", "the x extension", func(context.Context, string) error { return nil })
	if ProgramOff(moduleswitch.Set{}, "x") || !ProgramOff(moduleswitch.Off("xm"), "x") || ProgramOff(moduleswitch.Off("xm"), "personad-core") {
		t.Fatal("ProgramOff does not follow the program's module")
	}
	if got, want := ProgramUsage("personad"), "  personad x                the x extension\n"; got != want {
		t.Fatalf("usage %q, want %q", got, want)
	}
	if run, ok := LookupProgram("x"); !ok || run(context.Background(), "") != nil {
		t.Fatal("the program provided is not found")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a program provided twice did not panic")
			}
		}()
		AddProgram("xm", "x", "", nil)
	}()
	if _, ok := VoiceExtension(moduleswitch.Set{}); ok {
		t.Fatal("the voice extension is there without its module")
	}
	ProvideVoice("voice", Voice{TranscriptionContribution: "gpt-live"})
	if v, ok := VoiceExtension(moduleswitch.Set{}); !ok || v.TranscriptionContribution != "gpt-live" {
		t.Fatalf("%+v %v", v, ok)
	}
	if _, ok := VoiceExtension(moduleswitch.Off("voice")); ok {
		t.Fatal("the voice extension is there with its module switched off")
	}
}
