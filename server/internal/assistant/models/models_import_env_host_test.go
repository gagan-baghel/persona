package models

import (
	"reflect"
	"strings"
	"testing"
)

// A proxy whose user and password Go's URL parser refuses (Node takes them), one without a scheme and one starting
// with // still carry a password: in every spelling the proxy is left empty and the variable named as a credential,
// and no part of the password reaches the preview. A plain proxy is imported.
func TestImportProxyCredentialsGoCannotParse(t *testing.T) {
	for i, c := range []struct{ value, password string }{
		{"http://user:Ab^9{x@proxy.example:8080", "Ab^9{x"},
		{"user:Sch3m3less-pw@proxy.example:8080", "Sch3m3less-pw"},
		{"//user:Rel4tive-pw@proxy.example:8080", "Rel4tive-pw"},
	} {
		spelling := ImportProxyEnv[i%len(ImportProxyEnv)]
		alias := ZshrcAlias{Alias: "pcc", Command: "claude", Env: map[string]string{"ANTHROPIC_BASE_URL": "https://gw.example.com",
			"ANTHROPIC_API_KEY": importKeyA, "ANTHROPIC_MODEL": "m", spelling: c.value}}
		g := NewImportGroup("m1", alias, "https://gw.example.com")
		if g.Proxy != "" || g.EnvSecret != "" || !reflect.DeepEqual(g.SkippedEnv, []SkippedEnv{{Name: spelling, Reason: "credential"}}) {
			t.Fatalf("%s=%s: proxy %q env %q skipped %+v", spelling, c.value, g.Proxy, g.EnvSecret, g.SkippedEnv)
		}
		_, mux := importTestHub(t, []ZshrcAlias{alias}, nil)
		r := importRequest(mux, "GET", "")
		if r.Code != 200 || strings.Contains(r.Body.String(), c.password) || !strings.Contains(r.Body.String(), `"name":"`+spelling+`","reason":"credential"`) {
			t.Fatalf("%s: %d %s", c.value, r.Code, r.Body.String())
		}
	}
	plain := ZshrcAlias{Alias: "pcc", Command: "claude", Env: map[string]string{"HTTPS_PROXY": "http://proxy.example:8080"}}
	if g := NewImportGroup("m1", plain, "https://gw.example.com"); g.Proxy != "http://proxy.example:8080" || g.SkippedEnv != nil {
		t.Fatalf("plain proxy: %q %+v", g.Proxy, g.SkippedEnv)
	}
}
