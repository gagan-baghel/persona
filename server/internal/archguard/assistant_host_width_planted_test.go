package archguard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The Host width ratchet over planted trees: a Host that gains a method fails, a component the baseline does not know
// is held to 30, a method moved into an embedded port passes only while the port's own line holds it, a port no line
// caps fails, a loss passes with the hint to lower the line, and with a merge base the baseline only goes down.

// plantedHostFiles is a small assistant tree: a platform package with a shared base and a store, a component whose
// Host is declared twice (once only under a build tag, counted all the same), a component with a narrow Host of its
// own, a package with no Host, and a Host in the root package and in a test file, which are not a component's surface.
func plantedHostFiles() map[string][]byte {
	return map[string][]byte{
		"platform/platform.go": []byte("package platform\n\n// Base is what every component gets.\n" +
			"type Base interface {\n\tStore() Store\n\tLogf(format string, args ...any)\n}\n\n" +
			"type Store interface{ Setting() bool }\n\ntype hidden interface{ NotCounted() }\n"),
		"alpha/host.go":       []byte("package alpha\n\ntype Host interface {\n\tplatform.Base\n\tOne()\n\tTwo()\n}\n"),
		"alpha/host_linux.go": []byte("//go:build linux\n\npackage alpha\n\ntype Host interface {\n\tplatform.Base\n\tOne()\n\tThree()\n}\n"),
		"alpha/host_test.go":  []byte("package alpha\n\ntype Host interface{ FromATest() }\n"),
		"beta/beta.go":        []byte("package beta\n\ntype Host interface{ One() }\n\ntype Other interface{ Two() }\n"),
		"gamma/gamma.go":      []byte("package gamma\n\ntype Fleet interface{ Count() int }\n"),
		"root.go":             []byte("package assistant\n\ntype Host interface{ Everything() }\n"),
	}
}

const plantedHostBaseline = "# header\nalpha           3  # embeds platform.Base\nbeta            1  # embeds nothing\n" +
	"platform.Base   2  # the shared base\nplatform.Store  1  # the store\n"

// plus is files with the named ones added or replaced; without is files without the named ones.
func plus(files map[string][]byte, add map[string]string) map[string][]byte {
	out := map[string][]byte{}
	for k, v := range files {
		out[k] = v
	}
	for k, v := range add {
		out[k] = []byte(v)
	}
	return out
}

func without(files map[string][]byte, drop ...string) map[string][]byte {
	out := map[string][]byte{}
	for k, v := range files {
		if !slices.Contains(drop, k) {
			out[k] = v
		}
	}
	return out
}

func plantedHosts(t *testing.T, files map[string][]byte) []hostSurface {
	t.Helper()
	now, err := measureHostWidths(files)
	if err != nil {
		t.Fatal(err)
	}
	return now
}

func plantedHostList(t *testing.T, text string) hostWidthList {
	t.Helper()
	list, problems := parseHostWidths(text)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	return list
}

// plantedHostBase is the merge base of a planted tree: its surfaces, and its baseline when text is given.
func plantedHostBase(t *testing.T, files map[string][]byte, text string) *hostWidthBase {
	t.Helper()
	base := &hostWidthBase{surfaces: map[string]hostSurface{}}
	for _, s := range plantedHosts(t, files) {
		base.surfaces[s.key] = s
	}
	if text != "" {
		list := plantedHostList(t, text)
		base.list = &list
	}
	return base
}

func hostFailures(t *testing.T, v hostWidthVerdict, want ...string) {
	t.Helper()
	if len(v.failures) != len(want) {
		t.Fatalf("%d failures, want %d:\n%s", len(v.failures), len(want), strings.Join(v.failures, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(v.failures[i], w) {
			t.Errorf("failure %d:\n got %s\nwant …%s…", i, v.failures[i], w)
		}
	}
}

// wideHost is a component whose Host declares n methods, as one file.
func wideHost(pkg string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\ntype Host interface {\n", pkg)
	for i := range n {
		fmt.Fprintf(&b, "\tAsk%d()\n", i)
	}
	b.WriteString("}\n")
	return b.String()
}

func TestAssistantHostWidthCountsThePlantedTree(t *testing.T) {
	now := plantedHosts(t, plantedHostFiles())
	var keys []string
	widths := map[string]int{}
	for _, s := range now {
		keys = append(keys, s.key)
		widths[s.key] = len(s.methods)
	}
	// Widest first, and nothing from the root package, a test file, an unexported platform interface or an exported
	// interface of another package that is not a Host.
	if want := []string{"alpha", "platform.Base", "beta", "platform.Store"}; !slices.Equal(keys, want) {
		t.Errorf("keys\n got %q\nwant %q", keys, want)
	}
	if want := map[string]int{"alpha": 3, "platform.Base": 2, "beta": 1, "platform.Store": 1}; fmt.Sprint(widths) != fmt.Sprint(want) {
		t.Errorf("widths %v, want %v", widths, want)
	}
	// Both build variants' methods count, each once, and the embed is named not folded in.
	if got := now[0].methods; !slices.Equal(got, []string{"One", "Three", "Two"}) {
		t.Errorf("alpha's methods %q", got)
	}
	if got := now[0].embeds; !slices.Equal(got, []string{"platform.Base"}) {
		t.Errorf("alpha's embeds %q", got)
	}
	v := judgeHostWidths(now, plantedHostList(t, plantedHostBaseline), nil)
	hostFailures(t, v)
	if len(v.notices) != 0 {
		t.Errorf("notices on a tree at its baseline: %q", v.notices)
	}
}

func TestAssistantHostWidthFailsOnAGainedMethod(t *testing.T) {
	list := plantedHostList(t, plantedHostBaseline)
	grown := plantedHosts(t, plus(plantedHostFiles(), map[string]string{
		"alpha/host.go": "package alpha\n\ntype Host interface {\n\tplatform.Base\n\tOne()\n\tTwo()\n\tFour()\n}\n"}))
	hostFailures(t, judgeHostWidths(grown, list, nil),
		"RULE assistant-host-width internal/assistant/alpha's Host declares 4 methods, above the 3 it may "+
			"(baseline 3; with CI_BASE_SHA")
	// With a merge base the message names the method it gained, and says what it is held to.
	v := judgeHostWidths(grown, list, plantedHostBase(t, plantedHostFiles(), plantedHostBaseline))
	hostFailures(t, v, "RULE assistant-host-width internal/assistant/alpha's Host declares 4 methods, above the 3 it "+
		"may (baseline 3; 3 at the merge base; gained Four). WHY ")
	for _, f := range v.failures {
		if !strings.Contains(f, ". WHY ") || !strings.Contains(f, ". FIX ") || !strings.Contains(f, ". GOOD ") ||
			!strings.HasSuffix(f, hostWidthDoc) {
			t.Errorf("message without RULE/WHY/FIX/GOOD/citation: %s", f)
		}
	}
	// A platform interface is held the same way, so a method cannot move into the shared base for free.
	wider := plantedHosts(t, plus(plantedHostFiles(), map[string]string{
		"platform/platform.go": "package platform\n\ntype Base interface {\n\tStore() Store\n\tLogf()\n\tTwo()\n}\n\n" +
			"type Store interface{ Setting() bool }\n"}))
	hostFailures(t, judgeHostWidths(wider, list, plantedHostBase(t, plantedHostFiles(), plantedHostBaseline)),
		"RULE assistant-host-width internal/assistant/platform.Base declares 3 methods, above the 2 it may "+
			"(baseline 2; 2 at the merge base; gained Two)")
}

// The room a narrowing left under a line is not for the next change to spend: with a merge base a Host may not grow
// back into it.
func TestAssistantHostWidthHoldsToTheMergeBase(t *testing.T) {
	narrow := plus(without(plantedHostFiles(), "alpha/host_linux.go"),
		map[string]string{"alpha/host.go": "package alpha\n\ntype Host interface {\n\tplatform.Base\n\tOne()\n}\n"})
	v := judgeHostWidths(plantedHosts(t, plantedHostFiles()), plantedHostList(t, plantedHostBaseline),
		plantedHostBase(t, narrow, plantedHostBaseline))
	hostFailures(t, v, "internal/assistant/alpha's Host declares 3 methods, above the 1 it may (baseline 3; 1 at the "+
		"merge base; gained Three, Two)")
}

func TestAssistantHostWidthHoldsANewComponentToItsCap(t *testing.T) {
	list := plantedHostList(t, plantedHostBaseline)
	base := plantedHostBase(t, plantedHostFiles(), plantedHostBaseline)
	// At the cap it passes; one method more does not, and the message says where the cap comes from.
	at := plantedHosts(t, plus(plantedHostFiles(), map[string]string{"delta/delta.go": wideHost("delta", hostWidthCap)}))
	hostFailures(t, judgeHostWidths(at, list, base))
	over := plantedHosts(t, plus(plantedHostFiles(), map[string]string{"delta/delta.go": wideHost("delta", hostWidthCap+1)}))
	hostFailures(t, judgeHostWidths(over, list, base),
		"RULE assistant-host-new internal/assistant/delta's Host declares 31 methods, above the 30 it may (no line in "+
			"testdata/assistant_host_width.txt, so the 30 a component it does not know takes; new since the merge base)")
	// A line of its own may be tighter than the cap, and then it holds.
	tighter := plantedHostList(t, plantedHostBaseline+"delta 29\n")
	hostFailures(t, judgeHostWidths(at, tighter, base),
		"RULE assistant-host-width internal/assistant/delta's Host declares 30 methods, above the 29 it may")
}

// A method that moves out of a Host into an interface it embeds is only free where the port's own line still holds it.
func TestAssistantHostWidthTakesAMethodMovedIntoAPort(t *testing.T) {
	moved := plus(without(plantedHostFiles(), "alpha/host_linux.go"), map[string]string{
		"alpha/host.go": "package alpha\n\ntype Host interface {\n\tplatform.Base\n\tOne()\n}\n",
		"platform/platform.go": "package platform\n\ntype Base interface {\n\tStore() Store\n\tLogf()\n\tTwo()\n}\n\n" +
			"type Store interface{ Setting() bool }\n",
	})
	now := plantedHosts(t, moved)
	// The base is where it may not go: platform.Base is at its line already.
	v := judgeHostWidths(now, plantedHostList(t, plantedHostBaseline), nil)
	hostFailures(t, v, "internal/assistant/platform.Base declares 3 methods, above the 2 it may (baseline 2")
	// With room left under the port's line (an earlier narrowing nobody lowered), the move passes, and alpha's own
	// fall is a notice.
	roomy := plantedHostList(t, strings.Replace(plantedHostBaseline, "platform.Base   2", "platform.Base   3", 1))
	v = judgeHostWidths(now, roomy, nil)
	hostFailures(t, v)
	want := "internal/assistant/alpha's Host declares 1 methods, under its baseline 3: " + hostWidthLower + " lowers it"
	if !slices.Contains(v.notices, want) {
		t.Errorf("no lowering hint %q in %q", want, v.notices)
	}
}

// A port the baseline does not cap hides methods from every count, so it fails until a line names it.
func TestAssistantHostWidthRefusesAnUncappedPort(t *testing.T) {
	hidden := plus(without(plantedHostFiles(), "alpha/host_linux.go"), map[string]string{
		"alpha/host.go": "package alpha\n\ntype Host interface {\n\tplatform.Base\n\talphaPort\n\tOne()\n}\n\n" +
			"type alphaPort interface {\n\tTwo()\n\tThree()\n}\n"})
	now := plantedHosts(t, hidden)
	hostFailures(t, judgeHostWidths(now, plantedHostList(t, plantedHostBaseline), nil),
		"RULE assistant-host-port internal/assistant/alpha's Host embeds alphaPort, which no line of "+
			"testdata/assistant_host_width.txt caps")
	// Named beside the number it passes, with a notice that says what the name costs.
	named := plantedHostList(t, strings.Replace(plantedHostBaseline, "# embeds platform.Base",
		"# embeds platform.Base, alphaPort", 1))
	v := judgeHostWidths(now, named, nil)
	hostFailures(t, v)
	if !slices.ContainsFunc(v.notices, func(n string) bool {
		return strings.Contains(n, "names alphaPort beside alpha's number")
	}) {
		t.Errorf("no notice for the named port in %q", v.notices)
	}
	// A sibling component's Host is capped by its own line, so embedding it needs no name.
	sibling := plus(without(plantedHostFiles(), "alpha/host_linux.go"), map[string]string{
		"alpha/host.go": "package alpha\n\nimport \"beta\"\n\ntype Host interface {\n\tbeta.Host\n\tOne()\n}\n"})
	hostFailures(t, judgeHostWidths(plantedHosts(t, sibling), plantedHostList(t, plantedHostBaseline), nil))
	// A line that still names an embed the Host dropped says so, so the name does not sit there forever.
	v = judgeHostWidths(plantedHosts(t, plantedHostFiles()), named, nil)
	hostFailures(t, v)
	if !slices.ContainsFunc(v.notices, func(n string) bool {
		return strings.Contains(n, "still names alpha's embedded alphaPort")
	}) {
		t.Errorf("no notice for the dropped port in %q", v.notices)
	}
}

func TestAssistantHostWidthPassesALossWithTheHint(t *testing.T) {
	lost := without(plantedHostFiles(), "alpha/host_linux.go", "beta/beta.go")
	v := judgeHostWidths(plantedHosts(t, lost), plantedHostList(t, plantedHostBaseline),
		plantedHostBase(t, plantedHostFiles(), plantedHostBaseline))
	hostFailures(t, v)
	for _, want := range []string{
		"internal/assistant/alpha's Host declares 2 methods, under its baseline 3: " + hostWidthLower + " lowers it",
		"testdata/assistant_host_width.txt has a line for beta, which declares no interface of that name now: " +
			hostWidthLower + " drops it",
	} {
		if !slices.Contains(v.notices, want) {
			t.Errorf("no notice %q in %q", want, v.notices)
		}
	}
}

func TestAssistantHostWidthBaselineOnlyGoesDown(t *testing.T) {
	now := plantedHosts(t, plantedHostFiles())
	base := plantedHostBase(t, plantedHostFiles(), plantedHostBaseline)
	judge := func(text string) hostWidthVerdict {
		return judgeHostWidths(now, plantedHostList(t, text), base)
	}
	// Lowering a number passes (the count is then above it, which is the width rule's business, not the baseline's),
	// and so does dropping a line: the component falls back to the cap.
	hostFailures(t, judge(strings.Replace(plantedHostBaseline, "alpha           3", "alpha           2", 1)),
		"internal/assistant/alpha's Host declares 3 methods, above the 2 it may")
	hostFailures(t, judge(strings.Replace(plantedHostBaseline, "beta            1  # embeds nothing\n", "", 1)))
	// A raise does not, whichever interface it is for.
	hostFailures(t, judge(strings.Replace(plantedHostBaseline, "alpha           3", "alpha           4", 1)),
		"RULE assistant-host-baseline testdata/assistant_host_width.txt raises alpha from 3 to 4: the baseline only "+
			"goes down")
	hostFailures(t, judge(strings.Replace(plantedHostBaseline, "platform.Base   2", "platform.Base   9", 1)),
		"raises platform.Base from 2 to 9")
	// A line the merge base lacks gives no more room than the cap, so a wide component cannot be grandfathered in.
	wide := plantedHosts(t, plus(plantedHostFiles(), map[string]string{"delta/delta.go": wideHost("delta", hostWidthCap+1)}))
	hostFailures(t, judgeHostWidths(wide, plantedHostList(t, plantedHostBaseline+"delta 31\n"), base),
		`testdata/assistant_host_width.txt adds the line "delta 31", above the 30 a component it does not know takes`)
	at := plantedHosts(t, plus(plantedHostFiles(), map[string]string{"delta/delta.go": wideHost("delta", hostWidthCap)}))
	hostFailures(t, judgeHostWidths(at, plantedHostList(t, plantedHostBaseline+"delta 30\n"), base))
	// Without the merge base's baseline (the change that adds the ratchet) the lines hold only themselves.
	hostFailures(t, judgeHostWidths(wide, plantedHostList(t, plantedHostBaseline+"delta 31\n"),
		plantedHostBase(t, plantedHostFiles(), "")))
}

func TestAssistantHostWidthListProblems(t *testing.T) {
	_, problems := parseHostWidths("alpha 3\nalpha 2\nBogus 1\nbeta x\nalpha/sub 2 3\nplatform.base 1\n" +
		"gamma 1  # embeds 9bad\ndelta -1\n")
	want := []string{"alpha is there twice", `"Bogus 1" is not`, `"beta x" is not`, `"alpha/sub 2 3" is not`,
		`"platform.base 1" is not`, `gamma's comment "embeds 9bad" is not`, `"delta -1" is not`}
	if len(problems) != len(want) {
		t.Fatalf("%d problems, want %d:\n%s", len(problems), len(want), strings.Join(problems, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(problems[i], w) {
			t.Errorf("problem %d: %s, want …%s…", i, problems[i], w)
		}
	}
}

func TestAssistantHostWidthLowersNeverRaises(t *testing.T) {
	text := "# header\nalpha           10  # embeds platform.Base\nbeta            1   # embeds nothing\n" +
		"platform.Base   9   # the shared base\nplatform.Store  0   # the store\n" +
		"delta           12  # gone\nplatform.Gone   4   # gone too\n"
	// alpha and platform.Base come down to their widths with the comment column kept, platform.Store stays at 0
	// though the tree has one method, and the line of an interface that is gone goes with it, a platform one too. No
	// line is added for gamma, which declares no Host.
	want := "# header\nalpha           3   # embeds platform.Base\nbeta            1   # embeds nothing\n" +
		"platform.Base   2   # the shared base\nplatform.Store  0   # the store\n"
	if got := lowerHostWidths(text, plantedHosts(t, plantedHostFiles())); got != want {
		t.Errorf("lowered:\n%s\nwant:\n%s", got, want)
	}
}
