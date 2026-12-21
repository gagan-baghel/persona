package archguard

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// One canonical declaration per capability. A schema supersedes its Go
// mirrors. Keep the dispatch-only RPCs visible even without a schema.
type publicContracts struct {
	decl    map[string]string
	clients map[string][]string // direct SDK methods for each RPC
}

func newPublicContracts() publicContracts {
	return publicContracts{decl: map[string]string{}, clients: map[string][]string{}}
}

func (c publicContracts) schema(file string, data []byte) error {
	var doc struct {
		Methods map[string]struct{ From string } `json:"x-methods"`
		Defs    map[string]struct {
			Properties map[string]json.RawMessage
			Enum       []string
		} `json:"$defs"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	for method, spec := range doc.Methods {
		c.decl["rpc:"+spec.From+"."+method] = file
	}
	for name, def := range doc.Defs {
		switch {
		case name == "Contributes", strings.HasSuffix(name, "Permissions"),
			path.Base(file) == "manifest.schema.json" && strings.HasSuffix(name, "Permission"),
			strings.HasSuffix(name, "Capability"), strings.HasSuffix(name, "Capabilities"):
			for field := range def.Properties {
				c.decl[name+"."+field] = file
			}
			for _, value := range def.Enum {
				c.decl[name+"."+value] = file
			}
		}
	}
	return nil
}

// Read the Go side too, so a new permission or point cannot bypass the
// check by shipping only in the host or generated wire types.
func (c publicContracts) fields(file string, typ *ast.TypeSpec) {
	body, ok := typ.Type.(*ast.StructType)
	name := typ.Name.Name
	if !ok || (name != "Program" && name != "Contributes" && !strings.HasSuffix(name, "Permissions")) {
		return
	}
	for _, field := range body.Fields.List {
		if name == "Program" {
			for _, id := range field.Names {
				if id.IsExported() {
					c.decl["sdk:ext.Program."+id.Name] = file
				}
			}
		} else if field.Tag != nil {
			tag, _ := strconv.Unquote(field.Tag.Value)
			key, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
			if key != "" && key != "-" {
				c.decl[name+"."+key] = file
			}
		}
	}
}

// Host-facing receivers, calls that take a Hub, and exported service interfaces
// count. Ordinary functions and data helpers in wire and history do not.
func (c publicContracts) sdk(file string, f *ast.File) {
	prefix := "sdk:" + f.Name.Name + "."
	for node := range ast.Preorder(f) {
		switch n := node.(type) {
		case *ast.FuncDecl:
			if !n.Name.IsExported() {
				continue
			}
			name := n.Name.Name
			if n.Recv != nil {
				recv := receiverType(n.Recv.List[0].Type)
				if !ast.IsExported(recv) {
					continue
				}
				name = recv + "." + name
				if recv == "Hub" || recv == "Secrets" || recv == "Init" || strings.HasSuffix(recv, "Client") ||
					strings.HasSuffix(recv, "Host") || strings.HasSuffix(recv, "Service") {
					c.decl[prefix+name] = file
				}
			}
			for _, p := range n.Type.Params.List {
				typ := receiverType(p.Type)
				if typ == "Hub" || typ == "HubHTTPClient" || typ == "ext.Hub" || typ == "context.Context" && n.Recv != nil {
					c.decl[prefix+name] = file
				}
			}
			// A program using a typed Hub method need not also call the raw RPC.
			if f.Name.Name == "ext" && c.decl[prefix+name] == file && n.Body != nil {
				for node := range ast.Preorder(n.Body) {
					if call, ok := node.(*ast.CallExpr); ok {
						if rpc := calledRPC(call); rpc != "" {
							c.clients[rpc] = append(c.clients[rpc], n.Name.Name)
						}
					}
				}
			}
		case *ast.TypeSpec:
			c.fields(file, n)
			if body, ok := n.Type.(*ast.InterfaceType); ok && n.Name.IsExported() && n.Name.Name != "Coded" {
				for _, field := range body.Methods.List {
					c.decl[prefix+n.Name.Name+"."+interfaceMember(field)] = file
				}
			}
		}
	}
}

func calledRPC(call *ast.CallExpr) string {
	pos := 1 // hub.Call(ctx, method, ...)
	if receiverType(call.Fun) == "callHub" {
		pos = 2 // callHub[T](ctx, hub, method, ...)
	} else if !strings.HasSuffix(callName(call), ".Call") {
		return ""
	}
	if len(call.Args) > pos {
		if lit, ok := call.Args[pos].(*ast.BasicLit); ok {
			method, _ := strconv.Unquote(lit.Value)
			return method
		}
	}
	return ""
}

// The program's Handle callback also serves methods absent from x-methods.
// Read the method switch and direct comparisons, including imported constants.
func hubRPCs(f *ast.File) []ast.Expr {
	var methods []ast.Expr
	for node := range ast.Preorder(f) {
		a, ok := node.(*ast.AssignStmt)
		if !ok || len(a.Lhs) != 1 || !strings.HasSuffix(exprName(a.Lhs[0]), ".Handle") {
			continue
		}
		for n := range ast.Preorder(a.Rhs[0]) {
			switch x := n.(type) {
			case *ast.SwitchStmt:
				if exprName(x.Tag) == "method" {
					for _, clause := range x.Body.List {
						methods = append(methods, clause.(*ast.CaseClause).List...)
					}
				}
			case *ast.BinaryExpr:
				if x.Op == token.EQL && exprName(x.X) == "method" {
					methods = append(methods, x.Y)
				} else if x.Op == token.EQL && exprName(x.Y) == "method" {
					methods = append(methods, x.X)
				}
			}
		}
	}
	return methods
}

func (c publicContracts) host(t *testing.T, tree *sourceTree, dir string) {
	t.Helper()
	pkg, err := tree.pkg(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range pkg.files {
		file := "server/" + serverPath(tree.fset.Position(f.Pos()).Filename)
		value := func(e ast.Expr) string {
			s, ok := tree.value(pkg, f, e)
			if !ok {
				t.Fatalf("%s: expected a literal or named string constant for %s", pos(tree.fset, e), exprName(e))
			}
			return s
		}
		if dir == "internal/extmgr" {
			for _, method := range hubRPCs(f) {
				c.decl["rpc:program."+value(method)] = file
			}
			continue
		}
		for _, entry := range literalEntries("Points")(f) {
			c.decl["Contributes."+value(entry.node.(ast.Expr))] = file
		}
		for n := range ast.Preorder(f) {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for _, lhs := range x.Lhs {
					if index, ok := lhs.(*ast.IndexExpr); ok && exprName(index.X) == "Points" {
						c.decl["Contributes."+value(index.Index)] = file
					}
				}
			case *ast.ValueSpec:
				// HubScopes includes extwire aliases and prefixed activity scopes.
				for i, id := range x.Names {
					if strings.HasPrefix(id.Name, "Scope") && i < len(x.Values) {
						if s, ok := tree.value(pkg, f, x.Values[i]); ok {
							pkg.consts[id.Name] = s
							if strings.HasSuffix(id.Name, "Prefix") {
								c.decl["scope:"+s] = file
							}
						}
					}
				}
			case *ast.TypeSpec:
				c.fields(file, x)
			}
		}
		for _, entry := range literalEntries("HubScopes")(f) {
			c.decl["scope:"+value(entry.node.(ast.Expr))] = file
		}
	}
}

func scanPublicContracts(t *testing.T, root fs.FS) publicContracts {
	t.Helper()
	tree := newSourceTree(nil)
	c := newPublicContracts()
	for _, file := range scanGoFiles(t, filepath.Join(serverDir, "../sdk/go")) {
		if file.test || under(file.pkg, "exttest") {
			continue
		}
		rel := path.Join("sdk/go", file.pkg, file.name)
		f, err := tree.parse("../" + rel)
		if err != nil {
			t.Fatal(err)
		}
		c.sdk(rel, f)
	}
	c.host(t, tree, "internal/extension")
	c.host(t, tree, "internal/extmgr")
	files, err := fs.Glob(root, "schema/extension/*.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		data, err := fs.ReadFile(root, file)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.schema(file, data); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	return c
}

type consumerManifest struct {
	ID          string
	Permissions map[string]any
	Node        struct{ Permissions map[string]any }
	Contributes map[string][]map[string]any
}

func (m consumerManifest) declares(id string) bool {
	kind, key, _ := strings.Cut(id, ".")
	if scope, ok := strings.CutPrefix(id, "scope:"); ok {
		grants, _ := m.Permissions["hub"].([]any)
		return slices.Contains(grants, any(scope))
	}
	switch kind {
	case "Contributes":
		return len(m.Contributes[key]) > 0 && len(m.Contributes[key][0]) > 0
	case "Permissions", "NodePermissions", "StoragePermission", "SecretsPermission", "BrowserPermission":
		perms := m.Permissions
		if kind == "NodePermissions" {
			perms = m.Node.Permissions
		} else if kind != "Permissions" {
			group := strings.ToLower(strings.TrimSuffix(kind, "Permission"))
			perms, _ = perms[group].(map[string]any)
		}
		v := perms[key]
		return v != nil && v != false
	}
	point := map[string]string{
		"ConnectorCapability": "connectors", "MessagingCapability": "messaging", "RepositoryCapability": "repository_providers",
		"ChannelCapabilities": "channel", "CodeIntelCapability": "code_intelligence",
	}[kind]
	for _, item := range m.Contributes[point] {
		switch caps := item["capabilities"].(type) {
		case []any:
			if slices.Contains(caps, any(key)) {
				return true
			}
		case map[string]any:
			if v := caps[key]; v != nil && v != false {
				return true
			}
		}
	}
	return false
}

// A domain is the owner in the root manifest, never a label supplied by the
// author. The same ID under extensions and modules is still one consumer.
func (c publicContracts) consumerDomain(root fs.FS, file, id string) string {
	if !fs.ValidPath(file) {
		return ""
	}
	dir, manifest := "server/extensions/", "manifest.json"
	if strings.HasPrefix(file, "server/internal/modules/") {
		dir, manifest = "server/internal/modules/", "module.json"
	}
	rest, ok := strings.CutPrefix(file, dir)
	owner, _, _ := strings.Cut(rest, "/")
	if !ok || owner == "" {
		return ""
	}
	for _, part := range strings.Split(strings.ToLower(rest), "/") {
		if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") || strings.HasPrefix(part, "example") || strings.HasSuffix(part, "_example.go") ||
			slices.Contains([]string{"test", "tests", "testdata", "vendor", "fixtures", "samples", owner + "test"}, part) {
			return ""
		}
	}
	name := dir + owner + "/" + manifest
	data, err := fs.ReadFile(root, name)
	var m consumerManifest
	if err != nil || json.Unmarshal(data, &m) != nil || m.ID != owner {
		return ""
	}
	if file == name && m.declares(id) {
		return owner
	}
	if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
		return ""
	}
	src, err := fs.ReadFile(root, file)
	if err != nil {
		return ""
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
	if err != nil || !c.productionCall(f, id) {
		return ""
	}
	return owner
}

// A single direct delegation cannot establish an independent production use.
func forwardsOnly(body *ast.BlockStmt) bool {
	if len(body.List) != 1 {
		return false
	}
	var expr ast.Expr
	switch stmt := body.List[0].(type) {
	case *ast.ReturnStmt:
		if len(stmt.Results) == 1 {
			expr = stmt.Results[0]
		}
	case *ast.ExprStmt:
		expr = stmt.X
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	for _, arg := range call.Args {
		switch arg.(type) {
		case *ast.Ident, *ast.BasicLit:
		default:
			return false
		}
	}
	return true
}

// Check actual calls or handler registrations, never comments or declarations.
// Whether the two uses really share semantics remains a review decision.
func (c publicContracts) productionCall(f *ast.File, id string) bool {
	target, sdk := strings.CutPrefix(id, "sdk:")
	pkg, _, _ := strings.Cut(target, ".")
	method := target[strings.LastIndex(target, ".")+1:]
	rpc, program := strings.CutPrefix(id, "rpc:program.")
	callback, hub := strings.CutPrefix(id, "rpc:hub.")
	if program || hub {
		pkg = "ext"
	}
	if pkg == "HubCapability" || pkg == "UIStreamCapability" {
		pkg = "wire"
	}
	imported := slices.ContainsFunc(f.Imports, func(i *ast.ImportSpec) bool {
		p, _ := strconv.Unquote(i.Path.Value)
		return p == repoPath+"sdk/go/"+pkg
	})
	if !imported {
		return false
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || forwardsOnly(fn.Body) {
			continue
		}
		for n := range ast.Preorder(fn.Body) {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if pkg == "wire" && !sdk {
					if strings.HasPrefix(id, "HubCapability.") && strings.EqualFold(x.Sel.Name, "HubCapability"+strings.ReplaceAll(method, "_", "")) {
						return true
					}
					if strings.HasPrefix(id, "UIStreamCapability.") && strings.EqualFold(x.Sel.Name, method) {
						return true
					}
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if sdk && sel.Sel.Name == method {
					return true
				}
				if program && (calledRPC(x) == rpc || slices.Contains(c.clients[rpc], sel.Sel.Name)) {
					return true
				}
			case *ast.CompositeLit:
				typ := exprName(x.Type)
				for _, elem := range x.Elts {
					kv, ok := elem.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if strings.HasSuffix(typ, ".Program") && id == "sdk:ext.Program."+exprName(kv.Key) {
						return true
					}
					if hub && strings.HasSuffix(typ, ".Methods") {
						_, key, _ := strings.Cut(callback, ".")
						if lit, ok := kv.Key.(*ast.BasicLit); ok && lit.Value == strconv.Quote(key) {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func twoDomainProblems(root fs.FS, current publicContracts, legacy, registered, businesses []string) []string {
	var rows, problems []string
	for id, file := range current.decl {
		rows = append(rows, file+" "+id)
	}
	slices.Sort(rows)
	for _, stale := range missing(legacy, rows) {
		problems = append(problems, "stale public_contract.txt entry: "+stale)
	}
	newRows := missing(rows, legacy)
	var listed []string
	for _, line := range registered {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			problems = append(problems, "expected declaration, capability and two consumers: "+line)
			continue
		}
		row := fields[0] + " " + fields[1]
		listed = append(listed, row)
		a, b := current.consumerDomain(root, fields[2], fields[1]), current.consumerDomain(root, fields[3], fields[1])
		if a == "" || b == "" || a == b {
			problems = append(problems, "expected production uses in two independent domains: "+line)
			continue
		}
		// Copying the same adapter into two packages is still one use.
		left, _ := fs.ReadFile(root, fields[2])
		right, _ := fs.ReadFile(root, fields[3])
		if bytes.Equal(left, right) {
			problems = append(problems, "duplicate evidence for two independent domains: "+line)
		}
	}
	for _, row := range missing(listed, newRows) {
		problems = append(problems, "stale or duplicate two_domain.txt entry: "+row)
	}
	for _, row := range missing(newRows, listed) {
		problems = append(problems, "missing two_domain.txt entry: "+row)
	}
	for _, row := range newRows {
		_, id, _ := strings.Cut(row, " ")
		if businessName(businesses, id) {
			problems = append(problems, "business-specific public contract: "+row)
		}
	}
	return problems
}

func TestPublicContractTwoDomains(t *testing.T) {
	root := os.DirFS(filepath.Join(serverDir, ".."))
	for _, problem := range twoDomainProblems(root, scanPublicContracts(t, root), frozenContracts(t, "public_contract.txt"),
		readList(t, "two_domain.txt"), businessIDs(t)) {
		t.Error(guardDiagnostic(t.Name(), problem, "Keep single-domain behavior in its extension. Register shared capabilities in testdata/two_domain.txt and delete stale entries"))
	}
}

func TestPublicContractHostDeclarations(t *testing.T) {
	tree := newSourceTree(map[string]string{
		"internal/extmgr/planted_windows.go": `package extmgr
const exampleCall = "shared.run"
func start() {
	server.Handle = func(method string) {
		switch method { case exampleCall: run() }
		if method == "shared.read" { read() }
	}
}`,
		"internal/extension/planted_windows.go": `package extension
var HubScopes = []string{"shared.access"}
func init() { Points["shared"] = Point{} }`,
	})
	c := newPublicContracts()
	c.host(t, tree, "internal/extmgr")
	c.host(t, tree, "internal/extension")
	for _, id := range []string{"rpc:program.shared.run", "rpc:program.shared.read", "scope:shared.access", "Contributes.shared"} {
		if !strings.HasSuffix(c.decl[id], "/planted_windows.go") {
			t.Errorf("missed host declaration %s", id)
		}
	}
}

func TestPublicContractPlanted(t *testing.T) {
	c := newPublicContracts()
	c.sdk("sdk/go/ext/extra_windows.go", parseGo(t, `package ext
func (*Hub) Read() { callHub[Result](ctx, hub, "shared.read", request) }
func (*HubHTTPClient) Open() {}
func Helper() {}
func (Value) Valid() bool { return true }`))
	c.sdk("sdk/go/wire/host.go", parseGo(t, "package wire; type Host interface { Fetch() }"))
	c.sdk("sdk/go/history/service.go", parseGo(t, "package history; type Service interface { Page() }"))
	if err := c.schema("schema/extension/extra.schema.json", []byte(`{
		"x-methods":{"shared.read":{"from":"program"}},
		"$defs":{"Permissions":{"properties":{"shared":{}}},
			"Contributes":{"properties":{"cards":{}}},"ConnectorCapability":{"enum":["share"]}}
	}`)); err != nil {
		t.Fatal(err)
	}
	want := []string{"sdk:ext.Hub.Read", "sdk:ext.HubHTTPClient.Open", "sdk:history.Service.Page", "sdk:wire.Host.Fetch",
		"rpc:program.shared.read", "Permissions.shared", "Contributes.cards", "ConnectorCapability.share"}
	if !slices.Contains(c.clients["shared.read"], "Read") {
		t.Fatal("missed the typed SDK call for shared.read")
	}
	problems := twoDomainProblems(nil, c, nil, nil, nil)
	if len(problems) != len(want) {
		t.Fatalf("unregistered contracts: %v", problems)
	}
	for _, id := range want {
		if !slices.Contains(problems, "missing two_domain.txt entry: "+c.decl[id]+" "+id) {
			t.Errorf("missed %s in %v", id, problems)
		}
	}
}

func TestTwoDomainEvidence(t *testing.T) {
	const (
		a      = "server/extensions/alpha/"
		b      = "server/extensions/beta/"
		header = `package work
import "github.com/nwverse/persona/sdk/go/ext"
`
		use  = header + `func run(h *ext.Hub) { value := h.Read(); save(value) }`
		file = "sdk/go/ext/read.go"
		id   = "sdk:ext.Hub.Read"
		row  = file + " " + id
	)
	root := fstest.MapFS{
		a + "manifest.json":                         {Data: []byte(`{"id":"alpha","contributes":{"cards":[{"id":"one"}]}}`)},
		b + "manifest.json":                         {Data: []byte(`{"id":"beta","contributes":{"cards":[{"id":"two"}]}}`)},
		a + "one/run.go":                            {Data: []byte(use)},
		a + "two/run.go":                            {Data: []byte(header + `func other(h *ext.Hub) { print(h.Read()) }`)},
		"server/internal/modules/alpha/module.json": {Data: []byte(`{"id":"alpha"}`)},
		"server/internal/modules/alpha/service.go":  {Data: []byte(use)},
		b + "run.go":                                {Data: []byte(header + `func run(h *ext.Hub) { print(h.Read()) }`)},
		b + "copy.go":                               {Data: []byte(use)},
		b + "run_test.go":                           {Data: []byte(use)},
		b + "examples/run.go":                       {Data: []byte(use)},
		b + "wrap.go":                               {Data: []byte(header + `func wrap(h *ext.Hub) int { return h.Read() }`)},
		b + "other.go":                              {Data: []byte(header + `func run(h *ext.Hub) { print("h.Read()") }`)},
	}
	current := newPublicContracts()
	current.decl[id] = file
	for _, other := range []string{
		a + "two/run.go", "server/internal/modules/alpha/service.go", b + "run_test.go", b + "examples/run.go",
		b + "copy.go", b + "wrap.go", b + "other.go", b + "missing.go", b + "../alpha/one/run.go",
	} {
		line := row + " " + a + "one/run.go " + other
		if got := twoDomainProblems(root, current, nil, []string{line}, nil); len(got) != 1 || !strings.Contains(got[0], "independent domains") {
			t.Errorf("accepted invalid evidence %s: %q", other, got)
		}
	}
	valid := []string{row + " " + a + "one/run.go " + b + "run.go"}
	if got := twoDomainProblems(root, current, nil, valid, nil); len(got) != 0 {
		t.Fatal(got)
	}
	if got := twoDomainProblems(root, current, nil, valid, []string{"read"}); len(got) != 1 || !strings.Contains(got[0], "business-specific") {
		t.Fatalf("accepted a dedicated business name: %q", got)
	}
	if got := twoDomainProblems(root, current, []string{row}, nil, nil); len(got) != 0 {
		t.Fatal(got)
	}
	for _, got := range [][]string{twoDomainProblems(root, publicContracts{}, []string{row}, nil, nil), twoDomainProblems(root, publicContracts{}, nil, valid, nil)} {
		if len(got) != 1 || !strings.Contains(got[0], "stale") {
			t.Fatalf("retired capability: %q", got)
		}
	}
	const schema = "schema/extension/manifest.schema.json"
	manifests := []string{schema + " Contributes.cards " + a + "manifest.json " + b + "manifest.json"}
	if got := twoDomainProblems(root, publicContracts{decl: map[string]string{"Contributes.cards": schema}}, nil, manifests, nil); len(got) != 0 {
		t.Fatal(got)
	}
}
