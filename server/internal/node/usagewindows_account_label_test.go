package node

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCodexUsageAccountLabel(t *testing.T) {
	token := func(payload string) string {
		return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
	}
	for _, tc := range []struct{ name, id, jwt, want string }{
		{"email", "account-a", token(`{"email":"a@example.com","name":"Account A"}`), "a@example.com"},
		{"name fallback", "account-a", token(`{"name":" Work\n Seat "}`), "Work Seat"},
		{"missing label", "account-a", token(`{}`), ""},
		{"wrong account", "account-b", token(`{"email":"a@example.com"}`), ""},
		{"missing identity", "", token(`{"email":"a@example.com"}`), ""},
		{"claim mismatch", "account-a", token(`{"email":"a@example.com","https://api.openai.com/auth":{"chatgpt_account_id":"account-b"}}`), ""},
		{"malformed token", "account-a", "not-a-jwt", ""},
		{"bad base64", "account-a", "header.!.signature", ""},
		{"malformed claims", "account-a", token("{"), ""},
		{"wrong claim type", "account-a", token(`{"email":42}`), ""},
		{"bounded label", "account-a", token(`{"name":"` + strings.Repeat("a", 200) + `"}`), strings.Repeat("a", 128)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			data, err := json.Marshal(map[string]any{"tokens": map[string]string{"account_id": "account-a", "id_token": tc.jwt, "access_token": "secret-access", "refresh_token": "secret-refresh"}, "OPENAI_API_KEY": "secret-key"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "auth.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if got := codexUsageAccountLabel(home, tc.id); got != tc.want {
				t.Fatalf("label = %q, want %q", got, tc.want)
			}
		})
	}
	home := t.TempDir()
	if got := codexUsageAccountLabel(home, "account-a"); got != "" {
		t.Fatal("missing auth must omit label")
	}
	for _, data := range []string{"{", strings.Repeat(" ", 64*1024+1)} {
		if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := codexUsageAccountLabel(home, "account-a"); got != "" {
			t.Fatal("invalid auth must omit label")
		}
	}
}

func TestCodexUsageLabelPersistsWithoutCredentials(t *testing.T) {
	useFakeCodexUsageApp(t)
	home := t.TempDir()
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"seat@example.com"}`))
	auth := `{"tokens":{"account_id":"account-a","id_token":"header.` + payload + `.signature","access_token":"secret-access","refresh_token":"secret-refresh"}}`
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(auth), 0600); err != nil {
		t.Fatal(err)
	}
	writeCodexUsageReply(t, home, `{"accountId":"account-a","rateLimits":{"planType":"prolite","primary":{"usedPercent":25,"windowDurationMins":300}}}`)
	cli, err := codexUsageCLI()
	if err != nil {
		t.Fatal(err)
	}
	a := readCodexAppUsage(t.Context(), cli, home)
	if a.Name != "Codex Prolite" || a.AccountLabel != "seat@example.com" || a.AccountKey != codexUsageKey("account-a") {
		t.Fatalf("unexpected account: %+v", a)
	}
	n, _ := testNode(t)
	n.dir = t.TempDir()
	if err := n.writeUsageWindowsFile(map[string]proto.UsageNodeAccount{"codex:source": a}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(n.usageWindowsPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-access", "secret-refresh", payload, "id_token"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("credential material was persisted")
		}
	}
	n.restoreUsageWindows(time.Now())
	if n.usageWin.accounts["codex:source"].AccountLabel != "seat@example.com" {
		t.Fatal("label lost on restore")
	}
}
