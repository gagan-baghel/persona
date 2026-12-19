package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/source"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// ownerLinesFixture holds Claude Code transcripts in a temporary directory, a report over them on a clock the
// test moves, and what the manager took.
type ownerLinesFixture struct {
	t     *testing.T
	dir   string
	clock time.Time
	r     *ownerLineReport
	rows  []ownerRow
	taken [][]assistantwire.OwnerLine
	fail  error // the manager's answer while set
	// senders answers the report's sender lookups; nil: no matcher (the lines are not looked up).
	senders func(ctx context.Context, lines []proto.SenderQuery) proto.SendersResult
}

const (
	olSender   = "aaaaaaaa-0000-4000-8000-000000000001"
	olReceiver = "bbbbbbbb-0000-4000-8000-000000000002"
	olFork     = "cccccccc-0000-4000-8000-000000000003"
)

var olStart = time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)

func newOwnerLinesFixture(t *testing.T, sessions ...string) *ownerLinesFixture {
	t.Helper()
	f := &ownerLinesFixture{t: t, dir: t.TempDir(), clock: olStart}
	for _, s := range sessions {
		if err := os.WriteFile(f.path(s), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		f.rows = append(f.rows, ownerRow{session: s, path: f.path(s), runtime: "claude", cwd: "/code/" + s[:4], pane: "w1:p" + s[:1]})
	}
	f.r = f.report()
	return f
}

// report is a report over the fixture's file, as a node that starts again makes.
func (f *ownerLinesFixture) report() *ownerLineReport {
	r := newOwnerLineReport(filepath.Join(f.dir, ownerLinesFile), f.t.Logf)
	r.now = func() time.Time { return f.clock }
	return r
}

func (f *ownerLinesFixture) path(session string) string {
	return filepath.Join(f.dir, session+".jsonl")
}

// round runs one round at the clock, a second after the last.
func (f *ownerLinesFixture) round() {
	f.clock = f.clock.Add(time.Second)
	f.r.round(&ownerRound{rows: f.rows, send: func(_ context.Context, lines []assistantwire.OwnerLine) error {
		if f.fail != nil {
			return f.fail
		}
		f.taken = append(f.taken, lines)
		return nil
	}, senders: f.senders})
}

func (f *ownerLinesFixture) append(session string, lines ...string) {
	f.t.Helper()
	fh, err := os.OpenFile(f.path(session), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	defer fh.Close()
	for _, l := range lines {
		if _, err := fh.WriteString(l + "\n"); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *ownerLinesFixture) savedState() ownerLinesState {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, ownerLinesFile))
	if err != nil {
		f.t.Fatal(err)
	}
	var state ownerLinesState
	if err := json.Unmarshal(raw, &state); err != nil {
		f.t.Fatal(err)
	}
	return state
}

func (f *ownerLinesFixture) all() []assistantwire.OwnerLine {
	var out []assistantwire.OwnerLine
	for _, b := range f.taken {
		out = append(out, b...)
	}
	return out
}

func olUser(uuid string, at time.Time, text string) string {
	b, _ := json.Marshal(map[string]any{"type": "user", "uuid": uuid, "timestamp": at.Format(time.RFC3339Nano),
		"message": map[string]any{"role": "user", "content": text}})
	return string(b)
}

func olAssistant(at time.Time) string {
	stamp := at.Format(time.RFC3339Nano)
	return `{"type":"assistant","uuid":"reply-` + stamp + `","timestamp":"` + stamp +
		`","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}`
}

const olRelayed = "lane-a: the build is green again, merged as abc123, nothing to deploy"

func TestOwnerLinesReportsEachLineOnce(t *testing.T) {
	f := newOwnerLinesFixture(t, olSender, olReceiver)
	f.append(olReceiver, olUser("old", olStart.Add(-time.Hour), "written before the report started"))
	f.round() // the report starts: nothing before now is sent
	at := f.clock
	f.append(olReceiver,
		olUser("u1", at.Add(3*time.Second), olRelayed),
		olUser("u2", at.Add(4*time.Second), "please also update the docs for the new flag"))
	f.clock = at.Add(10 * time.Second)
	f.round()
	if len(f.taken) != 0 {
		t.Fatalf("lines went out in the round that read them: %+v", f.taken)
	}
	f.round()
	f.round()
	got := f.all()
	if len(got) != 2 {
		t.Fatalf("taken %d lines, want 2: %+v", len(got), got)
	}
	first, second := got[0], got[1]
	if first.Item != "u1#0" || first.SessionID != olReceiver || first.Text != olRelayed || !first.TypedTurn ||
		first.Runtime != "claude" || first.Cwd != "/code/bbbb" || !first.At.Equal(at.Add(3*time.Second)) || len(first.Marks) != 0 {
		t.Errorf("first line = %+v", first)
	}
	if second.Item != "u2#0" || second.Text != "please also update the docs for the new flag" {
		t.Errorf("second line = %+v", second)
	}
	st, err := os.Stat(filepath.Join(f.dir, ownerLinesFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("state file: %v, mode %v", err, st.Mode().Perm())
	}
}

func TestOwnerLinesKeepsLinesUntilTheManagerTakesThem(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	f.round()
	f.append(olReceiver, olUser("u1", f.clock.Add(time.Second), "first words while the manager is away"))
	f.fail = errors.New("manager away")
	f.round()
	f.round()
	f.round()
	if len(f.taken) != 0 {
		t.Fatal("a refused batch counts as taken")
	}
	// A new connection's Node, or the node started again: the queue is on disk.
	f.fail = nil
	f.r = f.report()
	f.append(olReceiver, olUser("u2", f.clock.Add(time.Second), "second words once it is back"))
	f.round()
	f.round()
	got := f.all()
	if len(got) != 2 || got[0].Item != "u1#0" || got[1].Item != "u2#0" {
		t.Fatalf("taken %+v, want u1 then u2 once each", got)
	}
	f.round()
	if len(f.all()) != 2 {
		t.Fatalf("lines sent again: %+v", f.all())
	}
}

func TestOwnerLinesReadsAgainWhatWasReadButNotQueued(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	f.round()
	at := f.clock
	f.append(olReceiver, olUser("u1", at.Add(2*time.Second), olRelayed))
	f.clock = at.Add(3 * time.Second)
	f.round() // read and held, then the node stops before the next round
	f.r = f.report()
	f.round()
	f.round()
	if got := f.all(); len(got) != 1 || got[0].Item != "u1#0" {
		t.Fatalf("taken %+v, want u1 once", got)
	}
	f.r = f.report() // and once queued and taken, a restart reads it no more
	f.round()
	f.round()
	if got := f.all(); len(got) != 1 {
		t.Fatalf("taken %+v after a second restart, want u1 once", got)
	}
	// An Agent's reply reaches the saved position when the next position save is due.
	f.append(olReceiver, olAssistant(f.clock.Add(time.Second)))
	f.round()
	f.clock = f.clock.Add(time.Minute)
	f.round()
	st := f.savedState()
	info, err := os.Stat(f.path(olReceiver))
	if err != nil {
		t.Fatal(err)
	}
	if m := st.Tails[f.path(olReceiver)]; m.Off != info.Size() || m.Lines != 2 {
		t.Fatalf("saved position %+v, want the end of the transcript (%d bytes, 2 lines)", m, info.Size())
	}
}

func TestOwnerLinesSavesPositionsAtMostOnceAMinute(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	path := f.path(olReceiver)
	line := olAssistant(f.clock.Add(time.Second))
	f.append(olReceiver, line)
	f.round()
	initial := f.savedState().Tails[path]
	wantOffset := int64(len(line) + 1)
	for range 59 {
		line = olAssistant(f.clock.Add(time.Second))
		f.append(olReceiver, line)
		f.round()
		wantOffset += int64(len(line) + 1)
		if got := f.savedState().Tails[path]; got != initial {
			t.Fatalf("saved position before a minute elapsed: %+v, want %+v", got, initial)
		}
	}
	f.append(olReceiver, olAssistant(f.clock.Add(time.Second)))
	f.round()
	if got := f.savedState().Tails[path]; got.Off != wantOffset || got.Lines != 60 {
		t.Fatalf("saved position after a minute: %+v, want %d bytes and 60 lines", got, wantOffset)
	}
}

func TestOwnerLinesSavesNewQueueEntryAndCopyKeyImmediately(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	f.fail = errors.New("manager away")
	f.round()
	path := f.path(olReceiver)
	initial := f.savedState().Tails[path]
	reply := olAssistant(f.clock.Add(time.Second))
	f.append(olReceiver, reply)
	f.round()
	at := f.clock.Add(time.Second)
	line := olUser("u1", at, olRelayed)
	key := ownerCopyKey(at, olRelayed)
	f.append(olReceiver, line)
	f.round()
	held := f.savedState()
	if len(held.Queue) != 0 || !held.Copies[key].IsZero() || held.Tails[path] != initial {
		t.Fatalf("saved state after reading: %+v, want the original position and no queued line or copy key", held)
	}
	f.round()
	saved := f.savedState()
	if len(saved.Queue) != 1 || saved.Queue[0].Line.Item != "u1#0" || saved.Queue[0].Line.Text != olRelayed {
		t.Fatalf("saved queue after enqueue: %+v, want u1", saved.Queue)
	}
	if got := saved.Copies[key]; !got.Equal(f.clock) {
		t.Errorf("saved copy key time = %v, want %v", got, f.clock)
	}
	if got := saved.Tails[path]; got.Off != int64(len(reply)+len(line)+2) || got.Lines != 2 {
		t.Errorf("saved position %+v, want the end of the transcript", got)
	}
}

func TestOwnerLinesSkipsQueuedCopiesWhenRestartReplaysPositions(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver, olFork)
	f.round()
	at := f.clock.Add(time.Second)
	f.append(olReceiver, olUser("u1", at, olRelayed))
	f.round()
	f.round()
	if got := f.all(); len(got) != 1 || got[0].Item != "u1#0" {
		t.Fatalf("taken %+v, want u1 once before restart", got)
	}
	path := f.path(olFork)
	saved := f.savedState().Tails[path]
	copyLine := olUser("u1copy", at, olRelayed)
	f.append(olFork, copyLine)
	f.round()
	f.round()
	if got := f.r.committed[path].Off; got != int64(len(copyLine)+1) {
		t.Fatalf("committed offset = %d, want the end of the fork transcript", got)
	}
	if got := f.savedState().Tails[path]; got != saved {
		t.Fatalf("saved position before restart: %+v, want the older position %+v", got, saved)
	}

	f.r = f.report()
	f.round()
	if got := f.r.held; len(got) != 1 || got[0].item.ID != "u1copy#0" {
		t.Fatalf("held after restart: %+v, want the fork copy read again", got)
	}
	f.round()
	if got := f.all(); len(got) != 1 || len(f.r.state.Queue) != 0 {
		t.Fatalf("taken %+v, queue %+v, want only the original line taken", got, f.r.state.Queue)
	}
}

func TestOwnerLinesSendsAForksCopyOnce(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver, olFork)
	f.round()
	at := f.clock.Add(time.Second)
	f.append(olReceiver, olUser("u1", at, "the words a fork copies"))
	f.append(olFork, olUser("u1copy", at.Add(300*time.Millisecond), "the words a fork copies"))
	f.round()
	f.round()
	if got := f.all(); len(got) != 1 {
		t.Fatalf("taken %+v, want one line for the original and its copy", got)
	}
}

func TestOwnerLinesMasksSecrets(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	f.round()
	secret := "sk-abcdefghijklmnopqrstuvwxyz012345"
	f.append(olReceiver, olUser("u1", f.clock.Add(time.Second), "set the key "+secret+" on the staging gateway please"))
	f.clock = f.clock.Add(2 * time.Second)
	f.round()
	f.round()
	got := f.all()
	if len(got) != 1 || strings.Contains(got[0].Text, secret) || !strings.Contains(got[0].Text, "[REDACTED]") {
		t.Fatalf("taken %+v, want the key masked", got)
	}
	raw, err := os.ReadFile(filepath.Join(f.dir, ownerLinesFile))
	if err != nil || strings.Contains(string(raw), secret) {
		t.Fatalf("the state file holds the key (%v)", err)
	}
}

func TestOwnerLinesQueueStaysBounded(t *testing.T) {
	defer func(most int) { ownerLinesQueueMost = most }(ownerLinesQueueMost)
	ownerLinesQueueMost = 3
	f := newOwnerLinesFixture(t, olReceiver)
	f.fail = errors.New("manager away")
	f.round()
	for i := range 5 {
		f.append(olReceiver, olUser("u"+string(rune('a'+i)), f.clock.Add(time.Duration(i+1)*time.Second), "line number "+string(rune('a'+i))+" of five"))
	}
	f.clock = f.clock.Add(10 * time.Second)
	f.round()
	f.round()
	f.fail = nil
	f.clock = f.clock.Add(time.Minute) // past the wait after the refusal
	f.round()
	got := f.all()
	if len(got) != 3 || got[0].Item != "uc#0" {
		t.Fatalf("taken %+v, want the newest three", got)
	}
}

func TestOwnerMarksSayWhatTheLineCarries(t *testing.T) {
	for _, tc := range []struct {
		item proto.Item
		want []assistantwire.OwnerLineMark
	}{
		{proto.Item{Text: "typed"}, nil},
		{proto.Item{Text: "hi", From: "other-session"}, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkPeer}},
		{proto.Item{Text: "<task-notification>done</task-notification>"}, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkNotification}},
		{proto.Item{Text: "go on", Wake: true}, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkWake}},
		{proto.Item{Text: "go on", SupervisionUser: true}, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkSupervision}},
		{proto.Item{Text: "from the app", ClientMsgID: "c1", Queued: true},
			[]assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkSendRoute, assistantwire.OwnerLineMarkQueued}},
		// What one of Persona's conversations sends an Agent itself, with no id (#22393): its source block.
		{proto.Item{Text: prompts.MessageSourceText("go on", prompts.SentSource("conv-1", "go on"))},
			[]assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkEnvelope}},
		{proto.Item{Text: prompts.MessageSourceText(prompts.RenderSideConversation("check this"), prompts.SentSource("conv-1", prompts.RenderSideConversation("check this")))},
			[]assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkEnvelope}},
	} {
		tc.item.Role, tc.item.Kind = "user", proto.KindText
		if got := ownerMarks(tc.item, false); !slices.Equal(got, tc.want) {
			t.Errorf("ownerMarks(%+v) = %v, want %v", tc.item, got, tc.want)
		}
	}
	program := proto.Item{Role: "user", Kind: proto.KindText, Text: "score the two answers"}
	if got := ownerMarks(program, true); !slices.Equal(got, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkProgram}) {
		t.Errorf("a program's prompt: ownerMarks = %v, want program", got)
	}
}

func TestManagerFeaturesTurnTheReportOnAndOff(t *testing.T) {
	n, _ := testNode(t)
	if n.managerOwnerLines.Load() {
		t.Fatal("on before any manager said so")
	}
	for _, tt := range []struct {
		name   string
		params map[string]any
		want   bool
	}{
		{"a manager that takes it", map[string]any{"machine_id": "computer",
			"manager_features": []string{assistantwire.ManagerFeatureOwnerLines}}, true},
		{"partial configuration", map[string]any{"keep_sessions": []string{}}, true},
		{"an older manager's full configuration", map[string]any{"machine_id": "computer"}, false},
		{"a manager's own partial configuration", map[string]any{"manager_features": []string{assistantwire.ManagerFeatureOwnerLines}}, true},
		{"one that stopped", map[string]any{"machine_id": "computer",
			"manager_features": []string{}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := nodeCall(t, n, "node.configure", tt.params); err != nil {
				t.Fatal(err)
			}
			if got := n.managerOwnerLines.Load(); got != tt.want {
				t.Fatalf("managerOwnerLines = %v, want %v", got, tt.want)
			}
		})
	}
	if !slices.Contains(nodeproto.Announced, nodeproto.OwnerLines) {
		t.Fatal("the node does not announce owner_lines_v1: a manager would not send it its partial configuration")
	}
}

// A typed line with no mark of another sender is looked up with the node's matcher, by the runs of its words before
// masking and its session's pane; the sender found goes with it, keyed by its item. A line a mark settles is not
// looked up.
func TestOwnerLinesCarryTheSenderTheMatcherFound(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	var asked [][]proto.SenderQuery
	f.senders = func(_ context.Context, lines []proto.SenderQuery) proto.SendersResult {
		asked = append(asked, lines)
		var out []proto.SenderMatch
		for _, l := range lines {
			if strings.HasSuffix(l.Key, " u1#0") {
				out = append(out, proto.SenderMatch{Key: l.Key, Session: olSender, Tool: "Bash", Pane: "w1:pb", DelayMS: 1200})
			}
		}
		return proto.SendersResult{Senders: out, Stats: proto.SendersStats{Complete: true}}
	}
	f.round()
	secret := "sk-abcdefghijklmnopqrstuvwxyz012345"
	f.append(olReceiver,
		olUser("u1", f.clock.Add(time.Second), olRelayed),
		olUser("u2", f.clock.Add(2*time.Second), "deploy with "+secret+" once the build is green"),
		olUser("u3", f.clock.Add(3*time.Second), "/compact"))
	f.clock = f.clock.Add(4 * time.Second)
	f.round()
	f.round()
	// u2's search found no sender, but too soon after it arrived to settle it: the sending call may not be on disk yet
	// (#25394). It waits, and is looked up again until ownerLinesSettleAfter has passed.
	if got := f.all(); len(got) != 2 || got[0].Item != "u1#0" || got[1].Item != "u3#0" {
		t.Fatalf("taken %+v, want u1 and the command, u2 still looked for", got)
	}
	f.clock = f.clock.Add(ownerLinesSettleAfter)
	f.round()
	got := f.all()
	if len(got) != 3 {
		t.Fatalf("taken %+v, want 3 lines", got)
	}
	got = []assistantwire.OwnerLine{got[0], got[2], got[1]} // u1, u2, the command
	if s := got[0].Sender; got[0].Search != assistantwire.OwnerLineSearchComplete || s == nil || s.Key != "u1#0" || s.Session != olSender || s.DelayMS != 1200 {
		t.Errorf("u1 = search %q sender %+v, want the matcher's sender keyed by its item", got[0].Search, got[0].Sender)
	}
	if got[1].Search != assistantwire.OwnerLineSearchComplete || got[1].Sender != nil {
		t.Errorf("u2 = search %q sender %+v, want looked up, none found", got[1].Search, got[1].Sender)
	}
	if got[2].Search != "" || got[2].Sender != nil {
		t.Errorf("a command was looked up: %+v", got[2])
	}
	if len(asked) < 2 || len(asked[0]) != 2 || len(asked[len(asked)-1]) != 1 {
		t.Fatalf("asked %+v, want a first call for u1 and u2, then u2 alone until it settles", asked)
	}
	q := asked[0][1]
	windows, lookback := proto.SenderWindows("deploy with " + secret + " once the build is green")
	if !slices.Equal(q.Windows, windows) || q.Lookback != int(lookback/time.Second) || q.Session != olReceiver || q.Pane != "w1:pb" {
		t.Errorf("u2's query %+v, want the runs of its unmasked words, its session and pane", q)
	}
}

// A search that could not read everything is asked again the next round; a line it never completes for goes after
// ownerLinesSearchTries rounds, marked incomplete, and lines resolved meanwhile are not held up by it.
func TestOwnerLinesAskAgainWhileTheSearchIsIncomplete(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	calls := 0
	f.senders = func(_ context.Context, lines []proto.SenderQuery) proto.SendersResult {
		calls++
		var out []proto.SenderMatch
		for _, l := range lines {
			if calls == 3 && strings.HasSuffix(l.Key, " u1#0") {
				out = append(out, proto.SenderMatch{Key: l.Key, Session: olSender, Tool: "Bash"})
			}
		}
		return proto.SendersResult{Senders: out, Stats: proto.SendersStats{Complete: false}}
	}
	f.round()
	f.append(olReceiver,
		olUser("u1", f.clock.Add(time.Second), olRelayed),
		olUser("u2", f.clock.Add(2*time.Second), "a line no transcript read so far can tell the sender of"))
	f.clock = f.clock.Add(3 * time.Second)
	f.round() // read and held
	f.round() // queued, first look: incomplete
	f.round() // second look: incomplete
	if len(f.taken) != 0 {
		t.Fatalf("a line went before its search completed: %+v", f.taken)
	}
	f.round() // third look finds u1's sender
	if got := f.all(); len(got) != 1 || got[0].Item != "u1#0" || got[0].Sender == nil || got[0].Search != assistantwire.OwnerLineSearchComplete {
		t.Fatalf("taken %+v, want u1 with its sender", got)
	}
	for range ownerLinesSearchTries {
		f.round()
	}
	got := f.all()
	if len(got) != 2 || got[1].Item != "u2#0" || got[1].Search != assistantwire.OwnerLineSearchIncomplete || got[1].Sender != nil {
		t.Fatalf("taken %+v, want u2 marked incomplete", got)
	}
}

// olTyped is a line the owner typed, as Claude Code writes it (the fields of a real typed turn, its ids made up).
func olTyped(uuid string, at time.Time, text string) string {
	b, _ := json.Marshal(map[string]any{"parentUuid": "parent-" + uuid, "isSidechain": false, "promptId": "prompt-" + uuid,
		"type": "user", "message": map[string]any{"role": "user", "content": text}, "uuid": uuid,
		"timestamp": at.Format(time.RFC3339Nano), "permissionMode": "bypassPermissions", "origin": map[string]any{"kind": "human"},
		"promptSource": "typed", "turnOrigin": "human", "userType": "external", "entrypoint": "cli", "cwd": "/code/bbbb",
		"sessionId": olReceiver, "version": "2.1.321"})
	return string(b)
}

// The owner's short replies (#28730): "合", "ok" and "开始", typed into an Agent's session, were read and sent with no
// sender search, so the manager judged every one unverified and kept none. Now each is looked up whole with the
// node's real matcher, against the calls that may have gone to its session: a lane's message carrying the same words
// to another pane leaves them the owner's, while an "ok" the assistant's main chat sent this session with agent_send
// a second before it arrived is that chat's. The manager's rule (source.ReportedLine) keeps the owner's three.
func TestOwnerLinesLookUpTheOwnersShortReplies(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	projects := filepath.Join(f.dir, "projects")
	roots := senderRoots{claude: []string{projects}}
	var x senderIndex
	var asked []proto.SenderQuery
	f.senders = func(ctx context.Context, lines []proto.SenderQuery) proto.SendersResult {
		asked = append(asked, lines...)
		return x.query(ctx, proto.SendersRequest{Lines: lines}, roots, f.clock)
	}
	f.round()
	t1 := f.clock.Add(time.Second)
	sendersWrite(t, filepath.Join(projects, "-code-lane", "lane-a.jsonl"),
		claudeToolLine(t, t1.Add(-20*time.Second), "/code/lane", "Bash", map[string]any{"command": "herdr agent prompt w1:pz '合入后回我一句 ok，再开始下一项'"}))
	sendersWrite(t, filepath.Join(projects, "-code-main", "main.jsonl"),
		claudeToolLine(t, t1.Add(39*time.Second), "/code/main", "mcp__persona__agent_send", map[string]any{"session_id": olReceiver, "text": "ok"}))
	f.append(olReceiver,
		olTyped("u1", t1, "合"),
		olTyped("u2", t1.Add(10*time.Second), "ok"),
		olTyped("u3", t1.Add(20*time.Second), "开始"),
		olTyped("u4", t1.Add(40*time.Second), "ok"))
	f.clock = t1.Add(41 * time.Second)
	f.round() // read and held
	f.round() // queued and looked up
	f.clock = f.clock.Add(ownerLinesSettleAfter)
	f.round()
	got := map[string]assistantwire.OwnerLine{}
	for _, l := range f.all() {
		got[string(l.Item)] = l
	}
	if len(got) != 4 {
		t.Fatalf("taken %+v, want the 4 lines", f.all())
	}
	for item, want := range map[string]string{"u1#0": "owner_typed", "u2#0": "owner_typed", "u3#0": "owner_typed", "u4#0": "agent"} {
		l := got[item]
		if !l.TypedTurn || l.Search != assistantwire.OwnerLineSearchComplete {
			t.Errorf("%s (%q): typed %v, search %q; want a typed turn, searched through", item, l.Text, l.TypedTurn, l.Search)
		}
		if src, why, skip := source.ReportedLine(l); skip || src != want {
			t.Errorf("%s (%q): the manager judges it %q (%s), want %q", item, l.Text, src, why, want)
		}
	}
	if s := got["u4#0"].Sender; s == nil || s.Session != "main" || s.Tool != "mcp__persona__agent_send" || s.DelayMS != 1000 {
		t.Errorf("the agent_send's ok: sender %+v, want the main chat's agent_send a second before", s)
	}
	for _, q := range asked {
		if !q.Delivered || len(q.Windows) != 1 || q.Lookback != int(proto.SenderShortLookback/time.Second) || q.Pane != "w1:pb" {
			t.Fatalf("a short line's query %+v, want its whole words, delivered only, within the short lookback, with its pane", q)
		}
	}
}

// What the manager sends a task's Agent on the task's own route (#28883): a rework round reaches a terminal Agent as
// a paste, and Claude Code writes it with the same fields as the owner's typing (those and the paste wrapping of the
// real line, its words made up). With the sending conversation's source in front, the line carries the envelope mark
// and the manager keeps it out of the owner's words. The owner's lines beside it, short replies, a sentence and a
// paste of their own, are still looked up and stay owner_typed.
func TestOwnerLinesTellAReworkFromTheOwnersTyping(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	projects := filepath.Join(f.dir, "projects")
	if err := os.MkdirAll(projects, 0o700); err != nil {
		t.Fatal(err)
	}
	roots := senderRoots{claude: []string{projects}}
	var x senderIndex
	f.senders = func(ctx context.Context, lines []proto.SenderQuery) proto.SendersResult {
		return x.query(ctx, proto.SendersRequest{Lines: lines}, roots, f.clock)
	}
	f.round()
	pasted := func(id, text string) string {
		return "\n\n<pasted_content id=\"" + id + "\">\n" + text + "\n</pasted_content id=\"" + id + "\">\n"
	}
	rework := prompts.RenderSuperviseRework(prompts.SuperviseRework{Round: 1, Max: 10,
		Note: "MR !12: the review found two blocking problems. Fix both in the same worktree, push, and say which commit fixes which."})
	t1 := f.clock.Add(time.Second)
	f.append(olReceiver,
		olTyped("r1", t1, pasted("2daf", prompts.MessageSourceText(rework, prompts.TaskInputSource("conv-1", rework)))),
		olTyped("u1", t1.Add(10*time.Second), "合"),
		olTyped("u2", t1.Add(20*time.Second), "ok"),
		olTyped("u3", t1.Add(30*time.Second), "开始"),
		olTyped("u4", t1.Add(40*time.Second), "Why is the load test still set for this afternoon when the package was ready this morning?"),
		olTyped("u5", t1.Add(50*time.Second), pasted("3c1e", "A ---> B ---> C\n|             |\n+---> D ------+")))
	f.clock = t1.Add(51 * time.Second)
	f.round() // read and held
	f.round() // queued and looked up
	f.clock = f.clock.Add(ownerLinesSettleAfter)
	f.round()
	got := map[string]assistantwire.OwnerLine{}
	for _, l := range f.all() {
		got[string(l.Item)] = l
	}
	if len(got) != 6 {
		t.Fatalf("taken %+v, want the 6 lines", f.all())
	}
	if r := got["r1#0"]; !slices.Equal(r.Marks, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkEnvelope}) || r.Search != "" {
		t.Errorf("the rework: marks %v, search %q; want it marked envelope, not looked up", r.Marks, r.Search)
	}
	for item, want := range map[string]string{"r1#0": "relay", "u1#0": "owner_typed", "u2#0": "owner_typed", "u3#0": "owner_typed",
		"u4#0": "owner_typed", "u5#0": "owner_typed"} {
		l := got[item]
		if src, why, skip := source.ReportedLine(l); skip || src != want {
			t.Errorf("%s (%q): the manager judges it %q (%s), want %q", item, l.Text, src, why, want)
		}
	}
}

// olRun is a line as Claude Code writes it for a run of its command line (`claude -p`, entrypoint sdk-cli; the fields of
// a real run's prompt, its ids made up), or for a terminal session (entrypoint cli) when typed.
func olRun(uuid string, at time.Time, text, entrypoint string, typed bool) string {
	source, origin := "sdk", "sdk"
	if typed {
		source, origin = "typed", "human"
	}
	b, _ := json.Marshal(map[string]any{"parentUuid": nil, "isSidechain": false, "promptId": "prompt-" + uuid, "type": "user",
		"message": map[string]any{"role": "user", "content": text}, "uuid": uuid, "timestamp": at.Format(time.RFC3339Nano),
		"permissionMode": "bypassPermissions", "promptSource": source, "turnOrigin": origin, "userType": "external",
		"entrypoint": entrypoint, "cwd": "/code/judge", "sessionId": olReceiver, "version": "2.1.321"})
	return string(b)
}

// A replay script asked a judge model about each case with `claude -p` (#29255): the run's prompt is a typed turn with
// no mark of another sender, so the manager kept it as the owner's. Its own line says sdk-cli, and the node now marks it
// program, which the manager reads as another sender's. A line the owner typed when they went on with the run in a
// terminal (`claude -c`, entrypoint cli) is not marked, nor is a one-shot line in a session where that entrypoint is the
// owner's (a runtime's row, the desktop app's: ownerRow.program false).
func TestOwnerLinesMarkAProgramsOneShotPrompt(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver, olSender)
	f.rows[0].program = true // a transcript no runtime, desktop app or Persona runs
	f.round()
	t1 := f.clock.Add(time.Second)
	f.append(olReceiver,
		`{"type":"queue-operation","operation":"enqueue","timestamp":"`+t1.Format(time.RFC3339Nano)+`","sessionId":"`+olReceiver+`","content":"You are the judge: score answers X and Y."}`,
		olRun("p1", t1, "You are the judge: score answers X and Y.", "sdk-cli", false),
		olAssistant(t1.Add(5*time.Second)),
		olRun("u1", t1.Add(10*time.Second), "why did Y lose a point?", "cli", true))
	f.append(olSender, olRun("h1", t1, "Look at the failing test in the parser.", "sdk-cli", false))
	f.clock = t1.Add(11 * time.Second)
	f.round()
	f.round()
	got := map[string]assistantwire.OwnerLine{}
	for _, l := range f.all() {
		got[string(l.SessionID)+" "+string(l.Item)] = l
	}
	if len(got) != 3 {
		t.Fatalf("taken %+v, want 3 lines", f.all())
	}
	prompt := got[olReceiver+" p1#0"]
	if !slices.Equal(prompt.Marks, []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkProgram}) {
		t.Errorf("the run's prompt: marks %v, want program", prompt.Marks)
	}
	if src, why, skip := source.ReportedLine(prompt); skip || src != "agent" {
		t.Errorf("the run's prompt: the manager judges it %q (%s), want another sender's (agent)", src, why)
	}
	for _, key := range []string{olReceiver + " u1#0", olSender + " h1#0"} {
		if l := got[key]; len(l.Marks) != 0 || !l.TypedTurn {
			t.Errorf("%s: marks %v, typed %v; want no mark, a typed turn", key, l.Marks, l.TypedTurn)
		}
	}
}

// Whose one-shot lines are a program's: not a runtime's row, the desktop app's, a session Persona started, forked, keeps
// state for or started under its state directory, nor a transcript a runtime names as its own; none while the node's
// state still loads.
func TestOneShotIsProgramKeepsTheOfflineListsExceptions(t *testing.T) {
	t.Setenv("PERSONA_HOME", "")
	n, home := testNode(t)
	const (
		plain    = "5d500000-0000-4000-8000-0000000000a1"
		runtime  = "5d500000-0000-4000-8000-0000000000a2"
		desktop  = "5d500000-0000-4000-8000-0000000000a3"
		started  = "5d500000-0000-4000-8000-0000000000a4"
		unlisted = "5d500000-0000-4000-8000-0000000000a5"
		forked   = "5d500000-0000-4000-8000-0000000000a6"
		driven   = "5d500000-0000-4000-8000-0000000000a7"
		under    = "5d500000-0000-4000-8000-0000000000a8"
	)
	n.state.Sessions[driven] = sessionState{Cwd: "/src/app"}
	projects := filepath.Join(home, ".claude", "projects")
	app := func(id string) string { return filepath.Join(projects, "-src-app", id+".jsonl") }
	persona := n.personaProjectDirs()
	stateDir := filepath.Join(projects, nonAlnum.ReplaceAllString(filepath.Join(identity.DataDir(home), "guest"), "-"), under+".jsonl")
	for _, tc := range []struct {
		s    proto.Session
		path string
		want bool
	}{
		{proto.Session{SessionID: plain}, app(plain), true},
		{proto.Session{SessionID: runtime, SourceKind: proto.SourceRuntime}, app(runtime), false},
		{proto.Session{SessionID: desktop, SourceKind: proto.SourceClaudeDesktop}, app(desktop), false},
		{proto.Session{SessionID: started, StartedByPersona: true}, app(started), false},
		{proto.Session{SessionID: unlisted}, app(unlisted), false},
		{proto.Session{SessionID: forked}, app(forked), false},
		{proto.Session{SessionID: driven}, app(driven), false},
		{proto.Session{SessionID: under}, stateDir, false},
	} {
		got := n.oneShotIsProgram(&tc.s, tc.path, map[string]bool{unlisted: true}, map[string]bool{forked: true}, persona)
		if got != tc.want {
			t.Errorf("%s: a program's = %v, want %v", tc.s.SessionID, got, tc.want)
		}
	}
	n.state.beginLoad()
	if n.oneShotIsProgram(&proto.Session{SessionID: plain}, app(plain), nil, nil, persona) {
		t.Error("taken for a program's while the state loads")
	}
}

// olSaid is an Agent's reply line with these text items (and a tool call between them, as a turn has).
func olSaid(uuid string, at time.Time, texts ...string) string {
	content := []map[string]any{}
	for i, t := range texts {
		if i > 0 {
			content = append(content, map[string]any{"type": "tool_use", "id": "tool-" + uuid, "name": "Bash", "input": map[string]any{"command": "true"}})
		}
		content = append(content, map[string]any{"type": "text", "text": t})
	}
	b, _ := json.Marshal(map[string]any{"type": "assistant", "uuid": uuid, "timestamp": at.Format(time.RFC3339Nano),
		"message": map[string]any{"role": "assistant", "content": content}})
	return string(b)
}

// A line carries the end of the Agent's reply before it (#29254): "合" answers the question that reply ends with. The
// reply is the Agent's text since the user line before it, joined; a second line with no reply between gets the same
// one; a long reply keeps its end, masked; a line nothing of the Agent's came before carries none.
func TestOwnerLinesCarryTheReplyTheyAnswer(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver, olSender)
	f.round()
	t1 := f.clock.Add(time.Second)
	long := strings.Repeat("measured again, ", 300) + "token sk-ant-api03-" + strings.Repeat("A", 40) + " Reply merge to open the MR."
	f.append(olReceiver,
		olUser("u0", t1, "run the replay"),
		olSaid("a1", t1.Add(time.Second), "The slim version is twice as fast.", "Merge it? Reply 合 and I open the MR."),
		olUser("u1", t1.Add(2*time.Second), "合"),
		olUser("u2", t1.Add(3*time.Second), "and keep an eye on it for a week"),
		olSaid("a2", t1.Add(4*time.Second), long),
		olUser("u3", t1.Add(5*time.Second), "merge"))
	f.append(olSender, olUser("s1", t1, "first words here"))
	f.clock = t1.Add(6 * time.Second)
	f.round()
	f.round()
	got := map[string]assistantwire.OwnerLine{}
	for _, l := range f.all() {
		got[string(l.Item)] = l
	}
	if r := got["u0#0"].Reply; r != "" {
		t.Errorf("the first line carries %q, want no reply", r)
	}
	want := "The slim version is twice as fast.\nMerge it? Reply 合 and I open the MR."
	if r := got["u1#0"].Reply; r != want {
		t.Errorf("合 carries %q, want %q", r, want)
	}
	if r := got["u2#0"].Reply; r != want {
		t.Errorf("the next line carries %q, want the same reply", r)
	}
	r := got["u3#0"].Reply
	if len(r) > assistantwire.OwnerLineReplyMax || !strings.HasSuffix(r, "Reply merge to open the MR.") || strings.Contains(r, "AAAAAAAAAAAAAAAA") {
		t.Errorf("a long reply: %d bytes, %q; want its end, at most %d bytes, the key masked", len(r), r, assistantwire.OwnerLineReplyMax)
	}
	if r := got["s1#0"].Reply; r != "" {
		t.Errorf("a line with no reply before it carries %q", r)
	}
}

// A node restarted between the Agent's reply and the owner's answer to it still sends the answer with that reply
// (#29254): the reader that starts over from the saved position reads the reply back from before it. One whose
// transcript was replaced reads it cold, from its start.
func TestOwnerLinesCarryTheReplyAcrossARestart(t *testing.T) {
	f := newOwnerLinesFixture(t, olReceiver)
	f.round()
	at := f.clock
	f.append(olReceiver, olUser("u0", at.Add(time.Second), "run the replay"),
		olSaid("a1", at.Add(2*time.Second), "The slim version is twice as fast.", "Merge it? Reply 合 and I open the MR."))
	f.round()
	f.round()
	f.clock = f.clock.Add(time.Minute)
	f.round() // the position, after the reply, is saved
	info, err := os.Stat(f.path(olReceiver))
	if err != nil {
		t.Fatal(err)
	}
	if m := f.savedState().Tails[f.path(olReceiver)]; m.Off != info.Size() {
		t.Fatalf("saved position %+v, want the end (%d bytes)", m, info.Size())
	}
	f.r = f.report() // the node starts again
	f.round()
	f.append(olReceiver, olUser("u1", f.clock.Add(time.Second), "合"))
	f.clock = f.clock.Add(2 * time.Second)
	f.round()
	f.round()
	var got *assistantwire.OwnerLine
	for _, l := range f.all() {
		if l.Item == "u1#0" {
			got = &l
		}
	}
	want := "The slim version is twice as fast.\nMerge it? Reply 合 and I open the MR."
	if got == nil || got.Reply != want {
		t.Fatalf("合 after a restart: %+v, want the reply %q", got, want)
	}
}
