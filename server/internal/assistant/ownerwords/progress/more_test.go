package progress_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// A run that never calls done ends once it stayed quiet for half an hour: its card's last drawing, its conversation
// archived, its lease released, so the next run can start; what it did not write is read again then.
func TestAQuietRunEnds(t *testing.T) {
	w := newWorld(t)
	w.task("todo_login", "Fix the login page", []string{"agent-1"}, "fix the redirect")
	w.sessions("agent-1")
	w.run(2 * time.Hour)
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	s := w.started()
	progress.Quiet(w.p, 10*time.Minute)
	if len(w.host.Archived()) != 0 {
		t.Fatal("a run quiet for ten minutes ended")
	}
	progress.Quiet(w.p, 31*time.Minute)
	if got := w.host.Archived(); len(got) != 1 || got[0] != s.Conversation {
		t.Fatalf("archived %v", got)
	}
	if _, err := w.p.Read(t.Context(), call(s), modapi.OwnerWordsProgressRead{Task: "todo_login"}); !errors.Is(err, modapi.ErrOwnerWordsProgressNotRun) {
		t.Errorf("a read after the run lapsed: %v", err)
	}
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.waitFor("the next run", func() bool { return len(w.host.Conversations()) == 2 })
	if d := brief(t, w.started().Text); len(d.Tasks) != 1 {
		t.Errorf("the next run did not read the unwritten task again: %v", taskIDs(d))
	}
}

// One run at a time: with another holder's lease, a run asked for does nothing.
func TestARunNeedsTheLease(t *testing.T) {
	w := newWorld(t)
	w.task("todo_login", "Fix the login page", nil, "fix it")
	w.st.SetBusy(true)
	w.run(2 * time.Hour)
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	progress.Settle(w.p)
	if len(w.host.Conversations())+len(w.host.Cards()) != 0 {
		t.Fatal("a run went on without the lease")
	}
	w.st.SetBusy(false)
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.started()
}

// A conversation that cannot start ends the run at once, and the card says the summary stopped early.
func TestAFailedStartEndsTheRun(t *testing.T) {
	w := newWorld(t)
	w.task("todo_login", "Fix the login page", nil, "fix it")
	w.host.StartErr = errors.New("the assistant's computer is offline")
	w.run(2 * time.Hour)
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.waitFor("the card's last drawing", func() bool {
		return len(w.host.Cards()) == 1 && strings.Contains(firstText(w.card()), "stopped early")
	})
	if _, err := w.p.Start(t.Context(), nil); err != nil {
		t.Fatal(err) // the lease is free again: another run may start
	}
}

// When the owner was last present lasts across a restart (the state note), so coming back after one still counts.
func TestPresenceLastsAcrossARestart(t *testing.T) {
	w := newWorld(t)
	w.task("todo_login", "Fix the login page", nil, "fix it")
	w.run(2 * time.Hour)
	now := time.Now().UTC()
	w.p.Presence(now, modapi.OwnerPresenceOffline)
	w.cancel()
	again := progress.New(w.host, triage.New(w.host, w.host))
	w.p = again
	w.run(2 * time.Hour)
	again.Presence(now.Add(3*time.Hour), modapi.OwnerPresenceOnline)
	w.started()
}

// The brief and the reading prompt as the models read them, in each of the owner's languages: the instructions stay
// English and only the language the run writes in follows the owner's (UPDATE_GOLDEN=1 rewrites the goldens).
func TestPromptGoldens(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			w := newWorld(t)
			w.base.SetHello(assistantwire.Hello{Locale: string(lang)})
			w.task("todo_login", "Fix the login page", []string{"agent-1"}, "fix the redirect")
			w.sessions("agent-1")
			w.transcript("agent-1",
				proto.Item{ID: "todo_login-0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "fix the redirect"},
				proto.Item{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Fixed it."})
			var system string
			w.readingModel(`{"lines":[]}`)
			w.run(2 * time.Hour)
			if _, err := w.p.Start(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			s := w.started()
			if _, err := w.p.Read(t.Context(), call(s), modapi.OwnerWordsProgressRead{Task: "todo_login"}); err != nil {
				t.Fatal(err)
			}
			system = prompts.RenderJSONOnly(prompts.RenderOwnerWordsProgressRead(prompts.OwnerWordsProgressRead{Language: langName(lang)}))
			w.mu.Lock()
			in := w.shown[0]
			w.mu.Unlock()
			var user bytes.Buffer
			enc := json.NewEncoder(&user)
			enc.SetIndent("", "  ")
			enc.SetEscapeHTML(false)
			if err := enc.Encode(in); err != nil {
				t.Fatal(err)
			}
			got := "brief:\n" + stable(s.Text) + "\n\nreading, system:\n" + system + "\n\nreading, user (indented here; sent compact):\n" + stable(user.String())
			path := filepath.Join("testdata", "prompts", "owner_words_progress."+string(lang)+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s differs (UPDATE_GOLDEN=1 rewrites it):\n%s", path, got)
			}
		})
	}
}

// langName is the owner's language as the prompts name it.
func langName(l i18n.Lang) string {
	if l == i18n.ZhHans {
		return ""
	}
	return l.Name()
}

// stable is text with its times (RFC 3339, which a test cannot fix) replaced.
func stable(text string) string {
	out := []byte(text)
	for i := 0; i+20 <= len(out); i++ {
		if isStamp(out[i : i+20]) {
			copy(out[i:i+20], "2026-12-04T09:00:00Z")
		}
	}
	return string(out)
}

func isStamp(b []byte) bool {
	const shape = "dddd-dd-ddTdd:dd:ddZ"
	for i := range shape {
		switch shape[i] {
		case 'd':
			if b[i] < '0' || b[i] > '9' {
				return false
			}
		default:
			if b[i] != shape[i] {
				return false
			}
		}
	}
	return true
}
