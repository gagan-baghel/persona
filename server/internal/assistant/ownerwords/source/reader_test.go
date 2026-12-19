package source

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

var ownerT0 = time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)

func ownerText(seq int, at time.Time, text string) proto.Item {
	return proto.Item{ID: "u" + string(rune('a'+seq%26)), Seq: seq, TS: at, Role: "user", Kind: proto.KindText, Text: text}
}

func ownerToolUse(seq int, at time.Time, name string, input map[string]any) proto.Item {
	raw, _ := json.Marshal(input)
	return proto.Item{ID: "t" + string(rune('a'+seq%26)), Seq: seq, TS: at, Role: "assistant", Kind: proto.KindToolUse, ToolName: name, ToolInput: raw}
}

// Whether a line is the owner's words is the chat search index's rule; what it leaves out is sorted by why, and what
// it keeps by what proves the sender (#22324).
func TestOwnerLineSources(t *testing.T) {
	relay := prompts.RenderRelay(prompts.Relay{FromID: "c1", FromTitle: "Research", Tool: "conversation_send", Hop: 1, MaxHops: 4, Text: "Which branch?"})
	notice := prompts.MessageSourceText("The task is done.", &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona"})
	followup := "⏰ Check（你之前安排的跟进）\n\nRead the result." // i18n-ignore: exact legacy generated template
	words := "Make the sign-in button obvious on the first screen."
	withID := ownerText(1, ownerT0, words)
	withID.ClientMsgID = "op-1"
	fromPeer := ownerText(1, ownerT0, words)
	fromPeer.From = "lane-7"
	injected := ownerText(1, ownerT0, "Done.")
	injected.Injected = &proto.Injected{Kind: proto.InjectedTaskNotice, Line: "Done."}
	reply := ownerText(1, ownerT0, words)
	reply.Role = "assistant"

	for _, c := range []struct {
		name    string
		line    ownerLine
		want    string // "" for no row
		wantWhy string
	}{
		{"the app in a Persona conversation", ownerLine{item: withID, persona: true, typedTurn: true}, ownerSourceApp, "Persona conversation"},
		{"nothing proven in an Agent session", ownerLine{item: ownerText(1, ownerT0, words), typedTurn: true}, ownerSourceTyped, "no other sender"},
		{"the send route without the owner's record", ownerLine{item: withID, typedTurn: true}, ownerSourceRoute, "message route"},
		{"a relay a card delivered", ownerLine{item: ownerText(1, ownerT0, relay), typedTurn: true}, ownerSourceRelay, "Research"},
		{"a notice", ownerLine{item: ownerText(1, ownerT0, notice), typedTurn: true}, ownerSourceSystem, "notice"},
		{"a scheduled follow-up", ownerLine{item: ownerText(1, ownerT0, followup), typedTurn: true}, ownerSourceSystem, "followup"},
		{"another Claude session", ownerLine{item: fromPeer, typedTurn: true}, ownerSourceAgent, "lane-7"},
		{"Persona's line for the model", ownerLine{item: injected, typedTurn: true}, ownerSourceSystem, "task_notice"},
		{"not a typed turn", ownerLine{item: ownerText(1, ownerT0, words)}, ownerSourceSystem, "typed turn"},
		{"a command", ownerLine{item: ownerText(1, ownerT0, "/compact"), typedTurn: true}, "", ""},
		{"the assistant's reply", ownerLine{item: reply, typedTurn: true}, "", ""},
	} {
		v := judgeOwnerLine(c.line)
		if c.want == "" {
			if !v.skip {
				t.Errorf("%s: listed as %s (%s)", c.name, v.source, v.why)
			}
			continue
		}
		if v.skip || v.source != c.want || !strings.Contains(v.why, c.wantWhy) {
			t.Errorf("%s: got %q (%s), skip=%v; want %s with %q", c.name, v.source, v.why, v.skip, c.want, c.wantWhy)
		}
	}
}

// An Agent typing into a pane leaves a line the transcript cannot tell from the owner's: its own tool call, in another
// session, made before the line arrived and carrying the same words, is what gives it away. Only calls before it count:
// an Agent often copies the owner's words into a report afterwards.
func TestOwnerSenderIsAnEarlierToolCallElsewhere(t *testing.T) {
	words := "车道 relay：PR #22318 已合并，门槛全过，等部署后再跑一次 reindex 核对计数。"
	at := ownerT0.Add(10 * time.Minute)
	line := ownerLine{item: ownerText(5, at, words), machine: "mbp", session: "lane", typedTurn: true}
	quoted := "herdr agent prompt w1:p2 \"车道 relay：PR #22318 已合并，门槛全过，\n等部署后再跑一次 reindex 核对计数。\""

	for _, c := range []struct {
		name     string
		call     proto.Item
		machine  string
		session  string
		prefix   string
		recorded bool
		want     string
	}{
		{"a herdr prompt a minute before, wrapped by the shell", ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{"command": quoted}), "mbp", "main", "", false, ownerSourceAgent},
		{"the same call after the line (a report)", ownerToolUse(1, at.Add(time.Minute), "Bash", map[string]any{"command": quoted}), "mbp", "main", "", false, ownerSourceTyped},
		{"the session's own call", ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{"command": quoted}), "mbp", "lane", "", false, ownerSourceTyped},
		{"a call before the lookback", ownerToolUse(1, at.Add(-ownerLookback-time.Minute), "Bash", map[string]any{"command": quoted}), "mbp", "main", "", false, ownerSourceTyped},
		{"agent_send from the assistant", ownerToolUse(1, at.Add(-3*time.Second), "mcp__persona__agent_send", map[string]any{"session_id": "lane", "text": words}), "hub", "persona", "", false, ownerSourceAgent},
		// The owner lets the assistant type into Agents with herdr itself: its own Bash call, on the hub's computer,
		// names it as the sender of a line on another computer, as agent_send does.
		{"the assistant's own herdr, from another computer", ownerToolUse(1, at.Add(-2*time.Second), "Bash", map[string]any{"command": "herdr agent prompt w2:p1 '" + words + "'"}), "hub", "persona", "", false, ownerSourceAgent},
		{"an unrelated call", ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{"command": "git status"}), "mbp", "main", "", false, ownerSourceTyped},
		{"the caller's Agent prefix", ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{"command": "ls"}), "mbp", "main", `车道 \S+：`, false, ownerSourceAgent},
		{"the owner's app record wins", ownerToolUse(1, at.Add(-time.Minute), "Bash", map[string]any{"command": quoted}), "mbp", "main", "", true, ownerSourceApp},
	} {
		var e ownerEvidence
		e.add(c.call, c.machine, c.session, c.machine+" / "+c.session)
		e.sort()
		prefix, err := ownerAgentPrefix(c.prefix)
		if err != nil {
			t.Fatal(err)
		}
		v := judgeOwnerSender(judgeOwnerLine(line), line, c.recorded, &e, ownerDiskVerdict{searched: true}, prefix)
		if v.source != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, v.source, v.why, c.want)
		}
	}
}

// A line shorter than a window is matched whole and only within seconds of the call; a very short one never is.
func TestOwnerShortLines(t *testing.T) {
	at := ownerT0
	for _, c := range []struct {
		name, words string
		ago         time.Duration
		want        string
	}{
		{"short, just sent", "合并吧，谢谢", 20 * time.Second, ownerSourceAgent},
		{"short, long before", "合并吧，谢谢", 10 * time.Minute, ownerSourceTyped},
		{"too short to tell", "好的", 5 * time.Second, ownerSourceTyped},
	} {
		line := ownerLine{item: ownerText(2, at, c.words), machine: "mbp", session: "lane", typedTurn: true}
		var e ownerEvidence
		e.add(ownerToolUse(1, at.Add(-c.ago), "Bash", map[string]any{"command": "herdr pane run p1 '" + c.words + "'"}), "mbp", "main", "main")
		e.sort()
		if v := judgeOwnerSender(judgeOwnerLine(line), line, false, &e, ownerDiskVerdict{searched: true}, nil); v.source != c.want {
			t.Errorf("%s: got %s, want %s", c.name, v.source, c.want)
		}
	}
}

// scannedOf is line as a read keeps it, in target.
func scannedOf(t *testing.T, target *ownerTarget, line ownerLine) ownerScanned {
	t.Helper()
	l, ok := newOwnerScanned(line, target, ownerLineWordsMax)
	if !ok {
		t.Fatalf("no row for %+v", line.item)
	}
	return l
}

// Each owner-input record proves one line: a message sent twice from the app and once typed is two app rows and one
// typed, whichever order they come in.
func TestOwnerRecordsProveOneLineEach(t *testing.T) {
	words := "Ship it after the review."
	records := ownerRecordBook{}
	records.add("mbp", "a", ownerT0.Add(-time.Second), words)
	records.add("mbp", "a", ownerT0.Add(time.Minute), words)
	records.add("mbp", "b", ownerT0, words) // another session's: proves nothing here
	target := &ownerTarget{machine: "mbp", machineName: "MBP", session: "a", title: "web"}
	sc := &ownerScan{disk: ownerDisk{searched: map[string]bool{"mbp": true}}}
	for i, d := range []time.Duration{0, time.Minute, 2 * time.Minute} {
		sc.lines = append(sc.lines, scannedOf(t, target, ownerLine{item: ownerText(i+1, ownerT0.Add(d), words), machine: "mbp", session: "a", typedTurn: true}))
	}
	rows := ownerRowsOf(sc, records, nil, time.UTC)
	var got []string
	for _, r := range rows {
		got = append(got, r.Source)
	}
	if strings.Join(got, ",") != "owner_app,owner_app,owner_typed" {
		t.Fatalf("sources %v", got)
	}
}

// resume and fork leave one message in two transcripts: one row per machine, second and words, the better-proven kept.
func TestOwnerRowsDropResumeCopies(t *testing.T) {
	words := "Use the staging database for this."
	old := &ownerTarget{machine: "mbp", machineName: "MBP", session: "before-resume", title: "api"}
	resumed := &ownerTarget{machine: "mbp", machineName: "MBP", session: "after-resume", title: "api"}
	other := &ownerTarget{machine: "studio", machineName: "Studio", session: "x", title: "api"}
	withID := ownerText(9, ownerT0.Add(300*time.Millisecond), words)
	withID.ClientMsgID = "op-9"
	sc := &ownerScan{disk: ownerDisk{searched: map[string]bool{"mbp": true, "studio": true}}, lines: []ownerScanned{
		scannedOf(t, old, ownerLine{item: ownerText(3, ownerT0, words), machine: "mbp", session: old.session, typedTurn: true}),
		scannedOf(t, resumed, ownerLine{item: withID, machine: "mbp", session: resumed.session, typedTurn: true}),
		scannedOf(t, other, ownerLine{item: ownerText(4, ownerT0, words), machine: "studio", session: "x", typedTurn: true}),
	}}
	rows := ownerRowsOf(sc, nil, nil, time.UTC)
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	// The kept copy takes its own place in the window's order: 300 ms after the other computer's line.
	if rows[1].Session != "after-resume" || rows[1].Source != ownerSourceRoute || rows[0].Machine != "Studio" {
		t.Fatalf("kept %+v", rows)
	}
}

// senderCarriesAny: one of windows is a run of words without whitespace.
func senderCarriesAny(words string, windows []string) bool {
	for _, w := range windows {
		if strings.Contains(ownerSquash(words), w) {
			return true
		}
	}
	return false
}

// ownerPages is a fake node: each session's items, served newest page first as session.items counted back from the end.
type ownerPages struct {
	items  map[string][]proto.Item
	fail   map[string]bool
	calls  atomic.Int64
	before []int
	hold   chan struct{} // when set, every read waits for it to close
	mu     sync.Mutex    // items may change between reads
}

func (p *ownerPages) read(_ context.Context, machine, session string, before int) (ownerPage, error) {
	if p.hold != nil {
		<-p.hold
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls.Add(1)
	if p.fail[machine] {
		return ownerPage{}, errors.New("offline")
	}
	all := p.items[machine+"/"+session]
	end := len(all)
	if before > 0 {
		end = 0
		for end < len(all) && all[end].Seq < before {
			end++
		}
	}
	start := max(0, end-2) // two items a page, to make it page
	return ownerPage{Items: all[start:end], HasMore: start > 0}, nil
}

// A session is read back from its latest page until a page reaches the lookback before the window: lines in the
// window, tool calls from the lookback on, nothing after until; a machine whose every read fails is unread, not empty.
func TestOwnerScanReadsBackToTheWindow(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(24*time.Hour)
	pages := &ownerPages{items: map[string][]proto.Item{
		"mbp/a": {
			ownerText(1, from.Add(-2*time.Hour), "Before the window, never read."),
			ownerText(2, from.Add(-time.Hour), "Before the window too."),
			ownerToolUse(3, from.Add(-10*time.Minute), "Bash", map[string]any{"command": "echo in the lookback"}),
			ownerText(4, from.Add(time.Hour), "Inside the window."),
			ownerText(5, from.Add(2*time.Hour), "Also inside."),
			ownerText(6, until.Add(time.Hour), "After the window."),
		},
	}, fail: map[string]bool{"studio": true}}
	targets := []ownerTarget{
		{machine: "mbp", machineName: "MBP", session: "a", title: "web"},
		{machine: "studio", machineName: "Studio", session: "b", title: "api"},
		{machine: "laptop", machineName: "Laptop", session: "c", title: "docs"},
	}
	sc := ownerScanTargets(context.Background(), targets, from, until, pages.read, map[string]string{"laptop": "Laptop"}, ownerPageBudget)
	var texts []string
	for _, l := range sc.lines {
		texts = append(texts, l.verdict.text)
	}
	if strings.Join(texts, "|") != "Inside the window.|Also inside." && strings.Join(texts, "|") != "Also inside.|Inside the window." {
		t.Fatalf("lines %q", texts)
	}
	if len(sc.evidence.calls) != 0 || len(sc.evidence.proofs) != 0 {
		t.Fatalf("calls %+v", sc.evidence.calls)
	}
	// A computer none of whose sessions answered is unread once, as a whole.
	if got := gapList(sc.unread, ""); strings.Join(got, "|") != "Laptop: offline|Studio: every read failed" {
		t.Fatalf("unread %q", got)
	}
	if len(sc.incomplete) != 0 {
		t.Fatalf("incomplete %q", gapList(sc.incomplete, ""))
	}
	// mbp: pages (5,6], (3,4], (1,2]; the last reaches before the lookback and ends the read. studio: one failed read.
	if n := pages.calls.Load(); n != 4 {
		t.Fatalf("%d reads", n)
	}
}

// A window is fixed: both ends are required and absolute, and a date is midnight where the owner lives.
func TestOwnerTime(t *testing.T) {
	shanghai := time.FixedZone("CST", 8*3600)
	got, err := ownerTime("2026-11-20", shanghai)
	if err != nil || !got.Equal(time.Date(2026, 11, 19, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("date: %v %v", got, err)
	}
	got, err = ownerTime("2026-11-20T08:30:00Z", shanghai)
	if err != nil || !got.Equal(time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC)) {
		t.Fatalf("RFC 3339: %v %v", got, err)
	}
	for _, bad := range []string{"", "7d", "last week", "2026-11"} {
		if _, err := ownerTime(bad, shanghai); err == nil {
			t.Errorf("%q was read as a time", bad)
		}
	}
}

// fakeHost is a fleet for the tool's tests over platformtest's base: computers with the sessions their nodes list,
// pages served by ownerPages, a node search per computer, and the owner's app sends; owners says whether a call is
// the owner's own.
type fakeHost struct {
	*platformtest.FakeBase
	machines []fakeMachine
	persona  []proto.Session
	pages    *ownerPages
	senders  map[string]func(proto.SendersRequest) (proto.SendersResult, error)
	owners   bool
	// The node calls a scan makes run at once (one per machine), so what they note is kept under mu: read it through
	// readList and diskList.
	mu       sync.Mutex
	reads    []string
	diskAsks []proto.SenderQuery
}

// readList is the sessions read so far, as machine/session.
func (h *fakeHost) readList() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.reads)
}

// diskList is the lines asked of the computers' disks so far.
func (h *fakeHost) diskList() []proto.SenderQuery {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.diskAsks)
}

type fakeMachine struct {
	id, name  string
	reachable bool
	sessions  []proto.Session
}

// start puts the machines on the base and answers the node calls owner_messages makes.
func (h *fakeHost) start(t *testing.T) *fakeHost {
	h.FakeBase = platformtest.NewBase(t)
	h.SetWebBase("https://persona.example")
	var devices []assistantwire.Device
	for _, m := range h.machines {
		devices = append(devices, assistantwire.Device{ID: m.id, Name: m.name, Online: m.reachable, Reachable: m.reachable})
		h.SetSessions(m.id, m.sessions...)
	}
	h.SetDevices(devices...)
	h.HandleCalls(func(ctx context.Context, machine, method string, params any) (any, error) {
		switch method {
		case assistantwire.DeviceSessionItems:
			p := params.(map[string]any)
			session, _ := p["session_id"].(string)
			before, _ := p["before_seq"].(int)
			h.mu.Lock()
			h.reads = append(h.reads, machine+"/"+session)
			h.mu.Unlock()
			return h.pages.read(ctx, machine, session, before)
		case proto.MethodSessionsSenders:
			req := params.(proto.SendersRequest)
			if !req.Valid() {
				return nil, errors.New("invalid request")
			}
			h.mu.Lock()
			h.diskAsks = append(h.diskAsks, req.Lines...)
			h.mu.Unlock()
			if f := h.senders[machine]; f != nil {
				return f(req)
			}
			return nil, errors.New("unknown method " + method)
		}
		return nil, errors.New("unknown method " + method)
	})
	return h
}

func (h *fakeHost) Canonical(id string) string { return id }
func (h *fakeHost) PersonaConversations(context.Context, time.Time) []proto.Session {
	return h.persona
}
func (h *fakeHost) AgentSessions(machine string, since time.Time) []proto.Session {
	var out []proto.Session
	for _, m := range h.machines {
		for _, c := range m.sessions {
			if m.id == machine && !c.UpdatedAt.Before(since) {
				out = append(out, c)
			}
		}
	}
	return out
}
func (h *fakeHost) OwnersOwn(context.Context) bool { return h.owners }

// The tool end to end over a fake fleet: every computer's Agent sessions changed since the window began are read, an
// offline computer is listed as unread, a node that finds a gone lane on its disk names it, an older node leaves its
// computer's unproven lines unverified, and the counts cover every source while the rows are filtered and paged from
// one read.
func TestOwnerMessagesTool(t *testing.T) {
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	in := from.Add(36 * time.Hour)
	words := "Check the login redirect on the staging server first."
	fromGoneLane := "Then run the web build and send me the screenshots."
	h := (&fakeHost{owners: true,
		machines: []fakeMachine{
			{id: "mac", name: "Mac", reachable: true, sessions: []proto.Session{
				{SessionID: "web", Title: "Web", Cwd: "/home/u/code/web", UpdatedAt: in, PaneID: "w1:p2"},
				{SessionID: "lane", Title: "Lane", Cwd: "/home/u/code/lane", UpdatedAt: in},
				{SessionID: "quiet", Title: "Quiet", Cwd: "/home/u/code/old", UpdatedAt: from.Add(-48 * time.Hour)},
			}},
			{id: "studio", name: "Studio", sessions: []proto.Session{{SessionID: "api", Title: "API", Cwd: "/home/u/api", UpdatedAt: in}}},
			{id: "old", name: "Old box", reachable: true, sessions: []proto.Session{{SessionID: "box", Title: "Box", Cwd: "/home/u/box", UpdatedAt: in}}},
		},
		pages: &ownerPages{items: map[string][]proto.Item{
			"mac/web": {
				ownerText(1, in, "Rename the settings tab to Preferences everywhere."),
				ownerText(2, in.Add(time.Minute), fromGoneLane),
				ownerText(3, in.Add(2*time.Minute), words),
			},
			"mac/lane": {ownerToolUse(1, in.Add(2*time.Minute-10*time.Second), "Bash", map[string]any{"command": "herdr agent prompt w1:p3 '" + words + "'"})},
			"old/box":  {ownerText(1, in, "Please double-check the cron schedule on this box.")},
		}},
		senders: map[string]func(proto.SendersRequest) (proto.SendersResult, error){
			"mac": func(req proto.SendersRequest) (proto.SendersResult, error) {
				res := proto.SendersResult{Senders: []proto.SenderMatch{}, Stats: proto.SendersStats{Complete: true}}
				for _, l := range req.Lines {
					if senderCarriesAny(fromGoneLane, l.Windows) {
						res.Senders = append(res.Senders, proto.SenderMatch{Key: l.Key, Session: "gone-lane", Tool: "Bash", Pane: "w1:p2", DelayMS: 2000})
					}
				}
				return res, nil
			},
		},
	}).start(t)
	r := New(h)
	t.Cleanup(r.Close)
	call := func(args map[string]any) ownerResult {
		t.Helper()
		raw, _ := json.Marshal(args)
		out, err := r.Answer(context.Background(), raw)
		if err != nil {
			t.Fatal(err)
		}
		var res ownerResult
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := call(map[string]any{"since": "2026-11-20T00:00:00Z", "until": "2026-12-04T00:00:00Z", "sources": []string{ownerSourceAgent}, "limit": 1})
	if res.Counts[ownerSourceTyped] != 1 || res.Counts[ownerSourceAgent] != 2 || res.Counts[ownerSourceUnverified] != 1 || res.Total != 2 {
		t.Fatalf("counts %v total %d", res.Counts, res.Total)
	}
	if len(res.Messages) != 1 || res.Messages[0].Machine != "Mac" || res.Messages[0].Title != "Web" || res.NextCursor == "" ||
		res.Messages[0].Link != "https://persona.example/s/mac/web" {
		t.Fatalf("first page %+v next %q", res.Messages, res.NextCursor)
	}
	if strings.Join(res.Unread, "|") != "Studio: offline" {
		t.Fatalf("unread %q", res.Unread)
	}
	for _, s := range h.readList() {
		if s != "mac/web" && s != "mac/lane" && s != "old/box" {
			t.Fatalf("read %s", s)
		}
	}
	// Only the lines nothing read proves went to the disk, with the receiving session's pane.
	// The computers are asked side by side, so in no set order.
	disk := h.diskList()
	if len(disk) != 3 {
		t.Fatalf("asked the disk about %+v", disk)
	}
	for _, q := range disk {
		if q.Session == "web" && (q.Pane != "w1:p2" || q.Lookback != 1800) || q.Session != "web" && q.Session != "box" {
			t.Fatalf("asked the disk about %+v", disk)
		}
	}
	reads := len(h.readList())
	next := call(map[string]any{"since": "2026-11-20T00:00:00Z", "until": "2026-12-04T00:00:00Z", "sources": []string{ownerSourceAgent}, "limit": 1, "cursor": res.NextCursor})
	if len(next.Messages) != 1 || next.Messages[0].Text == res.Messages[0].Text || next.NextCursor != "" {
		t.Fatalf("second page %+v next %q", next.Messages, next.NextCursor)
	}
	if again := len(h.readList()); again != reads {
		t.Fatalf("the second page read the fleet again (%d reads, then %d)", reads, again)
	}
	byText := map[string]ownerRow{}
	for _, row := range call(map[string]any{"since": "2026-11-20T00:00:00Z", "until": "2026-12-04T00:00:00Z"}).Messages {
		byText[row.Text] = row
	}
	if row := byText[fromGoneLane]; row.Source != ownerSourceAgent || !strings.Contains(row.Why, "no longer listed") || !strings.Contains(row.Why, "w1:p2") {
		t.Errorf("the gone lane's line: %+v", row)
	}
	if row := byText["Please double-check the cron schedule on this box."]; row.Source != ownerSourceUnverified || !strings.Contains(row.Why, "older") {
		t.Errorf("the old box's line: %+v", row)
	}

	for _, bad := range []map[string]any{
		{"since": "2026-11-20"},
		{"since": "2026-11-20", "until": "2026-12-25"},
		{"since": "2026-11-20", "until": "2026-11-21", "sources": []string{"phone"}},
		{"since": "2026-11-20", "until": "2026-11-21", "machine": "nowhere"},
		{"since": "2026-11-20", "until": "2026-11-21", "agent_prefix": "("},
		{"since": "2026-11-20", "until": "2026-11-21", "extra": true},
	} {
		raw, _ := json.Marshal(bad)
		if _, err := r.Answer(context.Background(), raw); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}
