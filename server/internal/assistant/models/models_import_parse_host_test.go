package models

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

// Fake keys and hosts only: nothing here is a real gateway, key or header.
const (
	pasteKeyA = "sk-example-paste-a"
	pasteKeyB = "sk-example-paste-b"
)

func pasteRequest(s *Component, body string) *httptest.ResponseRecorder {
	return request(s, "POST", "/api/v1/launchers/import/parse", body)
}

func TestParsePasteRouteRefuses(t *testing.T) {
	s, _, _ := modelService(t)
	missing := pasteRequest(s, `{}`)
	for _, c := range []struct {
		body string
		code int
	}{
		{`{}`, 400},
		{`{"text": " \n\t "}`, 400},
		{`{"text": 5}`, 400},
		{`{"text": "` + strings.Repeat("x", 300<<10) + `"}`, 413},
	} {
		r := pasteRequest(s, c.body)
		// A refused text says what is missing, the same way each time, never what the decoder read.
		if r.Code != c.code || c.code == 400 && r.Body.String() != missing.Body.String() {
			t.Fatalf("%.40s: %d %s", c.body, r.Code, r.Body.String())
		}
	}
	if r := pasteRequest(s, `{"text": "hello"}`); r.Code != 200 || strings.TrimSpace(r.Body.String()) != `{"format":"","drafts":[],"notes":[{"code":"unrecognized"}]}` {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
}

// Matches: every stored provider on the draft's base URL (stored with a /v1 or not), the ones with its key first; a
// key that is a reference never matches. A shell alias's suggested name avoids every name Persona lists.
func TestParsePasteRouteMatchesAndNames(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	seal := func(key string) string {
		sealed, err := s.SealKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return sealed
	}
	ref := extension.SealedReference("op://vault/item/key")
	stored := []StoredLauncher{
		{KeySealed: seal(pasteKeyB), ManagedLauncher: proto.ManagedLauncher{Name: "other_key", BaseURL: "https://gw.example.com", Model: "x"}},
		{KeySealed: seal(ref), ManagedLauncher: proto.ManagedLauncher{Name: "by_ref", BaseURL: "https://gw.example.com", Model: "x"}},
		{KeySealed: seal(pasteKeyA), DisplayName: "Team gateway", ManagedLauncher: proto.ManagedLauncher{Name: "kimi", BaseURL: "https://gw.example.com/v1", Model: "x"}},
		{KeySealed: seal(pasteKeyA), ManagedLauncher: proto.ManagedLauncher{Name: "elsewhere", BaseURL: "https://other.example.com", Model: "x"}},
		{ManagedLauncher: proto.ManagedLauncher{Name: "keyless", BaseURL: "https://gw.example.com", Model: "x"}},
	}
	if err := s.PutSetting(ctx, LaunchersManagedKey, stored); err != nil {
		t.Fatal(err)
	}
	text := "alias kimi='ANTHROPIC_BASE_URL=https://gw.example.com ANTHROPIC_AUTH_TOKEN=" + pasteKeyA + " claude'\n" +
		"alias kimi_2='ANTHROPIC_BASE_URL=https://gw.example.com claude'\n"
	cindy := `{"name": "R", "auth": {"apiKey": "` + strings.ReplaceAll(ref, "\x00", `\u0000`) + `"},
		"endpoints": [{"protocol": "anthropic-messages", "baseUrl": "https://gw.example.com"}]}`
	for _, c := range []struct {
		text  string
		names []string
		want  [][]PasteMatch
	}{
		{text, []string{"kimi-2", "kimi_2"}, [][]PasteMatch{
			{{Name: "kimi", DisplayName: "Team gateway", SameKey: true}, {Name: "other_key"}, {Name: "by_ref"}, {Name: "keyless"}},
			{{Name: "other_key"}, {Name: "by_ref"}, {Name: "kimi", DisplayName: "Team gateway"}, {Name: "keyless"}},
		}},
		{cindy, []string{""}, [][]PasteMatch{{{Name: "other_key"}, {Name: "by_ref"}, {Name: "kimi", DisplayName: "Team gateway"}, {Name: "keyless"}}}},
	} {
		body, _ := json.Marshal(map[string]string{"text": c.text})
		r := pasteRequest(s, string(body))
		var out PasteResult
		if err := json.Unmarshal(r.Body.Bytes(), &out); r.Code != 200 || err != nil || len(out.Drafts) != len(c.want) {
			t.Fatalf("%d %s", r.Code, r.Body.String())
		}
		for i, d := range out.Drafts {
			if d.Provider.Name != c.names[i] || !reflect.DeepEqual(d.Matches, c.want[i]) {
				t.Fatalf("draft %d: %q %+v", i, d.Provider.Name, d.Matches)
			}
		}
		if strings.Contains(r.Body.String(), pasteKeyB) || strings.Contains(r.Body.String(), "op://") && !strings.Contains(c.text, "op://") {
			t.Fatalf("a stored key left the manager: %s", r.Body.String())
		}
	}
}

// The answer carries the pasted key and no other secret of the text: not a credential variable, header, a proxy's or
// address's password, or curl's -u.
func TestParsePasteRouteKeepsSecrets(t *testing.T) {
	s, _, _ := modelService(t)
	const secret = "pw-example-secret"
	for _, text := range []string{
		"alias s='ANTHROPIC_BASE_URL=https://gw.example.com ANTHROPIC_AUTH_TOKEN=" + pasteKeyA + " AWS_SECRET_ACCESS_KEY=" + secret +
			" HTTPS_PROXY=http://u:" + secret + "@proxy.example.com:1 ANTHROPIC_CUSTOM_HEADERS=\"X-Org-Token: " + secret + "\" claude'\n" +
			"alias t='ANTHROPIC_BASE_URL=https://u:" + secret + "@gw.example.com claude'\n",
		`{"env": {"ANTHROPIC_BASE_URL": "https://gw.example.com", "ANTHROPIC_API_KEY": "` + pasteKeyA + `", "MY_PASSWORD": "` + secret + `",
			"ANTHROPIC_CUSTOM_HEADERS": "Authorization: Bearer ` + secret + `"}}`,
		"curl https://gw.example.com/v1/messages -H 'x-api-key: " + pasteKeyA + "' -H 'X-Session-Cookie: " + secret + "' -u u:" + secret +
			" -x http://u:" + secret + "@proxy.example.com:1 -H 'Authorization: Bearer " + secret + "'",
		"curl https://u:" + secret + "@gw.example.com/v1/messages",
		`{"providers": [{"name": "A", "auth": {"apiKey": "` + pasteKeyA + `"}, "endpoints": [{"protocol": "anthropic-messages",
			"baseUrl": "https://gw.example.com", "headers": {"X-Auth-Token": "` + secret + `"}}]},
			{"name": "B", "endpoints": [{"protocol": "anthropic-messages", "baseUrl": "https://u:` + secret + `@gw.example.com"}]}]}`,
	} {
		body, _ := json.Marshal(map[string]string{"text": text})
		r := pasteRequest(s, string(body))
		if r.Code != 200 || strings.Contains(r.Body.String(), secret) {
			t.Fatalf("%d %s", r.Code, r.Body.String())
		}
		if strings.Contains(text, pasteKeyA) && !strings.Contains(r.Body.String(), pasteKeyA) {
			t.Fatalf("the pasted key is not in the answer: %s", r.Body.String())
		}
	}
}

// alias on the import reads only that alias of the machine: one it does not have previews nothing and imports nothing.
func TestLauncherImportOneAlias(t *testing.T) {
	s, mux := importTestHub(t, importAliases, nil)
	get := func(alias string) []ImportedProvider {
		t.Helper()
		r := httptest.NewRecorder()
		mux.ServeHTTP(r, httptest.NewRequest("GET", "/api/v1/launchers/import?machine=m1&alias="+alias, nil))
		var out struct {
			Providers []ImportedProvider `json:"providers"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &out); r.Code != 200 || err != nil || out.Providers == nil {
			t.Fatalf("%d %s", r.Code, r.Body.String())
		}
		return out.Providers
	}
	if got := get("gcc2"); len(got) != 1 || !reflect.DeepEqual(got[0].Aliases, []string{"gcc2"}) || got[0].Variants != nil {
		t.Fatalf("%+v", got)
	}
	if got := get("nope"); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if got := get(""); len(got) != 2 {
		t.Fatalf("without alias: %+v", got)
	}
	if r := importRequest(mux, "POST", `{"machine":"m1","alias":"kcc","providers":["gcc"]}`); r.Code != 400 {
		t.Fatalf("an alias not asked for imported: %d %s", r.Code, r.Body.String())
	}
	r := importRequest(mux, "POST", `{"machine":"m1","alias":"gcc2","providers":["gcc2"]}`)
	if r.Code != 200 || strings.TrimSpace(r.Body.String()) != `{"created":["gcc2"],"updated":[],"hidden":[],"kept":[]}` {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	if list := s.StoredLaunchers(context.Background()); len(list) != 1 || len(list[0].Models) != 1 || list[0].Models[0].ID != "glm-air" {
		t.Fatalf("%+v", list)
	}
}
