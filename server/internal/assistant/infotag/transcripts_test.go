package infotag

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// transcripts are the conversations' transcripts as files in the format Claude Code writes, served the way a node
// answers session.items (internal/node's node.go): turns by transcript.File's PageTurns (the node's own counting of
// prompts, which skips the ones Persona injected, at most 10 turns and 2000 items), and otherwise its latest page
// (limit). The tagging reads them as it reads a node.
type transcripts struct {
	t     *testing.T
	dir   string
	mu    sync.Mutex
	files map[string]*transcript.File
	n     int
}

func newTranscripts(t *testing.T) *transcripts {
	return &transcripts{t: t, dir: t.TempDir(), files: map[string]*transcript.File{}}
}

// turn is what a turn says: who started it (kind: "" for the owner, else the proto.Source* of Persona's automation
// that did, with title for a notice), what they said and the reply.
type turn struct {
	kind, title, ask, reply string
}

func ownerTurn(ask, reply string) turn { return turn{ask: ask, reply: reply} }

// autoTurn is a turn Persona's automation of kind started, written as a relay writes it (prompts.RelayMessageText); a
// notice is Persona's own.
func autoTurn(kind, ask, reply string) turn {
	title := ""
	if kind == proto.SourceNotice {
		title = "Persona"
	}
	return turn{kind: kind, title: title, ask: ask, reply: reply}
}

// write appends the turn to sid's transcript.
func (x *transcripts) write(sid string, tn turn) {
	x.t.Helper()
	ask := tn.ask
	if tn.kind != "" {
		ask = prompts.RelayMessageText(tn.ask, &proto.MessageSource{Kind: tn.kind, Title: tn.title}, "relay-"+strconv.Itoa(x.n))
	}
	x.user(sid, ask)
	if tn.reply != "" {
		x.assistant(sid, tn.reply)
	}
}

func (x *transcripts) user(sid, text string) {
	x.line(sid, fmt.Sprintf(`{"type":"user","uuid":"u%d","message":{"role":"user","content":%s}}`, x.next(), quote(text)))
}

func (x *transcripts) assistant(sid, text string) {
	x.line(sid, fmt.Sprintf(`{"type":"assistant","uuid":"a%d","message":{"role":"assistant","content":[{"type":"text","text":%s}]}}`, x.next(), quote(text)))
}

func (x *transcripts) next() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.n++
	return x.n
}

func quote(text string) string {
	b, _ := json.Marshal(text)
	return string(b)
}

func (x *transcripts) line(sid, line string) {
	x.t.Helper()
	x.mu.Lock()
	defer x.mu.Unlock()
	f := x.fileLocked(sid)
	out, err := os.OpenFile(f.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		x.t.Fatal(err)
	}
	if _, err := out.WriteString(line + "\n"); err != nil {
		x.t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		x.t.Fatal(err)
	}
	if _, err := f.Refresh(); err != nil {
		x.t.Fatal(err)
	}
}

func (x *transcripts) fileLocked(sid string) *transcript.File {
	f := x.files[sid]
	if f == nil {
		f = transcript.NewFile(filepath.Join(x.dir, sid+".jsonl"))
		x.files[sid] = f
	}
	return f
}

// handle answers session.items as a node does.
func (x *transcripts) handle(_ context.Context, _, method string, params any) (any, error) {
	if method != assistantwire.DeviceSessionItems {
		return nil, assistantwire.ErrNoDevice
	}
	p, _ := params.(map[string]any)
	sid, _ := p["session_id"].(string)
	x.mu.Lock()
	f, ok := x.files[sid]
	x.mu.Unlock()
	if !ok {
		return map[string]any{"items": []proto.Item{}}, nil
	}
	before, _ := intParam(p, "before_seq")
	if turns, _ := intParam(p, "turns"); turns > 0 {
		page, more, _ := f.PageTurns(before, min(turns, 10), 2000)
		return map[string]any{"items": page, "has_more": more}, nil
	}
	limit, _ := intParam(p, "limit")
	if limit <= 0 || limit > 500 {
		limit = 80
	}
	page, more, _ := f.Page(before, limit)
	return map[string]any{"items": page, "has_more": more}, nil
}

func intParam(p map[string]any, key string) (int, bool) {
	switch v := p[key].(type) {
	case int:
		return v, true
	case float64:
		return int(v), true
	}
	return 0, false
}

// The transcripts page as the node does: a prompt Persona injected (its task notice) is no turn of its own for
// turns: n, and a relay keeps its source.
func TestTranscriptsPageAsTheNodeDoes(t *testing.T) {
	x := newTranscripts(t)
	x.write("c", ownerTurn("Plan the week.", "Here is the plan."))
	x.write("c", autoTurn(proto.SourceSupervision, "Check the task.", "Checked."))
	x.user("c", "🔔 任务「bank invoice payment」做完了\n这是 Persona 的任务通知") // i18n-ignore: the task notice Persona injects
	x.assistant("c", "Noted.")
	call := func(params map[string]any) []proto.Item {
		params["session_id"] = "c"
		res, err := x.handle(t.Context(), machine, assistantwire.DeviceSessionItems, params)
		if err != nil {
			t.Fatal(err)
		}
		return res.(map[string]any)["items"].([]proto.Item)
	}
	all := call(map[string]any{"limit": 80})
	if len(all) != 6 || all[0].Seq < 1 || all[5].Text != "Noted." {
		t.Fatalf("the latest page: %+v", all)
	}
	page := call(map[string]any{"turns": 1})
	if len(page) != 4 || prompts.ItemSource(page[0]) == nil || prompts.ItemSource(page[0]).Kind != proto.SourceSupervision {
		t.Fatalf("turns 1 must reach back past the injected prompt to the relay's: %d items, the first from %+v", len(page), prompts.ItemSource(page[0]))
	}
}
