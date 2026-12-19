package ownercard

import (
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

func TestExternalImportsScreenIsUserOnly(t *testing.T) {
	ix := proto.Interaction{Kind: proto.IxScreen, Dialog: &screen.Dialog{Question: "Allow external CLAUDE.md file imports?",
		Options: []screen.Option{{Key: "1", Label: " Yes, allow external imports "}, {Key: "2", Label: "No, continue without external imports"}}}}
	if why := Screen(ix); why != "authorizes the agent's access, which only the user grants" {
		t.Fatalf("Screen = %q", why)
	}
}

func TestSupervisedScreensReserveOwnerChoices(t *testing.T) {
	for name, change := range map[string]func(*screen.Dialog){
		"delete":  func(d *screen.Dialog) { d.Risk = screen.RiskDelete },
		"trust":   func(d *screen.Dialog) { d.Options[0].Label = "Yes, I trust this folder" },
		"outward": func(d *screen.Dialog) { d.Command = "gh pr comment 12 --body done" },
	} {
		ix := proto.Interaction{Kind: proto.IxScreen, Dialog: &screen.Dialog{Question: "Proceed?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}}
		change(ix.Dialog)
		if !SupervisedScreen(ix) || Screen(ix) == "" {
			t.Errorf("%s: readable %v, owner reason %q", name, SupervisedScreen(ix), Screen(ix))
		}
	}
}

func TestCodexRateLimitPickerIsOwnersChoice(t *testing.T) {
	b, err := os.ReadFile("../../screen/testdata/codex-0.175-rate-limit-picker.txt")
	if err != nil {
		t.Fatal(err)
	}
	ix := proto.Interaction{Kind: proto.IxScreen, Dialog: screen.ParseDialog(string(b))}
	if why := Screen(ix); !strings.Contains(why, "only the user") {
		t.Fatalf("supervisor could choose: %q", why)
	}
	if class := ScreenClass(ix); class != proto.DecisionInPerson {
		t.Fatalf("class = %q", class)
	}
}

// Claude Code's usage-limit question is a dialog the supervisor reads and decides (its spending choice is kept from it
// by cardpolicy.ScreenPick), so its card is no owner decision and never rings the owner's phone as one. The wait that
// follows it ("Continuing automatically at …", "Continuing shortly" at the reset) parses as no dialog: a card made of
// it is a raw screen, the owner's in person (P0). That is why no card is made of it (screen.LimitAutoContinue).
func TestUsageLimitScreensOwnership(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../../screen/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	q := proto.Interaction{Kind: proto.IxScreen, Dialog: screen.ParseDialog(read("claude-limit-question.txt"))}
	if !SupervisedScreen(q) || Screen(q) != "" || ScreenClass(q) != "" {
		t.Fatalf("limit question: supervised %v, owner reason %q, class %q", SupervisedScreen(q), Screen(q), ScreenClass(q))
	}
	for _, name := range []string{"claude-limit-auto-continue-56.txt", "claude-limit-continuing-shortly-56.txt"} {
		text := read(name)
		wait := proto.Interaction{Kind: proto.IxScreen, Screen: text, Dialog: screen.ParseDialog(text)}
		if !screen.LimitAutoContinue(text) || wait.Dialog != nil || ScreenClass(wait) != proto.DecisionInPerson {
			t.Errorf("%s: wait %v, dialog %+v, class %q", name, screen.LimitAutoContinue(text), wait.Dialog, ScreenClass(wait))
		}
	}
}
