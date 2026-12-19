package larkgateport

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCredentialExposure(t *testing.T) {
	gates := []proto.CommandGate{
		{Command: "first", Secret: []string{"", "FIRST_TOKEN"}},
		{Command: "second", Secret: []string{"SECOND_TOKEN"}},
	}
	for _, test := range []struct {
		command, gate, secret string
		deny                  bool
	}{
		{"echo $SECOND_TOKEN; echo $FIRST_TOKEN", "first", "FIRST_TOKEN", true},
		{"echo ${SECOND_TOKEN}; cat /proc/self/environ", "second", "SECOND_TOKEN", true},
		{"cat /proc/123/environ", "", "", true},
		{"cat /proc/self/status", "", "", false},
		{"echo environ", "", "", false},
	} {
		gate, secret, denied := CredentialExposure(gates, test.command)
		if denied != test.deny || gate.Command != test.gate || secret != test.secret {
			t.Errorf("%q: got gate %q, secret %q, denied %t", test.command, gate.Command, secret, denied)
		}
	}
}

func TestDirectTargetsAndCurlFlags(t *testing.T) {
	gates := []proto.CommandGate{
		{Command: "one", BaseEnv: "BASE", Env: map[string]string{"BASE": "https://api.example.test:8443/v1"}},
		{Command: "two", PathPrefix: "/api/v2/"},
	}
	for text, want := range map[string]string{
		"curl https://api.example.test:8443/me": "one",
		"wget https://other.example/api/v2/me":  "two",
		"curl https://other.example/me":         "",
	} {
		if gate, found := DirectTarget(gates, text); found != (want != "") || gate.Command != want {
			t.Errorf("%q: got %q, %t; want %q", text, gate.Command, found, want)
		}
	}
	for _, flag := range []string{"-v", "--verbose", "--trace", "--trace-ascii", "--trace-time", "-K", "--config", "--libcurl", "-w", "--write-out", "-D", "--dump-header"} {
		if !DeniedCurlFlag(flag) {
			t.Errorf("%q must deny before argument binding", flag)
		}
	}
	for _, flag := range []string{"-G", "--url-query", "--data", "-H"} {
		if DeniedCurlFlag(flag) {
			t.Errorf("%q must proceed to argument binding", flag)
		}
	}
}

func TestReadOnlyProjectionPath(t *testing.T) {
	for want, paths := range map[bool][]string{
		true: {".", "~", "~/notes", "./docs/a.md", "/tmp/report.txt", "dir/.envoy"},
		false: {"", "~other/file", "$HOME/file", "a\x00b", "*", "?", "a[b]", "a{b}", "a/../b",
			".env", ".env.local", "prod.env", "~/.config/foo", "~/.lark-cli/config", "~/.aws", "~/.ssh/id_rsa", ".kube",
			".docker", ".gnupg", ".netrc", ".npmrc", ".pypirc", "hub.json", "id_ed25519", "SECRET.txt", "myCredentials",
			"token.txt", "a.PEM", "b.key", "/etc/shadow", "/etc/gshadow", "/proc/1/environ"},
	} {
		for _, path := range paths {
			if got := SafeReadOnlyPath(path); got != want {
				t.Errorf("%q: safe = %v, want %v", path, got, want)
			}
		}
	}
}
