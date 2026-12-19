package domainrules

import "strings"

// movesHint is how the lists follow code that moved between packages: it carries their lines along git's renames
// (Carried), and adds no room beyond what the moves carried (Base.exports).
const movesHint = "python3 scripts/test/name_freezes.py moves"

// A Move is one .go file git found renamed since the merge base: the package directory it was in there and the one
// it is in now, and the file's path there and now, all under the root.
type Move struct{ From, To, Old, New string }

// A Base is what a change is held to besides its own lists, given a merge base whose lists have landed: the counts
// there, its lists, and the files the change moved. A count may not rise above its count at the merge base, and the
// lists take no line the merge base's lack unless a move carried it, so no change grants itself room.
type Base struct {
	Measure Measure // the merge base's tree, measured with its files put back
	Lists   Lists   // the merge base's undeclared.txt, legacy_edges.txt and baseline.txt
	Moves   []Move
	Structs map[string][]Struct // by file: the struct types of the packages the moves connect there (MovedStructs)
}

// recordRule is the count the moves may carry the records they exported in (Base.exports).
const recordRule = "app-exported-record"

// MovedStructs is the struct types each file of the packages moves connect (newGroups) declared in pkgs, the merge
// base's tree, by its path there: Base.Structs.
func MovedStructs(pkgs []*Pkg, moves []Move) (map[string][]Struct, error) {
	g := newGroups(moves)
	return structs(pkgs, func(rel string) bool { return g.moved(dirOf(rel)) })
}

// A carry is what the moves carried in a group's record count (Base.exports): the records they exported and those they
// unexported, by name.
type carry struct{ exported, unexported []string }

// rise is how far a group's record count, and its lines, may rise for what the moves carried: the records they
// exported that none of paid names (allowances that give room for those types already), less the records they
// unexported, and never below zero. A move out of a package exports what the package still uses and unexports what it
// no longer shares: only the difference moved with the code, so the carry gives no room for a new record. unpaid is
// how many of the exported records paid does not name.
func (c carry) rise(paid []string) (rise, unpaid int) {
	for _, name := range c.exported {
		if !contains(paid, name) {
			unpaid++
		}
	}
	return max(0, unpaid-len(c.unexported)), unpaid
}

// carried is what a failure says the moves carried: "<rise> records the moves exported" when that is all, else
// "<rise> the moves carried, <n> records they exported, <k> of them allowed already, less <m> they unexported", the
// parts that apply; with the names when names is set.
func (c carry) carried(paid []string, names bool) string {
	list := func(l []string) string {
		if !names {
			return ""
		}
		return " (" + strings.Join(l, ", ") + ")"
	}
	rise, unpaid := c.rise(paid)
	if len(c.unexported) == 0 && unpaid == len(c.exported) {
		return itoa(rise) + " records the moves exported" + list(c.exported)
	}
	s := itoa(rise) + " the moves carried, " + itoa(len(c.exported)) + " records they exported" + list(c.exported)
	if n := len(c.exported) - unpaid; n > 0 {
		s += ", " + itoa(n) + " of them allowed already"
	}
	if len(c.unexported) > 0 {
		s += ", less " + itoa(len(c.unexported)) + " they unexported" + list(c.unexported)
	}
	return s
}

// A typeAt is a struct type and the file that declares it, under the root.
type typeAt struct {
	file string
	Struct
}

// exports is, by group ("<group> app-exported-record"), what the moves carried in its record count. A type moves when
// one of the group's packages declared it at the merge base and another declares it now, named alike but for the case
// of its first letter (a move may rename its fields as it exports them), or, in a file git renamed into another
// package, with the same fields under another name; each type moves once. The moves unexported a record (one the group
// counted at the merge base and counts no more) that moved to a struct type the group declares uncounted and did not.
// They exported a record (one the group did not count at the merge base and counts now) that moved from a struct type
// the group did not count there and declares uncounted no more, while no copy stays: the type uncounted under its name
// or its exported one, a function's type of that name with its fields, or, in the file git renamed its file to, a type
// new to the group with its fields that no record they unexported became. A record that moved from no type is new, as
// is one exported where it was.
func (b *Base) exports(now Measure, pkgs []*Pkg, g groups) (map[string]carry, error) {
	nowStructs, err := structs(pkgs, func(rel string) bool { return g.moved(dirOf(rel)) })
	if err != nil {
		return nil, err
	}
	countedBy := func(m Measure) map[string]bool { // "<group> <name>": a record the group counts
		out := map[string]bool{}
		for id, names := range m.Names {
			if key, rule, _ := strings.Cut(id, " "); rule == recordRule && g.moved(key) {
				for name := range names {
					out[g.of(key)+" "+name] = true
				}
			}
		}
		return out
	}
	// counts says whether m counts t: a record its package counts by that name.
	counts := func(m Measure, t typeAt) bool { return t.Record && m.Names[dirOf(t.file)+" "+recordRule][t.Name] }
	type side struct {
		counted   map[string]bool     // "<group> <name>": a record the group counts
		uncounted map[string]bool     // "<group> <name lowered>": a top-level struct type the group does not count
		local     map[string]bool     // "<group> <name lowered> <fields>": a struct type a function of the group declares
		types     map[string][]typeAt // by group: its top-level struct types, sorted
	}
	read := func(m Measure, by map[string][]Struct) side {
		s := side{counted: countedBy(m), uncounted: map[string]bool{}, local: map[string]bool{}, types: map[string][]typeAt{}}
		for file, types := range by {
			dir := dirOf(file)
			if !g.moved(dir) {
				continue
			}
			group := g.of(dir)
			for _, t := range types {
				switch {
				case t.Local:
					s.local[group+" "+lower(t.Name)+" "+t.Fields] = true
				case !counts(m, typeAt{file, t}):
					s.uncounted[group+" "+lower(t.Name)] = true
					fallthrough
				default:
					s.types[group] = append(s.types[group], typeAt{file, t})
				}
			}
		}
		for _, types := range s.types {
			sortSlice(types, func(a, b typeAt) bool { return a.Name < b.Name || a.Name == b.Name && a.file < b.file })
		}
		return s
	}
	then, cur := read(b.Measure, b.Structs), read(now, nowStructs)
	groupNames := map[string]bool{}
	for d := range g {
		groupNames[g.of(d)] = true
	}
	out := map[string]carry{}
	for group := range groupNames {
		var added, hidden, gone, left []typeAt
		for _, t := range cur.types[group] {
			switch {
			case counts(now, t) && !then.counted[group+" "+t.Name]:
				added = append(added, t)
			case !counts(now, t) && !then.uncounted[group+" "+lower(t.Name)]:
				hidden = append(hidden, t)
			}
		}
		for _, t := range then.types[group] {
			switch {
			case counts(b.Measure, t) && !cur.counted[group+" "+t.Name]:
				gone = append(gone, t)
			case !counts(b.Measure, t) && !cur.uncounted[group+" "+lower(t.Name)] &&
				!cur.local[group+" "+lower(t.Name)+" "+t.Fields]:
				left = append(left, t)
			}
		}
		var c carry
		var copies []typeAt // the types new to the group that no record it unexported became: where a copy may stay
		unexported := moved(gone, hidden, b.Moves)
		for _, h := range hidden {
			became := false
			for _, p := range unexported {
				became = became || p[1] == h
			}
			if !became {
				copies = append(copies, h)
			}
		}
		var freed []typeAt
		for _, t := range left {
			if !renamedCopy(t, copies, b.Moves) {
				freed = append(freed, t)
			}
		}
		for _, p := range moved(freed, added, b.Moves) {
			c.exported = append(c.exported, p[1].Name)
		}
		for _, p := range unexported {
			c.unexported = append(c.unexported, p[0].Name)
		}
		if len(c.exported) > 0 {
			sortStrings(c.exported)
			sortStrings(c.unexported)
			out[group+" "+recordRule] = c
		}
	}
	return out, nil
}

// renamedCopy says whether a type the merge base had stays, under another name, in the file git renamed its file to:
// whether that file declares one of now (the types new to the group that it declares uncounted, and that no record it
// unexported became) with its fields.
func renamedCopy(t typeAt, now []typeAt, moves []Move) bool {
	for _, m := range moves {
		if m.Old != t.file {
			continue
		}
		for _, n := range now {
			if n.file == m.New && t.Fields != "" && n.Fields == t.Fields {
				return true
			}
		}
	}
	return false
}

// moved is the pairs of earlier types (the merge base's) and later ones (now) that are one type that moved between a
// group's packages (Base.exports): first by name, then by fields in a file git renamed. Each type pairs once.
func moved(earlier, later []typeAt, moves []Move) [][2]typeAt {
	used := make([]bool, len(earlier))
	var out [][2]typeAt
	take := func(l typeAt, same func(e typeAt) bool) bool {
		for i, e := range earlier {
			if !used[i] && same(e) {
				used[i] = true
				out = append(out, [2]typeAt{e, l})
				return true
			}
		}
		return false
	}
	var rest []typeAt
	for _, l := range later {
		if !take(l, func(e typeAt) bool {
			return lower(e.Name) == lower(l.Name) && dirOf(e.file) != dirOf(l.file)
		}) {
			rest = append(rest, l)
		}
	}
	for _, l := range rest {
		take(l, func(e typeAt) bool {
			if e.Fields == "" || e.Fields != l.Fields {
				return false
			}
			for _, m := range moves {
				if m.From != m.To && m.Old == e.file && m.New == l.file {
					return true
				}
			}
			return false
		})
	}
	return out
}

// exportNotices says, for each group the moves exported records into (Base.exports), how many and which, and those
// they unexported, so that a count line that rises by the difference is read as carried.
func exportNotices(g groups, carried map[string]carry) []string {
	var gids []string
	for gid := range carried {
		gids = append(gids, gid)
	}
	sortStrings(gids)
	var out []string
	for _, gid := range gids {
		group, rule, _ := strings.Cut(gid, " ")
		var keys []string
		for d, r := range g {
			if r == group {
				keys = append(keys, d)
			}
		}
		sortStrings(keys)
		c := carried[gid]
		rise, _ := c.rise(nil)
		text := strings.Join(keys, ", ") + " " + rule + ": " + itoa(len(c.exported)) + " records the moves exported " +
			"are carried: each moved from a struct type these packages declared at the merge base with an unexported " +
			"name or no exported field into another of them, named alike or, in a file git renamed, with the same " +
			"fields: " + strings.Join(c.exported, ", ")
		if len(c.unexported) > 0 {
			text += "; less the " + itoa(len(c.unexported)) + " records they unexported, moved the other way: " +
				strings.Join(c.unexported, ", ")
		}
		out = append(out, text+"; so their count and lines may rise by "+itoa(rise)+" ("+movesHint+" writes the lines)")
	}
	return out
}

// upper and lower are name with its first letter upper- or lower-cased: the spelling exporting a name gives, and the
// one it had.
func upper(name string) string {
	first := name[:min(len(name), 1)]
	return strings.ToUpper(first) + name[len(first):]
}

func lower(name string) string {
	first := name[:min(len(name), 1)]
	return strings.ToLower(first) + name[len(first):]
}

// groups is the package directories the moves connect: moved code takes its counts and its frozen names along, so the
// directories files moved between are held together. Each directory a move touches maps to its group's name, the
// least directory in it; one no move touches is in no group.
type groups map[string]string

// newGroups is the groups of moves, a file renamed within its directory left out.
func newGroups(moves []Move) groups {
	parent := map[string]string{}
	var find func(d string) string
	find = func(d string) string {
		if p, ok := parent[d]; ok && p != d {
			root := find(p)
			parent[d] = root
			return root
		}
		parent[d] = d
		return d
	}
	for _, m := range moves {
		if m.From == m.To {
			continue
		}
		a, b := find(m.From), find(m.To)
		if b < a {
			a, b = b, a
		}
		parent[b] = a
	}
	g := groups{}
	for d := range parent {
		g[d] = find(d)
	}
	return g
}

// of is the group dir is in: its name, or dir itself when no move touches it.
func (g groups) of(dir string) string {
	if r, ok := g[dir]; ok {
		return r
	}
	return dir
}

// moved says whether a move touches dir.
func (g groups) moved(dir string) bool {
	_, ok := g[dir]
	return ok
}

// edgeParts is a frozen import's package and path, "(test)" kept with the package: "internal/hub (test) imports
// internal/sessionhistory" -> "internal/hub (test)", "internal/sessionhistory".
func edgeParts(name string) (string, string) {
	pkg, path, _ := strings.Cut(name, " imports ")
	return pkg, path
}

// edgeDir is the package directory an edge's package part names, "(test)" left out.
func edgeDir(pkg string) string { return strings.TrimSuffix(pkg, " (test)") }

// edgeGroup is the edge a frozen import is, wherever its package and path moved: the groups of both.
func (g groups) edgeGroup(name string) string {
	pkg, path := edgeParts(name)
	return g.of(edgeDir(pkg)) + strings.TrimPrefix(pkg, edgeDir(pkg)) + " imports " + g.of(path)
}

// edgeMoved says whether a move touches the package or the path of a frozen import.
func (g groups) edgeMoved(name string) bool {
	pkg, path := edgeParts(name)
	return g.moved(edgeDir(pkg)) || g.moved(path)
}

// added is what the lists have that the merge base's lack and no move carried: undeclared and frozen-import names,
// allowances, and room in a count: a count line and the allowances beside it may give no more room than the merge
// base's did, the packages files moved between taken together, and what the moves carried (Base.exports). A line
// comes only from the change that adds a list, the day it lands; after that it is the merge base's, or it followed
// code that moved, and a count's room only falls (lower_baselines.py taking an allowance into its count keeps it the
// same).
func (b *Base) added(l Lists, g groups, carried map[string]carry) []string {
	var out []string
	for _, e := range l.Undeclared.Entries {
		if !b.carriesName(b.Lists.Undeclared, e.Name, g.of) {
			out = append(out, undeclaredFile+" line "+itoa(e.Line)+": "+e.Name+" is not on the merge base's list, and no "+
				"package on it moved there: a new package declares its layer from its first line (docs/server/"+
				"architecture.md \"Domain model\"); one that moved carries its line with "+movesHint)
		}
	}
	for _, e := range l.Edges.Entries {
		if !b.carriesName(b.Lists.Edges, e.Name, g.edgeGroup) {
			out = append(out, edgesFile+" line "+itoa(e.Line)+": "+e.Name+" is not on the merge base's list, and no "+
				"import on it moved there: change the import (the line above names its rule); one that moved carries "+
				"its line with "+movesHint)
		}
	}
	for _, e := range l.Baseline.Entries {
		if e.Allowance() && !b.allowsType(e, g) {
			out = append(out, baselineFile+" line "+itoa(e.Line)+": the allowance for "+e.Name+" ("+strings.Join(e.PRs, " ")+
				") is not on the merge base's baseline: allowances were the open PRs' the day the baseline landed, "+
				"and none is added since")
		}
	}
	return append(out, b.roomRises(l, g, carried)...)
}

// roomRises is the counts whose lines give more room than the merge base's: a count line's count plus one for each
// allowance beside it that the merge base lists (one it does not list fails on its own), summed over the packages
// files moved between, what the moves carried (carry.rise, the merge base's allowances paying for theirs) added to the
// merge base's. Without it, a raised or new count line would pass wherever a base holds the count and give room
// wherever none does.
func (b *Base) roomRises(l Lists, g groups, carried map[string]carry) []string {
	room := func(bl Baseline, listed func(BaselineEntry) bool) (map[string]int, map[string][]BaselineEntry, []string) {
		total, lines := map[string]int{}, map[string][]BaselineEntry{}
		var order []string
		for _, e := range bl.Entries {
			n := e.Count
			if e.Allowance() {
				if !listed(e) {
					continue
				}
				n = 1
			}
			gid := g.of(e.Key) + " " + e.Rule
			if _, ok := lines[gid]; !ok {
				order = append(order, gid)
			}
			total[gid] += n
			lines[gid] = append(lines[gid], e)
		}
		return total, lines, order
	}
	now, lines, order := room(l.Baseline, func(e BaselineEntry) bool { return b.allowsType(e, g) })
	then, _, _ := room(b.Lists.Baseline, func(BaselineEntry) bool { return true })
	paid := b.allowed(g)
	var out []string
	for _, gid := range order {
		rise, _ := carried[gid].rise(paid[gid])
		if now[gid] <= then[gid]+rise {
			continue
		}
		var at []string
		for _, e := range lines[gid] {
			at = append(at, itoa(e.Line))
		}
		_, rule, _ := strings.Cut(gid, " ")
		var keys []string
		for _, e := range lines[gid] {
			if !contains(keys, e.Key) {
				keys = append(keys, e.Key)
			}
		}
		gives := "the " + itoa(then[gid]) + " the merge base's baseline gives"
		if len(carried[gid].exported) > 0 {
			gives += " and the " + carried[gid].carried(paid[gid], false)
		}
		out = append(out, baselineFile+" line "+strings.Join(at, ", ")+": "+strings.Join(keys, ", ")+" "+rule+
			" gives room for "+itoa(now[gid])+", more than "+gives+": a count's line only falls, so put it back "+
			"and fix the code its count names; code that only moved here carries its lines with "+movesHint)
	}
	return out
}

// allowed is, by group ("<group> <rule>"), the types the merge base's allowances give room for: one each in the room
// its lines give (roomRises), and none of them carried again (carry.rise).
func (b *Base) allowed(g groups) map[string][]string {
	out := map[string][]string{}
	for _, e := range b.Lists.Baseline.Entries {
		if e.Allowance() {
			gid := g.of(e.Key) + " " + e.Rule
			out[gid] = append(out[gid], e.Name)
		}
	}
	return out
}

// A GroupCarry is one group of packages the moves connect (newGroups), what they carried in its record count, and what
// it counts, for a check that holds the group outside TestDomainLayers: scripts/ci/changed_ratchets.py at merge time,
// through archguard's TestDomainCarry.
type GroupCarry struct {
	Packages   []string // the group's package directories, under the root, sorted
	Rise       int      // how far the group's record lines may rise together over the merge base's (carry.rise)
	Exported   []string // the records the moves exported (Base.exports)
	Paid       []string // those of them an allowance of the merge base's baseline gives room for already
	Unexported []string // the records the moves unexported
	Count      int      // the records the group counts in the tree now
	Held       int      // the most it may count there (Base.held)
	New        []string // the records it counts now that it did not at the merge base and no move exported
}

// Carries is, for each group of packages b's moves connect, ordered by its first package, its packages, what the moves
// carried in its app-exported-record count and what it counts, as TestDomainLayers holds the group: its lines, a count
// line's count and one for each allowance summed over the group, may give room for their total in b's baseline plus
// Rise and no more (roomRises), and its count may not pass Held (movedRises). now is the measure of the tree the moves
// left, pkgs its packages (the group's at least) and lists its lists, whose allowances for types in the tree add to
// Held as Base.held takes them. Lists with problems, b's or lists, are an error: TestDomainLayers fails them on their
// own (Judge), and what they hold could count twice (an allowance repeated would be two in Held).
func (b *Base) Carries(now Measure, pkgs []*Pkg, lists Lists) ([]GroupCarry, error) {
	var problems []string
	for _, p := range b.Lists.Problems {
		problems = append(problems, "the merge base's "+p)
	}
	if problems = append(problems, lists.Problems...); len(problems) > 0 {
		return nil, listProblems(problems)
	}
	g := newGroups(b.Moves)
	carried, err := b.exports(now, pkgs, g)
	if err != nil {
		return nil, err
	}
	paid := b.allowed(g)
	members := map[string][]string{}
	for d, group := range g {
		members[group] = append(members[group], d)
	}
	var out []GroupCarry
	for group, dirs := range members {
		gid := group + " " + recordRule
		c := carried[gid]
		rise, _ := c.rise(paid[gid])
		var allowed []string
		for _, name := range c.exported {
			if contains(paid[gid], name) {
				allowed = append(allowed, name)
			}
		}
		sortStrings(dirs)
		var inTree []BaselineEntry // as movedRises takes them: the allowances whose types the tree has where they say
		for _, e := range lists.Baseline.Entries {
			if e.Allowance() && e.Rule == recordRule && g.moved(e.Key) && g.of(e.Key) == group &&
				now.Names[e.ID()][e.Name] {
				inTree = append(inTree, e)
			}
		}
		held, _, _ := b.held(gid, g, inTree, carried)
		count := 0
		for _, d := range dirs {
			count += now.Counts[d+" "+recordRule]
		}
		out = append(out, GroupCarry{Packages: dirs, Rise: rise, Exported: c.exported, Paid: allowed,
			Unexported: c.unexported, Count: count, Held: held, New: b.newRecordNames(now, g, dirs, carried)})
	}
	sortSlice(out, func(a, b GroupCarry) bool { return a.Packages[0] < b.Packages[0] })
	return out, nil
}

// listProblems is Carries' error for lists with problems.
type listProblems []string

func (p listProblems) Error() string {
	return "the lists fail TestDomainLayers as they read, so nothing is carried: " + strings.Join(p, "; ")
}

// carriesName says whether the merge base's list has name, or a name in the same group (as key puts it).
func (b *Base) carriesName(list Names, name string, key func(string) string) bool {
	for _, o := range list.Entries {
		if o.Name == name || key(o.Name) == key(name) {
			return true
		}
	}
	return false
}

// allowsType says whether the merge base's baseline has allowance e, in its package or one it moved from.
func (b *Base) allowsType(e BaselineEntry, g groups) bool {
	for _, o := range b.Lists.Baseline.Entries {
		if o.Allowance() && o.Rule == e.Rule && o.Name == e.Name && g.of(o.Key) == g.of(e.Key) {
			return true
		}
	}
	return false
}

// fresh is how many of allowed (allowances whose types are in the tree, at key and rule) the merge base's baseline
// lists while the merge base's tree lacks their types: the room the PR they name takes when it lands. An allowance the
// change wrote itself gives none.
func (b *Base) fresh(allowed []BaselineEntry, g groups, keys []string) int {
	return len(b.freshTypes(allowed, g, keys))
}

// freshTypes is the types of the allowances fresh counts.
func (b *Base) freshTypes(allowed []BaselineEntry, g groups, keys []string) []string {
	var out []string
	for _, e := range allowed {
		if !b.allowsType(e, g) {
			continue
		}
		had := false
		for _, k := range keys {
			had = had || b.Measure.Names[k+" "+e.Rule][e.Name]
		}
		if !had {
			out = append(out, e.Name)
		}
	}
	return out
}

// movedRises is the failures of the groups whose counts rose: with a base, the packages files moved between are held
// together to their total at the merge base, plus the room their allowances give and what the moves carried
// (Base.held), since moved code carries its count. byID and found are the counts and the findings by "<key> <rule>",
// for the lines that name what was counted; a record count's line names the records new since the merge base too.
func (b *Base) movedRises(now Measure, lists Lists, g groups, carried map[string]carry, byID map[string]Count,
	found map[string][]Finding) []string {
	type total struct {
		now     int
		keys    []string
		allowed []BaselineEntry
	}
	totals := map[string]*total{}
	var order []string
	at := func(id string) (*total, string) {
		key, rule, _ := strings.Cut(id, " ")
		if !g.moved(key) {
			return nil, ""
		}
		gid := g.of(key) + " " + rule
		t := totals[gid]
		if t == nil {
			t = &total{}
			totals[gid] = t
			order = append(order, gid)
		}
		if !contains(t.keys, key) {
			t.keys = append(t.keys, key)
		}
		return t, rule
	}
	for id, n := range now.Counts {
		if t, rule := at(id); t != nil && !strict(rule) {
			t.now += n
		}
	}
	for id := range b.Measure.Counts {
		at(id)
	}
	for _, e := range lists.Baseline.Entries {
		if t, _ := at(e.ID()); t != nil && e.Allowance() && now.Names[e.ID()][e.Name] {
			t.allowed = append(t.allowed, e)
		}
	}
	sortStrings(order)
	var out []string
	for _, gid := range order {
		t := totals[gid]
		_, rule, _ := strings.Cut(gid, " ")
		top, rise, paid := b.held(gid, g, t.allowed, carried)
		if t.now <= top {
			continue
		}
		sortStrings(t.keys)
		var counted []string
		var pos string
		for _, k := range t.keys {
			id := k + " " + rule
			if c, ok := byID[id]; ok {
				if pos == "" {
					pos = c.Pos.Filename
				}
				counted = append(counted, c.Names...)
			}
			for _, f := range found[id] {
				out = append(out, f.String())
			}
		}
		keys := strings.Join(t.keys, ", ")
		over, above := itoa(top)+" together", "their "+itoa(top)+" at the merge base"
		if c := carried[gid]; len(c.exported) > 0 {
			over = itoa(top) + " together: " + itoa(top-rise) + " at the merge base and " + c.carried(paid, false)
			above = "their " + itoa(top-rise) + " at the merge base and the " + c.carried(paid, true)
		}
		if pos != "" {
			line := pos + ":1: " + message(rule, keys+" add "+countWhat(rule)+" (count "+itoa(t.now)+" > "+over+")") +
				". Counted: " + strings.Join(counted, ", ") + "."
			if rule == recordRule {
				line += b.newRecords(now, g, t.keys, carried)
			}
			out = append(out, line)
		}
		out = append(out, keys+" "+rule+": "+itoa(t.now)+" now together, above "+above+": code that moves carries "+
			"its count, and the packages it moved between are held together, so the count only falls; fix the code "+
			"the lines above name")
	}
	return out
}

// held is the most the packages of group gid ("<group> <rule>") may count together with a base: their count at the
// merge base, one for each of allowed (its allowances whose types are in the tree) that the merge base's baseline lists
// while its tree lacks the type, and what the moves carried (carry.rise), those allowances paying for the records they
// name; and that rise, and the types those allowances name. movedRises fails a group above it, and Carried raises no
// line beyond it.
func (b *Base) held(gid string, g groups, allowed []BaselineEntry, carried map[string]carry) (top, rise int,
	paid []string) {
	var keys []string
	for id, c := range b.Measure.Counts {
		if key, rule, _ := strings.Cut(id, " "); g.of(key)+" "+rule == gid {
			top += c
			keys = append(keys, key)
		}
	}
	paid = b.freshTypes(allowed, g, keys)
	rise, _ = carried[gid].rise(paid)
	return top + len(paid) + rise, rise, paid
}

// newRecords is what a failure of a record count of keys, packages the moves connect, says of the records they count
// now that no package of their group counted at the merge base and no move exported (Base.exports): " New since the
// merge base, and no move exported them: <names>.", or "" when there are none.
func (b *Base) newRecords(now Measure, g groups, keys []string, carried map[string]carry) string {
	out := b.newRecordNames(now, g, keys, carried)
	if len(out) == 0 {
		return ""
	}
	return " New since the merge base, and no move exported them: " + strings.Join(out, ", ") + "."
}

// newRecordNames is the records newRecords names, sorted.
func (b *Base) newRecordNames(now Measure, g groups, keys []string, carried map[string]carry) []string {
	group := g.of(keys[0])
	had := map[string]bool{}
	for id, names := range b.Measure.Names {
		if key, rule, _ := strings.Cut(id, " "); rule == recordRule && g.moved(key) && g.of(key) == group {
			for name := range names {
				had[name] = true
			}
		}
	}
	var out []string
	for _, k := range keys {
		for name := range now.Names[k+" "+recordRule] {
			if !had[name] && !contains(carried[group+" "+recordRule].exported, name) {
				out = append(out, name)
			}
		}
	}
	sortStrings(out)
	return out
}

// ListTexts is the text of the three lists under archguard/testdata/domain_layers.
type ListTexts struct{ Undeclared, Edges, Baseline string }

// Carried is the lists' texts with what moved carried along (python3 scripts/test/name_freezes.py moves, from git's
// renames since the merge base, base.Moves). In each group of directories the moves connect: undeclared.txt lists the
// group's packages that declare no layer, if it listed one of the group's before; legacy_edges.txt holds the group's
// frozen imports under their names now, if it held them before; and baseline.txt's count lines become the group's
// counts now, if its lines held them all before, or the moves carried a rise (Base.exports) and the group is no
// higher than the check holds it to (Base.held), with the allowances whose types are in the tree
// taken in, and a waiting allowance of a package that is gone moves to the package most of its files went to. It adds
// no other room: a group whose counts rose beyond that keeps its lines, and the check fails on it.
func Carried(t ListTexts, l Lists, findings []Finding, counts []Count, pkgs []*Pkg, base *Base) (ListTexts, error) {
	moves := base.Moves
	g := newGroups(moves)
	now := Measured(findings, counts)
	exported, err := base.exports(now, pkgs, g)
	if err != nil {
		return t, err
	}
	exists, bare := map[string]bool{}, map[string]bool{}
	for _, p := range pkgs {
		exists[p.Rel] = true
		if p.Layer == "" && len(p.declared) == 0 {
			bare[p.Rel] = true
		}
	}

	// undeclared.txt: the packages of a group it froze that declare no layer now.
	frozen := map[string]bool{}
	listed := map[string]bool{}
	for _, e := range l.Undeclared.Entries {
		listed[e.Name] = true
		if len(e.PRs) == 0 && g.moved(e.Name) {
			frozen[g.of(e.Name)] = true
		}
	}
	drop, add := map[string]bool{}, map[string]bool{}
	for _, e := range l.Undeclared.Entries {
		if len(e.PRs) == 0 && frozen[g.of(e.Name)] && !bare[e.Name] {
			drop[e.Name] = true
		}
	}
	for d := range bare {
		if g.moved(d) && frozen[g.of(d)] && !listed[d] {
			add[d] = true
		}
	}
	out := t
	out.Undeclared = renamed(t.Undeclared, l.Undeclared, drop, add)

	// legacy_edges.txt: the imports that happen now in place of a frozen one that moved.
	happening := map[string]bool{}
	for _, f := range findings {
		if f.Edge != "" && f.Rule != "layer-declared" {
			happening[f.Edge] = true
		}
	}
	carried := map[string]bool{}
	listed = map[string]bool{}
	for _, e := range l.Edges.Entries {
		listed[e.Name] = true
		if g.edgeMoved(e.Name) {
			carried[g.edgeGroup(e.Name)] = true
		}
	}
	drop, add = map[string]bool{}, map[string]bool{}
	for _, e := range l.Edges.Entries {
		if g.edgeMoved(e.Name) && !happening[e.Name] {
			drop[e.Name] = true
		}
	}
	for name := range happening {
		if !listed[name] && carried[g.edgeGroup(name)] {
			add[name] = true
		}
	}
	out.Edges = renamed(t.Edges, l.Edges, drop, add)

	out.Baseline = carriedBaseline(t.Baseline, l.Baseline, now, g, exists, base, exported)
	return out, nil
}

// carriedBaseline is Carried on baseline.txt: see there.
func carriedBaseline(text string, b Baseline, now Measure, g groups, exists map[string]bool, base *Base,
	carried map[string]carry) string {
	type total struct {
		lines, now int
		allowed    []BaselineEntry
	}
	totals := map[string]*total{}
	for _, e := range b.Entries {
		if !g.moved(e.Key) {
			continue
		}
		gid := g.of(e.Key) + " " + e.Rule
		if totals[gid] == nil {
			totals[gid] = &total{}
		}
		switch {
		case !e.Allowance():
			totals[gid].lines += e.Count
		case inGroup(now, g, e):
			totals[gid].allowed = append(totals[gid].allowed, e)
		}
	}
	for id, n := range now.Counts {
		key, rule, _ := strings.Cut(id, " ")
		if t := totals[g.of(key)+" "+rule]; t != nil && g.moved(key) {
			t.now += n
		}
	}
	// where[d] is the directory most of d's moved files went to.
	went := map[string]map[string]int{}
	for _, m := range base.Moves {
		if m.From != m.To {
			if went[m.From] == nil {
				went[m.From] = map[string]int{}
			}
			went[m.From][m.To]++
		}
	}
	where := func(d string) string {
		best, most := d, 0
		for to, n := range went[d] {
			if n > most || n == most && to < best {
				best, most = to, n
			}
		}
		return best
	}
	// A group's lines hold its counts now, or, when the moves carried a rise (Base.exports), the group is no higher
	// than the check holds it to (Base.held), which counts from the merge base: lines that carried the rise already
	// give no more room on a second run, and a record the moves did not carry keeps the lines.
	carries := func(e BaselineEntry) bool {
		gid := g.of(e.Key) + " " + e.Rule
		t := totals[gid]
		if t == nil || !g.moved(e.Key) {
			return false
		}
		top, rise, _ := base.held(gid, g, t.allowed, carried)
		return t.now <= t.lines+len(t.allowed) || rise > 0 && t.now <= top
	}
	var kept []BaselineEntry
	for _, e := range b.Entries {
		switch {
		case !carries(e):
			kept = append(kept, e)
		case e.Allowance() && !inGroup(now, g, e):
			if !exists[e.Key] {
				e.Key = where(e.Key)
			}
			kept = append(kept, e)
		}
	}
	for id, n := range now.Counts {
		key, rule, _ := strings.Cut(id, " ")
		if n > 0 && g.moved(key) && carries(BaselineEntry{Key: key, Rule: rule}) {
			kept = append(kept, BaselineEntry{Key: key, Rule: rule, Count: n})
		}
	}
	return composeBaseline(text, kept)
}

// inGroup says whether an allowance's type is in any package of its group now.
func inGroup(now Measure, g groups, e BaselineEntry) bool {
	for id, names := range now.Names {
		key, rule, _ := strings.Cut(id, " ")
		if rule == e.Rule && g.of(key) == g.of(e.Key) && names[e.Name] {
			return true
		}
	}
	return false
}

// renamed is a freeze list's text with the names in drop taken out and those in add put among the names it had when
// it was frozen, sorted; its comments and pending entries stay where they are.
func renamed(text string, n Names, drop, add map[string]bool) string {
	if len(drop) == 0 && len(add) == 0 {
		return text
	}
	var names []string
	frozen := map[int]bool{} // the lines of the names it had when it was frozen
	for _, e := range n.Entries {
		if len(e.PRs) > 0 {
			continue
		}
		frozen[e.Line] = true
		if !drop[e.Name] {
			names = append(names, e.Name)
		}
	}
	for name := range add {
		names = append(names, name)
	}
	sortStrings(names)
	lines := strings.Split(text, "\n")
	// The names go where the first frozen one was; with none, before the first entry or at the end.
	at := -1
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if frozen[i+1] || at < 0 && t != "" && !strings.HasPrefix(t, "#") {
			at = i
			break
		}
	}
	if at < 0 {
		at = len(lines)
		if at > 0 && lines[at-1] == "" {
			at-- // the newline the text ends with
		}
	}
	var out []string
	for i, line := range lines {
		if i == at {
			out = append(out, names...)
		}
		if !frozen[i+1] {
			out = append(out, line)
		}
	}
	if at == len(lines) {
		out = append(out, names...)
	}
	return strings.Join(out, "\n")
}

// Moves is the package moves among git's renames, each {from, to} as paths under the root: the .go files Load reads,
// as the directory each left and the one it is in now, and the file's paths.
func Moves(renames [][2]string) []Move {
	var out []Move
	for _, r := range renames {
		from, to := r[0], r[1]
		if strings.HasSuffix(from, ".go") && strings.HasSuffix(to, ".go") && !skipped(from) && !skipped(to) {
			out = append(out, Move{From: dirOf(from), To: dirOf(to), Old: from, New: to})
		}
	}
	return out
}
