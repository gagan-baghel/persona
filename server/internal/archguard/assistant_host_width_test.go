package archguard

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A component package is only a split if the component asks the rest of the assistant for little
// (docs/server/architecture.md "The assistant root package", #24451). What it asks for is its Host interface, and a
// 149-method Host is the root package under another import path: the component can still reach almost everything, so
// nothing stops the next change from reaching for one more method, and a move that carries its whole surface along is
// a rename. TestAssistantHostWidthOnlyShrinks counts every type Host interface under server/internal/assistant with
// go/parser, reading every file whatever its build constraints, and holds each one to
// testdata/assistant_host_width.txt, which only falls.
//
// The number is the methods the interface declares itself. The interfaces it embeds (platform.Base, a sibling
// component's Host, a shared port) are its line's trailing comment and are not folded in, so moving a method into a
// shared port is a visible act rather than a way to make a number fall for free: the port carries a line of its own,
// and an interface the lines do not cap fails until the line names it. The same file caps platform's own surface,
// platform.Base and every exported interface the platform package declares, for the same reason. A component the
// baseline does not know takes at most hostWidthCap methods.

const (
	hostWidthDir      = "internal/assistant"
	hostWidthPlatform = "platform" // the package under hostWidthDir whose exported interfaces are capped too
	hostWidthBaseline = "assistant_host_width.txt"
	hostWidthDoc      = `see docs/server/architecture.md "The assistant root package"`
	// hostWidthUpdate lowers the baseline to the widths now, never raising a number
	// (python3 scripts/ci/lower_baselines.py --only assistant-host-width runs it).
	hostWidthUpdate = "ASSISTANT_HOST_WIDTH_UPDATE"
	hostWidthLower  = "python3 scripts/ci/lower_baselines.py --only assistant-host-width"
	// hostWidthCap is what a component the baseline does not know takes: knowledge at 30 is the widest Host anybody
	// would call narrow today, so a new component asks for no more than the widest one we already have.
	hostWidthCap = 30
	hostWidthWhy = "a component package is a split only if the component asks the rest of the assistant for little, " +
		"and a 149-method Host is the root package under another import path: the component reaches almost " +
		"everything through it, so nothing stops the next change from reaching for one more method"
	hostWidthFix = "ask the Host for the one value the component needs instead of a collaborator it can reach " +
		"everything through, or take a shared port in internal/assistant/platform that other components take too"
	hostWidthGood = "server/internal/assistant/agentdays/agentdays.go (a Host of one method over platform.Base)"
)

// The rules the ratchet names, so a failure says which one broke.
const (
	hostWidthRule     = "assistant-host-width"    // an interface the baseline knows, above its line
	hostWidthNewRule  = "assistant-host-new"      // one the baseline does not know, above hostWidthCap
	hostWidthPortRule = "assistant-host-port"     // an embedded interface no line caps
	hostWidthListRule = "assistant-host-baseline" // the baseline file itself
)

func hostWidthMessage(rule, what, fix string) string {
	return "RULE " + rule + " " + what + ". WHY " + hostWidthWhy + ". FIX " + fix + ". GOOD " + hostWidthGood +
		". " + hostWidthDoc
}

// hostWidthSubject names an interface as a message says it: a component's Host, or the platform interface itself.
func hostWidthSubject(key string) string {
	if strings.Contains(key, ".") {
		return hostWidthDir + "/" + key
	}
	return hostWidthDir + "/" + key + "'s Host"
}

// A hostSurface is one interface the ratchet holds to a width: its line's key, the methods it declares itself and the
// interfaces it embeds. Every build variant's declaration counts, so a tagged file's Host is read too; a method or an
// embed two variants share counts once.
type hostSurface struct {
	key     string   // a component's package path under internal/assistant, or platform.<Name>
	methods []string // the method names it declares itself, sorted
	embeds  []string // the interfaces it embeds, as written, sorted
}

// measureHostWidths is the surfaces in files, by path relative to internal/assistant with forward slashes, widest
// first. A component's is its type Host interface; the platform package's are its exported interfaces, Base included.
// Only non-test .go files count: a Host in a test file is a fake, not a component's surface. The root package's own
// files hold no component (its size is TestAssistantRootOnlyShrinks' business), and a file without the word interface
// is not parsed.
func measureHostWidths(files map[string][]byte) ([]hostSurface, error) {
	methods, embeds := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		src := files[name]
		dir := path.Dir(name)
		if dir == "." || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			!bytes.Contains(src, []byte("interface")) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, s := range gd.Specs {
				ts, ok := s.(*ast.TypeSpec)
				if !ok {
					continue
				}
				it, ok := ts.Type.(*ast.InterfaceType)
				if !ok {
					continue
				}
				var key string
				switch {
				case dir == hostWidthPlatform && ts.Name.IsExported():
					key = hostWidthPlatform + "." + ts.Name.Name
				case ts.Name.Name == "Host":
					key = dir
				default:
					continue
				}
				if methods[key] == nil {
					methods[key], embeds[key] = map[string]bool{}, map[string]bool{}
				}
				for _, field := range it.Methods.List {
					if len(field.Names) == 0 {
						embeds[key][hostWidthTypeName(field.Type)] = true
						continue
					}
					for _, n := range field.Names {
						methods[key][n.Name] = true
					}
				}
			}
		}
	}
	out := make([]hostSurface, 0, len(methods))
	for _, key := range slices.Sorted(maps.Keys(methods)) {
		out = append(out, hostSurface{key, slices.Sorted(maps.Keys(methods[key])),
			slices.Sorted(maps.Keys(embeds[key]))})
	}
	slices.SortStableFunc(out, func(a, b hostSurface) int { return len(b.methods) - len(a.methods) })
	return out, nil
}

// hostWidthTypeName is an embedded interface as the source writes it; anything else is "?", which no line caps, so it
// has to be named to pass.
func hostWidthTypeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return hostWidthTypeName(x.X) + "." + x.Sel.Name
	}
	return "?"
}

var (
	// hostWidthKey is a line's key: a component's package path under internal/assistant, or platform.<Exported>.
	hostWidthKey = regexp.MustCompile(`^(?:[a-z][a-z0-9]*(?:/[a-z][a-z0-9]*)*|platform\.[A-Z][A-Za-z0-9]*)$`)
	// hostWidthEmbed is an interface a line's embeds comment names: one of the package's own, or another package's.
	hostWidthEmbed = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	// hostWidthLine finds a line's key and number for the update, leaving its spacing and comment alone.
	hostWidthLine = regexp.MustCompile(`^([a-z][a-z0-9/]*|platform\.[A-Za-z0-9]+)([ \t]+)([0-9]+)`)
)

// A hostWidthList is the baseline: each key's width, and the interfaces its line says it embeds. Only an embed no line
// caps needs naming there; the names are what keeps a component's surface from moving out of sight into an interface
// of its own.
type hostWidthList struct {
	widths map[string]int
	embeds map[string][]string
}

// parseHostWidths reads the baseline's text; problems are the lines that are not what they should be, as failures.
func parseHostWidths(text string) (hostWidthList, []string) {
	list := hostWidthList{widths: map[string]int{}, embeds: map[string][]string{}}
	var problems []string
	for _, raw := range strings.Split(text, "\n") {
		code, comment, _ := strings.Cut(raw, "#")
		f := strings.Fields(code)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.Atoi(f[len(f)-1])
		if len(f) != 2 || !hostWidthKey.MatchString(f[0]) || err != nil || n < 0 {
			problems = append(problems, fmt.Sprintf("testdata/%s: %q is not \"<key> <methods>\", the key a "+
				"component's package path under internal/assistant or platform.<Name>", hostWidthBaseline,
				strings.Join(f, " ")))
			continue
		}
		if _, dup := list.widths[f[0]]; dup {
			problems = append(problems, fmt.Sprintf("testdata/%s: %s is there twice", hostWidthBaseline, f[0]))
		}
		list.widths[f[0]] = n
		named, ok := parseHostEmbeds(comment)
		if !ok {
			problems = append(problems, fmt.Sprintf("testdata/%s: %s's comment %q is not \"embeds <interface>, "+
				"<interface>\" or \"embeds nothing\"", hostWidthBaseline, f[0], strings.TrimSpace(comment)))
			continue
		}
		list.embeds[f[0]] = named
	}
	return list, problems
}

// parseHostEmbeds reads a line's trailing comment: "embeds <interface>, <interface>" are the interfaces the line names
// beside its number, "embeds nothing" is none, and a comment that does not start with embeds is prose (a platform
// line's). It is false when a comment meant as the embeds reads as neither.
func parseHostEmbeds(comment string) ([]string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(comment), "embeds")
	if !ok {
		return nil, true
	}
	if rest = strings.TrimSpace(rest); rest == "nothing" {
		return nil, true
	}
	var out []string
	for _, part := range strings.Split(rest, ",") {
		part = strings.TrimSpace(part)
		if !hostWidthEmbed.MatchString(part) {
			return nil, false
		}
		out = append(out, part)
	}
	return out, true
}

// A hostWidthBase is the merge base with CI_BASE_SHA: the surfaces there by key, and its baseline, nil when it has
// none yet (the change that adds the ratchet).
type hostWidthBase struct {
	surfaces map[string]hostSurface
	list     *hostWidthList
}

// hostWidthVerdict is what the ratchet says of the surfaces it found.
type hostWidthVerdict struct{ summary, notices, failures []string }

// judgeHostWidths holds every surface to its line, one the baseline does not know to hostWidthCap, and with a merge
// base to its width there too, so the room a narrowing left under a line is not for the next change to spend. An
// embedded interface no line caps fails: its methods would be part of the component's surface and counted nowhere.
// With the merge base's baseline the numbers only go down, and a line it lacks gives no more room than the cap.
func judgeHostWidths(now []hostSurface, list hostWidthList, base *hostWidthBase) hostWidthVerdict {
	var v hostWidthVerdict
	capped := make([]string, len(now))
	for i, s := range now {
		capped[i] = s.key
	}
	for _, s := range now {
		width := len(s.methods)
		baseline, known := list.widths[s.key]
		rule, allowed := hostWidthRule, baseline
		why := fmt.Sprintf("baseline %d", baseline)
		if !known {
			rule, allowed = hostWidthNewRule, hostWidthCap
			why = fmt.Sprintf("no line in testdata/%s, so the %d a component it does not know takes",
				hostWidthBaseline, hostWidthCap)
		}
		line := fmt.Sprintf("%s %d (%s", s.key, width, why)
		if base == nil {
			why += "; with CI_BASE_SHA set to the merge base, as check-fast's diff mode sets it, this names the " +
				"methods it gained"
		} else if was, ok := base.surfaces[s.key]; ok {
			allowed = min(allowed, len(was.methods))
			why += fmt.Sprintf("; %d at the merge base", len(was.methods))
			line += fmt.Sprintf("; %d at the merge base", len(was.methods))
			if gained := hostWidthGained(s.methods, was.methods); len(gained) > 0 {
				why += "; gained " + strings.Join(gained, ", ")
			}
		} else {
			why += "; new since the merge base"
			line += "; new since the merge base"
		}
		line += ")"
		if len(s.embeds) > 0 {
			line += " embeds " + strings.Join(s.embeds, ", ")
		}
		v.summary = append(v.summary, line)
		if width > allowed {
			v.failures = append(v.failures, hostWidthMessage(rule, fmt.Sprintf("%s declares %d methods, above the %d "+
				"it may (%s)", hostWidthSubject(s.key), width, allowed, why), hostWidthFix))
		}
		if known && width < baseline {
			v.notices = append(v.notices, fmt.Sprintf("%s declares %d methods, under its baseline %d: %s lowers it",
				hostWidthSubject(s.key), width, baseline, hostWidthLower))
		}
		var named []string
		for _, e := range s.embeds {
			if hostWidthCapped(e, capped) {
				continue
			}
			if slices.Contains(list.embeds[s.key], e) {
				named = append(named, e)
				continue
			}
			v.failures = append(v.failures, hostWidthMessage(hostWidthPortRule, fmt.Sprintf("%s embeds %s, which no "+
				"line of testdata/%s caps: its methods would be part of the component's surface and counted nowhere",
				hostWidthSubject(s.key), e, hostWidthBaseline), "declare the methods on the Host itself, where this "+
				"ratchet counts them, or put the port in internal/assistant/"+hostWidthPlatform+" and give it a line "+
				"in testdata/"+hostWidthBaseline))
		}
		if len(named) > 0 {
			v.notices = append(v.notices, fmt.Sprintf("testdata/%s names %s beside %s's number: the methods behind "+
				"them are part of the component's surface and counted nowhere", hostWidthBaseline,
				strings.Join(named, ", "), s.key))
		}
		for _, e := range list.embeds[s.key] {
			if !slices.Contains(s.embeds, e) {
				v.notices = append(v.notices, fmt.Sprintf("testdata/%s still names %s's embedded %s, which it no "+
					"longer embeds: drop it from the line", hostWidthBaseline, s.key, e))
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(list.widths)) {
		if !slices.Contains(capped, key) {
			v.notices = append(v.notices, fmt.Sprintf("testdata/%s has a line for %s, which declares no interface of "+
				"that name now: %s drops it", hostWidthBaseline, key, hostWidthLower))
		}
	}
	if base == nil || base.list == nil {
		return v
	}
	for _, key := range slices.Sorted(maps.Keys(list.widths)) {
		cur := list.widths[key]
		was, had := base.list.widths[key]
		switch {
		case had && cur > was:
			v.failures = append(v.failures, hostWidthMessage(hostWidthListRule, fmt.Sprintf("testdata/%s raises %s "+
				"from %d to %d: the baseline only goes down", hostWidthBaseline, key, was, cur),
				"narrow the interface instead; a width that has to rise is the owners' call, not a line edit"))
		case !had && cur > hostWidthCap:
			v.failures = append(v.failures, hostWidthMessage(hostWidthListRule, fmt.Sprintf("testdata/%s adds the "+
				"line %q, above the %d a component it does not know takes: a line the merge base lacks gives no more "+
				"room than that", hostWidthBaseline, key+" "+strconv.Itoa(cur), hostWidthCap), hostWidthFix))
		}
	}
	return v
}

// hostWidthGained are the method names in now that was lacks.
func hostWidthGained(now, was []string) []string {
	var out []string
	for _, n := range now {
		if !slices.Contains(was, n) {
			out = append(out, n)
		}
	}
	return out
}

// hostWidthCapped says whether an embedded interface is itself held to a width here: platform.<Name> with a line of
// its own, or <package>.Host of a component the ratchet counts (a package's name is the last element of its path,
// which is how Go names it). A local interface is not: nothing counts its methods.
func hostWidthCapped(embed string, keys []string) bool {
	pkg, name, ok := strings.Cut(embed, ".")
	if !ok {
		return false
	}
	if pkg == hostWidthPlatform {
		return slices.Contains(keys, embed)
	}
	return name == "Host" && slices.ContainsFunc(keys, func(k string) bool { return path.Base(k) == pkg })
}

// lowerHostWidths is the baseline's text with each number lowered to the width now, never raised, and without the
// lines of interfaces that are gone; comments and layout stay. It adds no line: a component the baseline does not
// know is held to hostWidthCap until a change gives it one, which is a review's business, not tidying's.
func lowerHostWidths(text string, now []hostSurface) string {
	widths := map[string]int{}
	for _, s := range now {
		widths[s.key] = len(s.methods)
	}
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		sub := hostWidthLine.FindStringSubmatch(raw)
		if sub == nil {
			out = append(out, raw)
			continue
		}
		width, there := widths[sub[1]]
		if !there {
			continue
		}
		old, err := strconv.Atoi(sub[3])
		if err != nil || width >= old {
			out = append(out, raw)
			continue
		}
		n := strconv.Itoa(width)
		out = append(out, sub[1]+sub[2]+n+strings.Repeat(" ", len(sub[3])-len(n))+raw[len(sub[0]):])
	}
	return strings.Join(out, "\n")
}

// readHostWidthFiles are the non-test .go files under dir's subdirectories, by path relative to dir with forward
// slashes. The root package's own files are left out: a component is a subpackage of its own, and testdata is not
// source.
func readHostWidthFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if !strings.Contains(name, "/") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[name] = src
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// hostWidthAt is the merge base's surfaces and baseline. The surfaces are the files now with every .go file under
// internal/assistant the change touched since mergeBase (committed or not, untracked included) put back as it was
// there, so only the change's own files are read from git.
func hostWidthAt(t *testing.T, mergeBase, dir string) *hostWidthBase {
	t.Helper()
	files := readHostWidthFiles(t, dir)
	prefix := "server/" + hostWidthDir + "/"
	inTree := func(p string) (string, bool) {
		name, ok := strings.CutPrefix(p, prefix)
		return name, ok && strings.Contains(name, "/") && strings.HasSuffix(name, ".go") &&
			!strings.HasSuffix(name, "_test.go")
	}
	touched := strings.Fields(domainGit(t, "diff", "--name-only", "--no-renames", mergeBase, "--", hostWidthDir))
	untracked := strings.Fields(domainGit(t, "ls-files", "--others", "--exclude-standard", "--full-name", "--",
		hostWidthDir))
	var tracked []string
	for _, p := range touched {
		if _, ok := inTree(p); ok {
			tracked = append(tracked, p)
		}
	}
	for _, p := range untracked {
		if name, ok := inTree(p); ok {
			delete(files, name)
		}
	}
	blobs := gitBlobs(t, mergeBase, tracked)
	for _, p := range tracked {
		name, _ := inTree(p)
		if text, ok := blobs[p]; ok {
			files[name] = []byte(text)
		} else {
			delete(files, name) // the change added it
		}
	}
	surfaces, err := measureHostWidths(files)
	if err != nil {
		t.Fatalf("the components at the merge base %s: %v", mergeBase, err)
	}
	base := &hostWidthBase{surfaces: map[string]hostSurface{}}
	for _, s := range surfaces {
		base.surfaces[s.key] = s
	}
	out, err := exec.Command("git", "-C", serverDir, "show",
		mergeBase+":server/internal/archguard/testdata/"+hostWidthBaseline).Output()
	if err != nil {
		return base // the change that adds the ratchet is held to its own baseline
	}
	list, problems := parseHostWidths(string(out))
	if len(problems) > 0 {
		t.Fatalf("the baseline at the merge base %s does not read: %s", mergeBase, strings.Join(problems, "; "))
	}
	base.list = &list
	return base
}

// TestAssistantHostWidthOnlyShrinks holds every component's Host and the platform's own interfaces to their widths
// (judgeHostWidths). With ASSISTANT_HOST_WIDTH_UPDATE set it first lowers the baseline to the widths now, never
// raising a number.
func TestAssistantHostWidthOnlyShrinks(t *testing.T) {
	dir := filepath.Join(serverDir, filepath.FromSlash(hostWidthDir))
	now, err := measureHostWidths(readHostWidthFiles(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(now) == 0 {
		t.Fatalf("found no Host interface under %s", dir)
	}
	text := readTestdata(t, hostWidthBaseline)
	list, problems := parseHostWidths(text)
	for _, p := range problems {
		t.Error(p)
	}
	if len(problems) > 0 {
		return
	}
	if os.Getenv(hostWidthUpdate) != "" {
		if lowered := lowerHostWidths(text, now); lowered != text {
			if err := os.WriteFile(filepath.Join("testdata", hostWidthBaseline), []byte(lowered), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Logf("lowered testdata/%s to the widths now", hostWidthBaseline)
			list, _ = parseHostWidths(lowered)
		}
	}
	var base *hostWidthBase
	if mergeBase := domainMergeBase(t); mergeBase != "" {
		base = hostWidthAt(t, mergeBase, dir)
	}
	v := judgeHostWidths(now, list, base)
	for _, s := range v.summary {
		t.Log("host width: " + s)
	}
	for _, n := range v.notices {
		t.Log("notice: " + n)
	}
	for _, f := range v.failures {
		t.Error(guardDiagnostic(t.Name(), f, "Narrow the component Host interface"))
	}
}

// TestAssistantHostWidthGoodPathExists keeps the GOOD example a message names from going stale.
func TestAssistantHostWidthGoodPathExists(t *testing.T) {
	good, _, _ := strings.Cut(hostWidthGood, " (")
	if _, err := os.Stat(filepath.Join(serverDir, "..", filepath.FromSlash(good))); err != nil {
		t.Errorf("the GOOD path %s does not exist", good)
	}
}
