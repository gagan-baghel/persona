package secrets

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The password card's own checks, summaries and endings, on the fake Host. The root's secret_run_test.go runs the
// card through a whole Service (the fleet rig: its node, the cards' queue and answers, the history and the logs).

// testRunCardWait is the password card's wait the tests hand secretRunDismissal, as the root's is by default.
const testRunCardWait = 10 * time.Minute

const secretRunEnvArgs = `{"machine":"Mac mini","purpose":"Authenticate the one-off LAN CLI",` +
	`"commands":["printf 'first\\n'","printf 'second\\n'"],"delivery":"env"}`

func secretRunEnvSummaryWarns(summary string, phrases []string) bool {
	if !strings.Contains(summary, "PERSONA_SECRET") {
		return false
	}
	lower := strings.ToLower(summary)
	for _, phrase := range phrases {
		if strings.Contains(lower, strings.ToLower(phrase)) {
			return true
		}
	}
	return false
}

// Dismissed before the deadline: the user closed the card; at it, or a moment before by another clock: it expired.
func TestSecretRunDismissal(t *testing.T) {
	expires := time.Now()
	for _, c := range []struct {
		at   time.Duration
		want string
	}{{-10 * time.Minute, secretDeclined}, {-3 * time.Second, secretDeclined}, {-time.Second, secretExpired}, {0, secretExpired}, {time.Minute, secretExpired}} {
		if got, _ := secretRunDismissal(proto.Resolution{Dismiss: true}, expires.Add(c.at), expires, testRunCardWait); got != c.want {
			t.Errorf("dismissed %v from the deadline: %s, want %s", c.at, got, c.want)
		}
	}
}

// A dismissal the manager says was a withdrawal is no "the user closed the password card"; nor is one it says expired,
// whenever it comes.
func TestSecretRunWithdrawnIsNotTheUsersClose(t *testing.T) {
	expires := time.Now().Add(10 * time.Minute)
	for _, reason := range []string{proto.DismissedWithdrawn, proto.DismissedCleared} {
		status, message := secretRunDismissal(proto.Resolution{Dismiss: true, Reason: reason}, time.Now(), expires, testRunCardWait)
		if status != secretExpired || strings.Contains(message, "The user closed") || !strings.Contains(message, "did NOT decline") {
			t.Errorf("%s: %s %q", reason, status, message)
		}
	}
	if status, _ := secretRunDismissal(proto.Resolution{Dismiss: true, Reason: proto.DismissedExpired}, time.Now(), expires, testRunCardWait); status != secretExpired {
		t.Errorf("expired early by another clock: %s", status)
	}
	if status, _ := secretRunDismissal(proto.Resolution{Dismiss: true}, time.Now(), expires, testRunCardWait); status != secretDeclined {
		t.Errorf("closed by the user: %s", status)
	}
}

// What is checked before any card: the arguments, the machine, and whether its node can run it at all.
func TestSecretRunChecksBeforeTheCard(t *testing.T) {
	for name, c := range map[string]struct {
		args     string
		checkErr error
		want     string
	}{
		"no -S":          {args: `{"machine":"mac","purpose":"p","commands":["sudo launchctl list"]}`, want: "sudo -S -k -p ''"},
		"no -S later":    {args: `{"machine":"mac","purpose":"p","commands":["true","cd /tmp && sudo -k rm x"]}`, want: "command 2 calls sudo without -S"},
		"six commands":   {args: `{"machine":"mac","purpose":"p","commands":["a","b","c","d","e","f"]}`, want: "1 to 5"},
		"no commands":    {args: `{"machine":"mac","purpose":"p","commands":[]}`, want: "1 to 5"},
		"two lines":      {args: `{"machine":"mac","purpose":"p","commands":["true\nrm -rf x"]}`, want: "character 5 is U+000A"},
		"escape":         {args: `{"machine":"mac","purpose":"p","commands":["echo \u001b[2Khidden"]}`, want: "command 1 cannot go on the card: character 6 is U+001B"},
		"bidi":           {args: `{"machine":"mac","purpose":"p","commands":["echo \u202eevil"]}`, want: "character 6 is U+202E"},
		"line separator": {args: `{"machine":"mac","purpose":"p","commands":["true \u2028# ; rm -rf x"]}`, want: "character 6 is U+2028"},
		"zero width":     {args: `{"machine":"mac","purpose":"p","commands":["brew\u200b services start x"]}`, want: "character 5 is U+200B"},
		"no-break space": {args: `{"machine":"mac","purpose":"p","commands":["true","ls\u00a0/tmp"]}`, want: "command 2 cannot go on the card: character 3 is U+00A0"},
		"cyrillic":       {args: `{"machine":"mac","purpose":"p","commands":["ec\u0430o hi"]}`, want: "character 3 is U+0430"},
		"purpose zw":     {args: `{"machine":"mac","purpose":"why\u200b","commands":["true"]}`, want: "purpose"},
		"two sudo":       {args: `{"machine":"mac","purpose":"p","commands":["sudo -S -k -p '' a && sudo -S -k -p '' b"]}`, want: "calls sudo 2 times"},
		"sudo in a pipe": {args: `{"machine":"mac","purpose":"p","commands":["echo x | sudo -S -k -p '' tee /etc/x"]}`, want: "after a pipe"},
		"no machine":     {args: `{"purpose":"p","commands":["true"]}`, want: "machine must name"},
		"timeout wraps":  {args: `{"machine":"mac","purpose":"p","commands":["true"],"timeout_seconds":18446744074}`, want: "1 to 1800"},
		"too long":       {args: `{"machine":"mac","purpose":"p","commands":["` + strings.Repeat("x", 1001) + `"]}`, want: "longer than 1000"},
		"no purpose":     {args: `{"machine":"mac","commands":["true"]}`, want: "purpose"},
		"purpose lines":  {args: `{"machine":"mac","purpose":"why\n$ true","commands":["true"]}`, want: "purpose"},
		"timeout":        {args: `{"machine":"mac","purpose":"p","commands":["true"],"timeout_seconds":1801}`, want: "1 to 1800"},
		"delivery":       {args: `{"machine":"mac","purpose":"p","commands":["true"],"delivery":"askpass"}`, want: "only stdin"},
		"machine":        {args: `{"machine":"nowhere","purpose":"p","commands":["true"]}`, want: "unknown machine"},
		"node":           {args: `{"machine":"mac","purpose":"p","commands":["true"]}`, checkErr: errors.New("unknown method secret.run"), want: "unknown method secret.run"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newFakeHost(t)
			h.checkErr = c.checkErr
			text, err := h.secrets(&Approvals{}).Run(t.Context(), "server", "s1", json.RawMessage(c.args))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("result %q, error %v; want an error with %q", text, err, c.want)
			}
			if cards, _, runs := h.seen(); len(cards) != 0 || len(runs) != 0 {
				t.Fatalf("%d cards went up and %d runs reached the node", len(cards), len(runs))
			}
		})
	}
}

// Watch and older clients use Summary rather than knowing the new delivery mode. Each server language must explicitly
// warn that every listed command receives PERSONA_SECRET.
func TestSecretRunEnvSummaryWarnsInEveryServerLanguage(t *testing.T) {
	for _, tc := range []struct {
		lang    string
		phrases []string
	}{
		{lang: "en", phrases: []string{"every command", "each command", "all commands"}},
		{lang: "zh-Hans", phrases: []string{"每个命令", "每条命令", "每一条命令", "所有命令"}},
		{lang: "ja", phrases: []string{"すべてのコマンド", "全てのコマンド", "各コマンド"}},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			h := newFakeHost(t)
			h.SetHello(assistantwire.Hello{Locale: tc.lang})
			out, text := h.run(t, secretRunEnvArgs)
			cards, _, runs := h.seen()
			if len(cards) != 1 {
				t.Fatalf("%d cards, want the env password card", len(cards))
			}
			if !secretRunEnvSummaryWarns(cards[0].Summary, tc.phrases) {
				t.Errorf("%s env summary %q does not warn that every listed command receives PERSONA_SECRET", tc.lang, cards[0].Summary)
			}
			if out.Status != secretDeclined || len(runs) != 0 {
				t.Fatalf("decline after reading the summary = %s, %d runs", text, len(runs))
			}
		})
	}
}

// The original summary has no env warning: omitted or explicit stdin never implies that commands receive the variable.
func TestSecretRunStdinSummaryHasNoEnvWarning(t *testing.T) {
	for _, args := range []string{
		secretArgs,
		`{"machine":"Mac mini","purpose":"Install the launch daemon for the backup job","commands":["sudo -S -k -p '' true"],"delivery":"stdin"}`,
	} {
		h := newFakeHost(t)
		out, text := h.run(t, args)
		cards, _, _ := h.seen()
		if len(cards) != 1 {
			t.Fatalf("%d cards, want the password card", len(cards))
		}
		if strings.Contains(cards[0].Summary, "PERSONA_SECRET") {
			t.Errorf("stdin summary %q unexpectedly warns about PERSONA_SECRET", cards[0].Summary)
		}
		if out.Status != secretDeclined {
			t.Fatalf("stdin decline = %s", text)
		}
	}
}
