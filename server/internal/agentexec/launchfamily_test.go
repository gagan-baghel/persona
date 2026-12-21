package agentexec_test

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
)

func TestFamilyForNameKeepsTheGoldenNameRules(t *testing.T) {
	cases := map[string]agentexec.Family{
		"claude":      agentexec.FamilyClaude,
		"codex":       agentexec.FamilyCodex,
		"traex":       agentexec.FamilyTraex,
		"pi":          agentexec.FamilyPi,
		"cursor":      agentexec.FamilyCursor,
		"agy":         agentexec.FamilyAgy,
		"omp":         agentexec.FamilyOmp,
		"omp-wrapper": agentexec.FamilyClaude, // only the exact name is omp
		"my-omp":      agentexec.FamilyClaude,
		"some-alias":  agentexec.FamilyClaude, // every other shell launcher is Claude-compatible
		"":            agentexec.FamilyClaude,
	}
	for name, want := range cases {
		if got := agentexec.FamilyForName(name); got != want {
			t.Errorf("FamilyForName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestParseFamilyRejectsUnknownDeclarations(t *testing.T) {
	for _, known := range []string{"claude", "codex", "agy", "cursor", "pi", "traex", "omp"} {
		f, err := agentexec.ParseFamily(known)
		if err != nil || string(f) != known {
			t.Fatalf("ParseFamily(%q) = %q, %v", known, f, err)
		}
	}
	for _, unknown := range []string{"", "custom", "some-other-cli", "grok", "paseo"} {
		f, err := agentexec.ParseFamily(unknown)
		if f != "" || !errors.Is(err, agentexec.ErrUnknownLauncher) {
			t.Fatalf("ParseFamily(%q) = %q, %v, want typed ErrUnknownLauncher", unknown, f, err)
		}
		var typed *agentexec.UnknownFamilyError
		if !errors.As(err, &typed) || typed.Agent != unknown {
			t.Fatalf("ParseFamily(%q) error %T %v is not *UnknownFamilyError", unknown, err, err)
		}
	}
}

func TestFamilyForDeclarationPrecedence(t *testing.T) {
	if f, err := agentexec.FamilyForDeclaration("codex", "wrapper"); err != nil || f != agentexec.FamilyCodex {
		t.Fatalf("declared codex = %q, %v", f, err)
	}
	if f, err := agentexec.FamilyForDeclaration("", "cursor"); err != nil || f != agentexec.FamilyCursor {
		t.Fatalf("empty declaration cursor name = %q, %v", f, err)
	}
	if _, err := agentexec.FamilyForDeclaration("frobnicate", "claude"); !errors.Is(err, agentexec.ErrUnknownLauncher) {
		t.Fatalf("unknown declaration must reject even when the name is claude, got %v", err)
	}
}

func TestAsAdapterKeyIsHeadlessCLI(t *testing.T) {
	key := agentexec.AsAdapterKey(agentexec.FamilyAgy)
	if key.Family != agentexec.FamilyAgy || key.Protocol != agentexec.ProtocolHeadlessCLI {
		t.Fatalf("AsAdapterKey = %+v", key)
	}
}
