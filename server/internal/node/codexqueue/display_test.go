package codexqueue

import (
	"slices"
	"testing"
)

func TestDisplayTextLeavesTheOwnersWords(t *testing.T) {
	const block = "<persona-context kind=\"snapshot\">\nThe page they look at.\n</persona-context>\n\n"
	full := []string{
		"  Fix the build  ",
		block + "Fix the build",
		block + "<persona-view-error>no page</persona-view-error>\nFix the build",
		"Fix this: " + block,
		block,
	}
	want := []string{
		"Fix the build",
		"Fix the build",
		"Fix the build",
		"Fix this: <persona-context kind=\"snapshot\">\nThe page they look at.\n</persona-context>",
		"",
	}
	if got := DisplayTexts(full); !slices.Equal(got, want) {
		t.Fatalf("DisplayTexts = %q, want %q", got, want)
	}
}
