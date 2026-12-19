package extension

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// larkTokenItem is a lark_token_providers item named Example Tokens for kinds.
func larkTokenItem(id string, kinds ...string) map[string]any {
	return map[string]any{"id": id, "name": "Example Tokens", "kinds": kinds}
}

// larkTokenContrib makes items the manifest's only contributions.
func larkTokenContrib(items ...map[string]any) func(map[string]any) {
	return func(m map[string]any) { m["contributes"] = map[string]any{"lark_token_providers": items} }
}

// larkTokenManifest is the smallest manifest with these lark_token_providers items, for the hub's Parse and the SDK's
// schema alike.
func larkTokenManifest(t *testing.T, items ...map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"manifest_version": 1, "id": "example-tokens", "name": "Example Tokens", "version": "1.0.0",
		"engines": map[string]any{"extension_protocol": 1}, "runtime": map[string]any{"command": "bin/example-tokens"},
		"contributes": map[string]any{"lark_token_providers": items}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLarkTokenProvidersPoint(t *testing.T) {
	p := Points["lark_token_providers"]
	if p.Name != "lark_token_providers" || p.Namespace != "lark_tokens" || p.Version != 1 || !p.NeedsRPC || p.NeedsHTTP {
		t.Fatalf("point %+v", p)
	}
	m, err := Parse(with(t, larkTokenContrib(larkTokenItem("tokens", "lark", "feishu"), larkTokenItem("intl", "lark"))))
	if err != nil {
		t.Fatal(err)
	}
	got := m.LarkTokenProviders()
	if len(got) != 2 || got[0].ID != "tokens" || got[0].Name != "Example Tokens" ||
		!slices.Equal(got[0].Kinds, []wire.LarkTokenKind{wire.LarkTokenKindLark, wire.LarkTokenKindFeishu}) {
		t.Fatalf("%+v", got)
	}
	if kinds := m.LarkTokenKinds(); !slices.Equal(kinds, []string{"feishu", "lark"}) {
		t.Fatal(kinds)
	}
	if items := m.Items("lark_token_providers"); !slices.Equal(items, []string{"tokens", "intl"}) {
		t.Fatal(items)
	}
	if got := (&Manifest{}).LarkTokenKinds(); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := Parse(with(t, func(m map[string]any) {
		delete(m, "runtime")
		delete(m, "activation_events")
		larkTokenContrib(larkTokenItem("tokens", "feishu"))(m)
	})); err == nil || !strings.Contains(err.Error(), "contributes.lark_token_providers needs a runtime that speaks the protocol") {
		t.Errorf("a provider without a program: %v", err)
	}
}

// What an item may be: the hub's Parse and the SDK's schema agree.
func TestLarkTokenProvidersRefusals(t *testing.T) {
	edit := func(change func(it map[string]any)) []map[string]any {
		it := larkTokenItem("tokens", "feishu")
		change(it)
		return []map[string]any{it}
	}
	for _, c := range []struct {
		name   string
		items  []map[string]any
		ok     bool
		goOnly bool // a rule the schema cannot say
	}{
		{"feishu", edit(func(map[string]any) {}), true, false},
		{"both kinds", edit(func(it map[string]any) { it["kinds"] = []string{"feishu", "lark"} }), true, false},
		{"two items with one kind each", []map[string]any{larkTokenItem("cn", "feishu"), larkTokenItem("intl", "lark")}, true, false},
		{"two items with the same kind", []map[string]any{larkTokenItem("a", "feishu"), larkTokenItem("b", "feishu")}, true, false},
		{"a name of 80 characters", edit(func(it map[string]any) { it["name"] = strings.Repeat("代", 80) }), true, false},

		{"no kinds", edit(func(it map[string]any) { it["kinds"] = []string{} }), false, false},
		{"no kinds field", edit(func(it map[string]any) { delete(it, "kinds") }), false, false},
		{"an unknown kind", edit(func(it map[string]any) { it["kinds"] = []string{"slack"} }), false, false},
		{"a kind twice", edit(func(it map[string]any) { it["kinds"] = []string{"lark", "lark"} }), false, false},
		{"three kinds", edit(func(it map[string]any) { it["kinds"] = []string{"feishu", "lark", "feishu"} }), false, false},
		{"an unknown field", edit(func(it map[string]any) { it["hosts"] = []string{"example.com"} }), false, false},
		{"a bad id", edit(func(it map[string]any) { it["id"] = "Tokens!" }), false, false},
		{"no name", edit(func(it map[string]any) { delete(it, "name") }), false, false},
		{"a blank name", edit(func(it map[string]any) { it["name"] = "  " }), false, false},
		{"a name of 81 characters", edit(func(it map[string]any) { it["name"] = strings.Repeat("a", 81) }), false, false},
		{"a control character in the name", edit(func(it map[string]any) { it["name"] = "Example\nTokens" }), false, false},
		{"an id twice", []map[string]any{larkTokenItem("a", "feishu"), larkTokenItem("a", "lark")}, false, true},
	} {
		raw := larkTokenManifest(t, c.items...)
		_, hubErr := Parse(raw)
		schemaErr := wire.ValidateJSON("Manifest", raw)
		if (hubErr == nil) != c.ok {
			t.Errorf("%s: hub: want valid=%v, got %v", c.name, c.ok, hubErr)
		}
		if want := c.ok || c.goOnly; (schemaErr == nil) != want {
			t.Errorf("%s: schema: want valid=%v, got %v", c.name, want, schemaErr)
		}
	}
}

// Supplying an app's tokens is agreed to like a permission: the install page says plainly that the extension gets the
// authorization codes and refresh tokens, an upgrade that adds a kind says the new one and asks again, and only the
// kinds are in the digest.
func TestLarkTokenProvidersConsent(t *testing.T) {
	parse := func(items ...map[string]any) *Manifest {
		t.Helper()
		m, err := Parse(with(t, larkTokenContrib(items...)))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	plain := mustParse(t)([]byte(exampleManifest))
	feishu := parse(larkTokenItem("tokens", "feishu"))
	both := parse(larkTokenItem("tokens", "feishu", "lark"))
	swapped := parse(larkTokenItem("tokens", "lark", "feishu"))
	split := parse(larkTokenItem("cn", "feishu"), larkTokenItem("intl", "lark"))
	renamed := parse(map[string]any{"id": "tokens", "name": "Other name", "kinds": []string{"feishu"}})
	installed := func(x *Manifest) *Extension {
		return &Extension{Record: Record{Granted: x.Permissions, GrantedDigest: Digest(x)}, Manifest: x, Full: x}
	}
	line := func(lines []PermissionLine) (PermissionLine, bool) {
		i := slices.IndexFunc(lines, func(l PermissionLine) bool { return l.Key == "lark_token_provider" })
		if i < 0 {
			return PermissionLine{}, false
		}
		return lines[i], true
	}

	// Extensions without the point digest as they did before it existed (the same pins as the repository providers').
	if got := Digest(plain); got != "1ca4a05424c3d32168eed93d358d826c0716defa1c2d45640e0faddb8dc7005b" {
		t.Errorf("an extension without a token provider changed its digest: %s", got)
	}
	if Digest(plain) == Digest(feishu) || Digest(feishu) == Digest(both) {
		t.Error("the kinds are agreed to: the digest changes with them")
	}
	if Digest(both) != Digest(swapped) || Digest(both) != Digest(split) || Digest(renamed) != Digest(feishu) {
		t.Error("the digest depends on the order of the kinds, how the items split them or the name")
	}

	if l, ok := line(Explain(both)); !ok || l.Title != i18n.T(i18n.Default, "extension-permissions.lark_token_provider_title") {
		t.Fatalf("explain: %+v", Explain(both))
	}
	l, _ := line(ExplainIn(i18n.En, both))
	for _, want := range []string{"Feishu", "Lark", "authorization codes", "refresh tokens"} {
		if !strings.Contains(l.Detail, want) {
			t.Errorf("the line says %q: %s", want, l.Detail)
		}
	}
	if _, ok := line(Explain(plain)); ok {
		t.Error("an extension without the point has no such line")
	}
	if l, ok := line(ExplainIn(i18n.ZhHans, feishu)); !ok || !strings.Contains(l.Detail, "飞书") || !strings.Contains(l.Detail, "刷新令牌") {
		t.Errorf("zh-Hans: %+v", l)
	}

	if l, ok := line(Added(plain, feishu)); !ok || l.Title != i18n.T(i18n.Default, "extension-permissions.lark_token_provider_more_title") {
		t.Errorf("added: %+v", Added(plain, feishu))
	}
	if l, ok := line(AddedIn(i18n.En, feishu, both)); !ok || !strings.Contains(l.Detail, "Lark") || strings.Contains(l.Detail, "Feishu") {
		t.Errorf("only the new kind: %+v", AddedIn(i18n.En, feishu, both))
	}
	for _, pair := range [][2]*Manifest{{both, feishu}, {both, swapped}, {feishu, renamed}} {
		if _, ok := line(Added(pair[0], pair[1])); ok {
			t.Errorf("narrowing or the same kinds adds nothing: %+v", Added(pair[0], pair[1]))
		}
		if MorePermissions(installed(pair[0]), pair[1]) {
			t.Error("narrowing or the same kinds needs no consent")
		}
	}
	if !MorePermissions(installed(plain), feishu) || !MorePermissions(installed(feishu), both) {
		t.Error("a new kind needs the user's consent again")
	}
}

func TestLarkTokenProvidersRegistry(t *testing.T) {
	ctx := t.Context()
	r, _, _ := newTestRegistry(t)
	install := func(id string, items ...map[string]any) {
		t.Helper()
		dir := t.TempDir()
		writePackage(t, dir, func(m map[string]any) {
			m["id"] = id
			larkTokenContrib(items...)(m)
		})
		pv, err := r.Preview(ctx, "dir:"+dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(ps []LarkTokenProvider) []string {
		out := make([]string, len(ps))
		for i, p := range ps {
			out[i] = p.ID()
		}
		return out
	}
	if got := r.LarkTokenProviders(""); len(got) != 0 {
		t.Fatal(got)
	}
	install("example-tokens", larkTokenItem("cn", "feishu"), larkTokenItem("intl", "lark"))
	// Another extension may supply the same cloud: the user picks one per app.
	install("acme-tokens", larkTokenItem("all", "feishu", "lark"))
	if got := ids(r.LarkTokenProviders("")); !slices.Equal(got, []string{"acme-tokens/all", "example-tokens/cn", "example-tokens/intl"}) {
		t.Fatal(got)
	}
	if got := ids(r.LarkTokenProviders("feishu")); !slices.Equal(got, []string{"acme-tokens/all", "example-tokens/cn"}) {
		t.Fatal(got)
	}
	if got := ids(r.LarkTokenProviders("lark")); !slices.Equal(got, []string{"acme-tokens/all", "example-tokens/intl"}) {
		t.Fatal(got)
	}
	p, ok := r.LarkTokenProviderFor("example-tokens/cn")
	if !ok || p.Extension() != "example-tokens" || p.Contribution() != "cn" || p.Name() != "Example Tokens" || !p.Supplies("feishu") || p.Supplies("lark") {
		t.Fatalf("%+v %v", p, ok)
	}
	for _, id := range []string{"example-tokens/other", "example-notes/cn", "example-tokens", "/cn", "example-tokens/", ""} {
		if got, ok := r.LarkTokenProviderFor(id); ok {
			t.Errorf("%q: %+v", id, got)
		}
	}

	// Off, it supplies nothing.
	if err := r.SetEnabled(ctx, "example-tokens", false, "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.LarkTokenProviderFor("example-tokens/cn"); ok {
		t.Error("a disabled extension still supplies tokens")
	}
	if got := ids(r.LarkTokenProviders("")); !slices.Equal(got, []string{"acme-tokens/all"}) {
		t.Fatal(got)
	}
	if err := r.SetEnabled(ctx, "example-tokens", true, "test"); err != nil {
		t.Fatal(err)
	}
	// With the contribution switched off too.
	if err := r.SetContribution(ctx, "example-tokens", "lark_token_providers", "cn", false, "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.LarkTokenProviderFor("example-tokens/cn"); ok {
		t.Error("a switched-off contribution still supplies tokens")
	}
	if _, ok := r.LarkTokenProviderFor("example-tokens/intl"); !ok {
		t.Error("the other contribution stays on")
	}
}
