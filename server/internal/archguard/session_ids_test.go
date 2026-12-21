package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every way a session comes to be under a new id is guarded (#33523). A private-DM visitor's start answered under an id
// its computer picked is kept as theirs only when no start of the owner's there could have made that session: so each
// start the owner makes under an id its computer picks is one the manager knows of from before it is sent until it
// answers, and none carrying a visitor's conversation into a new session is made. The tests below find the sessions'
// ids where they are made: every node method the hub sends that makes a session, and every id the node makes.

// hubSessionGuards are how the hub asks the manager before it sends a node method making a session
// (nodeStartMethods): agents.start_params for an app's start (agentStartParams), agents.forks for one carrying a
// session's conversation or none (forks; carrying asks it and reports the start's end, carry around a node call).
var hubSessionGuards = []string{"agentStartParams", "forks", "carry", "carrying"}

// hubSessionTables are the hub's tables naming such a method (a route's node method), with the function that sends
// their methods, which must ask the manager as the hub's other senders do.
var hubSessionTables = map[string]string{"nodeActions": "nodeAction"}

// TestHubAsksTheManagerBeforeAnyNewSession: a function of the hub that sends a node method making a session asks the
// manager first (hubSessionGuards); a table naming one is sent by such a function. A new route sending session.start,
// session.fork, session.clear, session.modes (a launcher switch's pick), panes.agent or a message with apply_switch
// (which carries the switch out) without asking fails here, as does a table no function is said to send.
func TestHubAsksTheManagerBeforeAnyNewSession(t *testing.T) {
	funcs := parsePackageFuncs(t, filepath.Join("..", "hub"))
	sends, tables := hubSessionSends(t, filepath.Join("..", "hub"))
	if t.Logf("sent by %v; tables %v", sends, tables); len(sends) == 0 {
		t.Fatal("no function of the hub sends a node method making a session: the scan is broken")
	}
	for _, name := range sends {
		if !funcs[name].callsAny(hubSessionGuards) {
			t.Errorf("hub.%s sends a node method making a session (%v) without asking the manager first: call agentStartParams "+
				"(agents.start_params), or forks or carry (agents.forks, which notes the owner's start under way)", name, nodeStartMethods)
		}
	}
	for _, table := range tables {
		sender, ok := hubSessionTables[table]
		if !ok {
			t.Errorf("hub's %s names a node method making a session: add it to hubSessionTables with the function sending its methods", table)
		} else if !funcs[sender].callsAny(hubSessionGuards) {
			t.Errorf("hub.%s sends %s's methods, among them one making a session, without asking the manager first", sender, table)
		}
	}
	for table := range hubSessionTables {
		if !slices.Contains(tables, table) {
			t.Errorf("hubSessionTables lists %s, which names no node method making a session any more: take it off", table)
		}
	}
}

// hubSessionSends are the functions of the hub package in dir that name a node method making a session as one they
// send (a string or a constant of nodeStartMethods' value, outside a comparison or a case), and the package-level
// tables naming one.
func hubSessionSends(t *testing.T, dir string) (sends, tables []string) {
	t.Helper()
	consts := wireConstantsOnce(t)
	makes := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.BasicLit:
			return slices.Contains(nodeStartMethods, x.Value)
		case *ast.SelectorExpr:
			return slices.Contains(nodeStartMethods, consts[x.Sel.Name])
		}
		return false
	}
	for _, path := range nonTestGoFiles(t, dir) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				found := false
				if d.Body != nil {
					ast.PreorderStack(d.Body, nil, func(n ast.Node, parents []ast.Node) bool {
						e, ok := n.(ast.Expr)
						if !ok || !makes(e) {
							return true
						}
						_, inCase := parents[len(parents)-1].(*ast.CaseClause)
						cmp, inCmp := parents[len(parents)-1].(*ast.BinaryExpr)
						found = found || !inCase && (!inCmp || cmp.Op != token.EQL && cmp.Op != token.NEQ)
						return true
					})
				}
				if found && !slices.Contains(sends, d.Name.Name) {
					sends = append(sends, d.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok && d.Tok == token.VAR {
						ast.Inspect(v, func(n ast.Node) bool {
							if e, ok := n.(ast.Expr); ok && makes(e) && !slices.Contains(tables, v.Names[0].Name) {
								tables = append(tables, v.Names[0].Name)
							}
							return true
						})
					}
				}
			}
		}
	}
	slices.Sort(sends)
	return sends, tables
}

// wireConstantsOnce is wireConstants, read once.
var wireConstantsOnce = func() func(*testing.T) map[string]string {
	var once sync.Once
	var consts map[string]string
	return func(t *testing.T) map[string]string {
		once.Do(func() { consts = wireConstants(t) })
		return consts
	}
}()

// wireConstants are the string constants of the packages naming the node's methods, by name, as quoted literals.
func wireConstants(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, pkg := range []string{"nodeproto", "devicewire", "proto", "assistantwire"} {
		for _, path := range nonTestGoFiles(t, filepath.Join("..", pkg)) {
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range file.Decls {
				if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
					for _, spec := range g.Specs {
						v := spec.(*ast.ValueSpec)
						for i, name := range v.Names {
							if i < len(v.Values) {
								if lit, ok := v.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
									out[name.Name] = lit.Value
								}
							}
						}
					}
				}
			}
		}
	}
	return out
}

// nonTestGoFiles are dir's Go files, tests left out.
func nonTestGoFiles(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(paths, func(p string) bool { return strings.HasSuffix(p, "_test.go") })
}

// nodeIDMints are the node's functions that make an id (newUUID, or a Codex thread its app-server starts:
// "thread/start"), each with what it names. A session's says which methods make it and how the manager knows of that
// start (the hub's guard, hubSessionGuards; the manager's own: KeepStart and Starting, larkxdm/visitor_starts.go). An id
// made anywhere else fails until it is listed; one listed that makes none any more fails too.
var nodeIDMints = map[string]string{
	// A session's id.
	"Node.startOnce": "a terminal agent's session started under the node's id when none is given: session.start and session.start.work " +
		"(the hub asks agents.start_params; the manager's own: KeepStart), panes.agent (the hub: carry), a side chat's start (session.fork: " +
		"carry); start.continue starts again under the id its failed start listed",
	"Node.startAsyncIn":   "a background start's session when none is given: session.start with async (agents.start_params; KeepStart)",
	"Node.runtimeStartOn": "a runtime's new session when none is given: session.start on a runtime (agents.start_params; KeepStart; a visitor's start runs on none)",
	"Node.prepareCodexEffort": "a Codex thread the node starts for a new Codex Agent: session.start (agents.start_params; KeepStart), panes.agent and " +
		"session.clear (carry), and an engine switch to Codex (startEngine's)",
	"seedCodexAppWithSettings": "a thread Codex's app starts for a new Agent in it: session.start with its launcher (agents.start_params; a visitor's start runs on none)",
	"desktopStartDeps.NewID":   "a session Claude's desktop app starts: session.start with its launcher (agents.start_params; a visitor's start runs on none)",
	"orcaLocal.NewID":          "a session the Orca engine starts: session.start in it (agents.start_params; KeepStart; a visitor's start runs in no runtime engine)",
	"orcaBridgeLocal.StartID":  "an Orca chat's session for a start that names no usable id: session.start in that engine (agents.start_params; KeepStart)",
	"Node.forkWith": "a branch or side chat of a Claude Code session: session.fork (the hub: carry, which asks agents.forks and reports the " +
		"start's end), assistant.aside when the manager gave no id (the manager's own: KeepStart)",
	"Node.forkRuntime":           "a branch of a runtime's Claude conversation: session.fork (carry)",
	"Node.restartClearedSession": "a cleared session's fresh Claude Code session: session.clear (the hub: carry)",
	"Node.startEngine": "the other engine's session a switch to it starts: the message carrying out a switch that waits (session.send " +
		"with apply_switch: the hub's carrying, an owner's start under way until it is refused or for ownerStartingFor; the manager's " +
		"agent_switch sends switch_now, which the node refuses for the other engine). The session it makes names the one it came from " +
		"(EngineHistory, which VisitorOf walks), the pick is asked of first (session.modes: forks), and a switch listed as waiting, under " +
		"way or looked for late (watchLateCodex) on that computer, before a visitor's start or at its answer, is a start under way (Carries)",
	"Node.assistantSend": "a new assistant conversation's session when the manager gave no id: assistant.send of a new conversation " +
		"(KeepStart), which assistant.channel_start and assistant.segment.prepare run (a segment: Starting)",
	"codexConn.start":         "an assistant conversation's Codex thread: assistant.send of a new conversation (KeepStart), a segment's (Starting)",
	"Node.spawnAssistantWith": "an assistant conversation's process when none is given: assistant.send (KeepStart), a warm spare (assistant.warm), listed only once an assistant.send takes it, which answers under its id (KeepStart)",
	// Another id, no session's.
	"Node.ccPluginInterrupt":       "a message to Claude Code's channel plugin",
	"Node.ccPluginSend":            "a message to Claude Code's channel plugin",
	"Node.ccPluginSetSettings":     "a message to Claude Code's channel plugin",
	"Node.compactRecoveryStart":    "a compaction's recovery mark",
	"Node.contextCompacted":        "a compaction's recovery mark",
	"Node.ensureCodexRemote":       "a remote Codex connection's generation",
	"Node.prepareClaudeTakeover":   "a takeover's token (the takeover resumes the session's own id)",
	"Node.runtimeAsk":              "a runtime's question's key",
	"Node.saveImages":              "an image file's name",
	"Node.sendCodexDesktop":        "a message's client id",
	"Node.sourceClaudeSettingsFor": "a settings file's name",
	"RuntimeHost.runOrcaBridge":    "an Orca bridge connection's instance",
	"assistantProc.writeInput":     "a written message's id",
	"channelStartBook.call":        "a channel start's lease",
	"codexConn.queueInput":         "a queued message's client id",
	"codexDesktop.request":         "a request's id",
	"mcpOpID":                      "an MCP call's operation id",
	"scriptInteractionID":          "an interaction's id",
	"standby.keep":                 "a spooled hook entry's id",
	"var processIdentity":          "this node process's instance",
	"var updateInventoryInstance":  "this node process's update inventory instance",
}

// TestEveryIDTheNodeMakesIsListed: see nodeIDMints.
func TestEveryIDTheNodeMakesIsListed(t *testing.T) {
	found := nodeIDMakers(t, filepath.Join("..", "node"))
	for _, name := range found {
		if nodeIDMints[name] == "" {
			t.Errorf("node's %s makes an id (newUUID, or a Codex thread): list it in nodeIDMints with what it names; a session's "+
				"with the methods making it and how its start is guarded (the hub asks agents.start_params or agents.forks first; "+
				"the manager's own starts go through KeepStart or Starting)", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(nodeIDMints)) {
		if !slices.Contains(found, name) {
			t.Errorf("nodeIDMints lists %s, which makes no id any more: take it off", name)
		}
	}
}

// nodeIDMakers are the functions (a method as Type.name; a package-level variable as var name) of the package in dir that
// call newUUID or name "thread/start".
func nodeIDMakers(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	mints := func(n ast.Node) (found bool) {
		ast.Inspect(n, func(x ast.Node) bool {
			switch c := x.(type) {
			case *ast.CallExpr:
				id, ok := c.Fun.(*ast.Ident)
				found = found || ok && id.Name == "newUUID"
			case *ast.BasicLit:
				s, _ := strconv.Unquote(c.Value)
				found = found || s == "thread/start"
			}
			return !found
		})
		return found
	}
	for _, path := range nonTestGoFiles(t, dir) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Body == nil || d.Name.Name == "newUUID" || !mints(d.Body) {
					continue
				}
				name := d.Name.Name
				if d.Recv != nil && len(d.Recv.List) == 1 {
					typ := d.Recv.List[0].Type
					if star, ok := typ.(*ast.StarExpr); ok {
						typ = star.X
					}
					if id, ok := typ.(*ast.Ident); ok {
						name = id.Name + "." + name
					}
				}
				out = append(out, name)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok && d.Tok == token.VAR && mints(v) {
						out = append(out, "var "+v.Names[0].Name)
					}
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// An owner's start whose answer names no session (the message carrying out a switch to the other engine) is under way
// for ownerStartingFor (larkxdm/visitor_starts.go), longer than such a message's session may take to show: the hub's
// wait for it (switchSendWait, hub/clientop/send.go) or the node's checks and carry (switchProbeWait,
// engineSwitchBudget), whichever is longer, then the node's look for a late Codex thread (lateCodexWait), with two
// minutes for the list to catch up. A node lists the switch all that while, but an older one does not (#33523).
func TestAnOwnersSwitchIsUnderWayWhileItsSessionMayCome(t *testing.T) {
	longest := max(duration(t, "hub/clientop", "switchSendWait"), duration(t, "node", "switchProbeWait")+duration(t, "node", "engineSwitchBudget")) +
		duration(t, "node", "lateCodexWait")
	if under := duration(t, "assistant/larkxdm", "ownerStartingFor"); under < longest+2*time.Minute {
		t.Errorf("ownerStartingFor is %v, but a switch's session may show up to %v after its message is sent", under, longest)
	}
}

// duration is the time.Duration constant or variable name of the package in dir (under server/internal), as its
// declaration spells it: numbers, time's units and the package's others, added, subtracted and multiplied.
func duration(t *testing.T, dir, name string) time.Duration {
	t.Helper()
	decls := map[string]ast.Expr{}
	for _, path := range nonTestGoFiles(t, filepath.Join("..", dir)) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if g, ok := d.(*ast.GenDecl); ok && (g.Tok == token.CONST || g.Tok == token.VAR) {
				for _, spec := range g.Specs {
					v := spec.(*ast.ValueSpec)
					for i, n := range v.Names {
						if i < len(v.Values) {
							decls[n.Name] = v.Values[i]
						}
					}
				}
			}
		}
	}
	units := map[string]time.Duration{"Nanosecond": time.Nanosecond, "Microsecond": time.Microsecond, "Millisecond": time.Millisecond,
		"Second": time.Second, "Minute": time.Minute, "Hour": time.Hour}
	var eval func(ast.Expr) (time.Duration, bool)
	eval = func(e ast.Expr) (time.Duration, bool) {
		switch e := e.(type) {
		case *ast.BasicLit:
			n, err := strconv.ParseInt(e.Value, 0, 64)
			return time.Duration(n), e.Kind == token.INT && err == nil
		case *ast.ParenExpr:
			return eval(e.X)
		case *ast.SelectorExpr:
			unit, ok := units[e.Sel.Name]
			x, isIdent := e.X.(*ast.Ident)
			return unit, ok && isIdent && x.Name == "time"
		case *ast.Ident:
			if d, ok := decls[e.Name]; ok {
				return eval(d)
			}
		case *ast.BinaryExpr:
			x, okX := eval(e.X)
			y, okY := eval(e.Y)
			got, ok := map[token.Token]time.Duration{token.ADD: x + y, token.SUB: x - y, token.MUL: x * y}[e.Op]
			return got, ok && okX && okY
		}
		return 0, false
	}
	d, ok := eval(&ast.Ident{Name: name})
	if !ok {
		t.Fatalf("internal/%s declares no duration %s that reads plainly", dir, name)
	}
	return d
}
