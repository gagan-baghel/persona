package taskfiles

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// op is one call the fake Host took, with everything it was given. A read, an upload and a node call also say whether
// their context was still live, and its deadline from then, rounded up to five seconds (0 without one).
type op struct {
	Kind    string
	Machine string
	Args    []string
	Data    []byte
	Params  any
	Live    bool
	Bound   time.Duration
}

// fakeHost answers from its fields and records every call it takes, in order.
type fakeHost struct {
	mu  sync.Mutex
	ops []op

	reporting map[string]bool         // conversation -> a reporting one
	main      string                  // the settings' main conversation
	computers map[string]string       // id -> the computer it names; an id not here is its own
	homes     map[string]string       // computer id -> home directory
	files     map[string][]byte       // "machine:path" -> the file's bytes
	uploadErr map[string]error        // upload destination -> its error
	nameErr   map[string]error        // a file's name -> its upload's error, at any destination
	turns     map[string][]proto.Item // "machine/session" -> the latest turn's items
	full      map[string]proto.Item   // "session/item" -> what session.item answers
	callErr   error                   // what every node call fails with
}

func (h *fakeHost) record(o op) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ops = append(h.ops, o)
}

// take is what the fake recorded since the last take.
func (h *fakeHost) take() []op {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.ops
	h.ops = nil
	return out
}

// bounded is whether ctx is live, and its deadline from now rounded up to five seconds, so that a slow runner still
// reads a 90-second bound as 90 seconds.
func bounded(ctx context.Context) (bool, time.Duration) {
	d, ok := ctx.Deadline()
	if !ok {
		return ctx.Err() == nil, 0
	}
	return ctx.Err() == nil, time.Duration(math.Ceil(time.Until(d).Seconds()/5)) * 5 * time.Second
}

func (h *fakeHost) Call(ctx context.Context, device, method string, params, out any) error {
	live, bound := bounded(ctx)
	h.record(op{Kind: "call", Machine: device, Args: []string{method}, Params: params, Live: live, Bound: bound})
	if h.callErr != nil {
		return h.callErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p, _ := params.(map[string]any)
	full, ok := h.full[fmt.Sprint(p["session_id"])+"/"+fmt.Sprint(p["item_id"])]
	if !ok {
		return errors.New("no such item")
	}
	*out.(*proto.Item) = full
	return nil
}

func (h *fakeHost) Logf(format string, args ...any) {
	h.record(op{Kind: "log", Args: []string{fmt.Sprintf(format, args...)}})
}

func (h *fakeHost) Reporting(_ context.Context, sid string) bool {
	h.record(op{Kind: "reporting", Args: []string{sid}})
	return h.reporting[sid]
}

func (h *fakeHost) MainConversation(context.Context) string {
	h.record(op{Kind: "main"})
	return h.main
}

func (h *fakeHost) computer(id string) string {
	if c, ok := h.computers[id]; ok {
		return c
	}
	return id
}

func (h *fakeHost) SameMachine(a, b string) bool {
	h.record(op{Kind: "same", Args: []string{a, b}})
	return h.computer(a) == h.computer(b)
}

func (h *fakeHost) MachineHome(id string) string {
	h.record(op{Kind: "home", Machine: id})
	return h.homes[id]
}

func (h *fakeHost) ReadFile(ctx context.Context, machine, p string) (string, []byte, error) {
	live, bound := bounded(ctx)
	h.record(op{Kind: "read", Machine: machine, Args: []string{p}, Live: live, Bound: bound})
	data, ok := h.files[machine+":"+p]
	if !ok {
		return "", nil, errors.New("no such file: " + p)
	}
	return "n-" + path.Base(p), data, nil
}

func (h *fakeHost) UploadFile(ctx context.Context, machine, name string, data []byte, dest string) (string, error) {
	live, bound := bounded(ctx)
	h.record(op{Kind: "upload", Machine: machine, Args: []string{name, dest}, Data: data, Live: live, Bound: bound})
	if err := h.uploadErr[dest]; err != nil {
		return "", err
	}
	if err := h.nameErr[name]; err != nil {
		return "", err
	}
	return "/up/" + dest + "/" + name, nil
}

func (h *fakeHost) LastTurnItems(_ context.Context, machine, sid string) ([]proto.Item, bool) {
	h.record(op{Kind: "items", Machine: machine, Args: []string{sid}})
	items, ok := h.turns[machine+"/"+sid]
	return items, ok
}

var _ Host = (*fakeHost)(nil)

// same fails t unless got is want, whole.
func same[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

// copied is a read and an upload of file p (on from, as src) to computer to, with the copy's bounds, and the log
// line of a copy that came.
func copied(from, src, to string, data []byte, at string) []op {
	name := "n-" + path.Base(src)
	return []op{
		{Kind: "read", Machine: from, Args: []string{src}, Live: true, Bound: 90 * time.Second},
		{Kind: "upload", Machine: to, Args: []string{name, proto.UploadDestFile}, Data: data, Live: true, Bound: 90 * time.Second},
		{Kind: "log", Args: []string{fmt.Sprintf("task todo_1: file %s copied from %s to %s", src, from, at)}},
	}
}

func TestPaths(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
		want  []string
	}{
		{"none", "Done, nothing to hand over.", nil},
		{"lines, then the closeout's files, each once, in the order written",
			"做完了。\nfile: /tmp/report.md\n文件：`~/manual.pdf`\nfile: relative.txt\nfile: /tmp/report.md\n" +
				"  File\t:\t\"/tmp/chart.png\"  \nsee file: /tmp/inline.md\n" +
				"<closeout status=\"done\" merged=\"n/a\" deployed=\"n/a\">\nartifact: url https://example.com/x\n" +
				"artifact: file /tmp/report.md\nartifact: file /tmp/extra.zip\n</closeout>",
			[]string{"/tmp/report.md", "~/manual.pdf", "/tmp/chart.png", "/tmp/extra.zip"}},
		{"both markers, both colons, and the quotes a model wraps a path in",
			"文件:/tmp/zh-ascii.md\nfile：「/tmp/fullwidth.md」\nfile: '/tmp/single.md'\nfile: ~\nfile: ~/\n",
			[]string{"/tmp/zh-ascii.md", "/tmp/fullwidth.md", "/tmp/single.md", "~/"}},
		{"at most Most, the closeout's after the lines",
			"file: /a\nfile: /b\nfile: /c\nfile: /d\nfile: /e\nfile: /f\n" +
				"<closeout status=\"done\" merged=\"n/a\" deployed=\"n/a\">\nartifact: file /g\n</closeout>",
			[]string{"/a", "/b", "/c", "/d", "/e"}},
		{"a closeout's files fill what the lines left",
			"file: /a\nfile: /b\nfile: /c\nfile: /d\n" +
				"<closeout status=\"done\" merged=\"n/a\" deployed=\"n/a\">\nartifact: file /e\nartifact: file /f\n</closeout>",
			[]string{"/a", "/b", "/c", "/d", "/e"}},
	} {
		t.Run(tc.name, func(t *testing.T) { same(t, "paths", Paths(tc.reply), tc.want) })
	}
	if Most != 5 {
		t.Fatalf("Most = %d: the task prompt (prompts/agents/task_files.md) asks for at most 5", Most)
	}
}

func TestLocalAndPrompt(t *testing.T) {
	long := strings.Repeat("x", 200)
	for _, tc := range []struct {
		f      File
		local  string
		prompt prompts.TaskFile
	}{
		{File{Name: "manual.md", Path: "/home/me/manual.md", Local: "/x/manual.md", Size: 9},
			"/x/manual.md", prompts.TaskFile{Name: "manual.md", Path: "/x/manual.md"}},
		{File{Name: "a.md", Path: "/home/me/a.md"},
			"/home/me/a.md", prompts.TaskFile{Name: "a.md", Path: "/home/me/a.md"}},
		{File{Name: "b.zip", Path: "/home/me/b.zip", Error: "over 100 MB"},
			"/home/me/b.zip", prompts.TaskFile{Name: "b.zip", Path: "/home/me/b.zip", Error: "over 100 MB"}},
		{File{Name: "c.md", Path: "/home/me/c.md", Local: "/x/c.md", Error: "an earlier try"},
			"/x/c.md", prompts.TaskFile{Name: "c.md", Path: "/x/c.md"}},
		{File{Name: "d.md", Path: "/home/me/d.md", Error: long},
			"/home/me/d.md", prompts.TaskFile{Name: "d.md", Path: "/home/me/d.md", Error: textfmt.Clip(long, 160)}},
	} {
		same(t, "local of "+tc.f.Name, Local(tc.f), tc.local)
		same(t, "prompt of "+tc.f.Name, Prompt(tc.f), tc.prompt)
	}
	if got := textfmt.Clip(long, 160); got == long {
		t.Fatalf("a 200-rune error is not clipped: %q", got)
	}
	files := []File{{Name: "b", Path: "/b", Error: "gone"}, {Name: "a", Path: "/a", Local: "/x/a"}}
	same(t, "prompts", Prompts(files), []prompts.TaskFile{{Name: "b", Path: "/b", Error: "gone"}, {Name: "a", Path: "/x/a"}})
	same(t, "prompts of none", Prompts(nil), []prompts.TaskFile{})
}

func TestBookKeepsWhatEachTaskHandedOver(t *testing.T) {
	var b Book
	same(t, "an unknown task", b.Now("t"), []File(nil))
	same(t, "a keep without a task", b.Keep("", []File{{Name: "a", Path: "/a"}}), []File(nil))
	same(t, "after a keep without a task", b.Now(""), []File(nil))

	got := b.Keep("t", []File{{Name: "a", Path: "/a", Error: "no node"}, {Name: "b", Path: "/b", Local: "/x/b"}})
	want := []File{{Name: "a", Path: "/a", Error: "no node"}, {Name: "b", Path: "/b", Local: "/x/b"}}
	same(t, "first keep", got, want)

	// A copy replaces a failed entry, a failure never replaces a copy, and a new path comes last.
	got = b.Keep("t", []File{{Name: "a2", Path: "/a", Local: "/x/a", Size: 3}, {Name: "b", Path: "/b", Error: "gone"},
		{Name: "d", Path: "/d"}})
	want = []File{{Name: "a2", Path: "/a", Local: "/x/a", Size: 3}, {Name: "b", Path: "/b", Local: "/x/b"},
		{Name: "d", Path: "/d"}}
	same(t, "second keep", got, want)

	// A later copy replaces an earlier one, and a failure replaces an entry that has no copy.
	got = b.Keep("t", []File{{Name: "b", Path: "/b", Local: "/x/b2"}, {Name: "d", Path: "/d", Error: "over"}})
	want = []File{{Name: "a2", Path: "/a", Local: "/x/a", Size: 3}, {Name: "b", Path: "/b", Local: "/x/b2"},
		{Name: "d", Path: "/d", Error: "over"}}
	same(t, "third keep", got, want)

	same(t, "a keep of nothing", b.Keep("t", nil), want)
	same(t, "now", b.Now("t"), want)

	// The answers are copies: changing one changes nothing kept.
	got[0].Name = "changed"
	b.Now("t")[1].Name = "changed"
	same(t, "after the answers changed", b.Now("t"), want)
	same(t, "another task", b.Now("u"), []File(nil))
}

// The one book is kept and read by every task's turn that ends, each on its own goroutine. A keep or a read without the
// book's lock fails here under -race, and in most runs without it too, when Go notices a map written while it is read.
func TestBookIsSharedByTurnsThatEndAtOnce(t *testing.T) {
	var b Book
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			p := fmt.Sprintf("/f%02d", i)
			for range 200 {
				b.Keep(fmt.Sprintf("t%d", i%2), []File{{Name: p, Path: p}})
				b.Now(fmt.Sprintf("t%d", i%2))
			}
		})
	}
	wg.Wait()
	for task := range 2 {
		var want []File
		for i := task; i < 16; i += 2 {
			p := fmt.Sprintf("/f%02d", i)
			want = append(want, File{Name: p, Path: p})
		}
		got := b.Now(fmt.Sprintf("t%d", task))
		slices.SortFunc(got, func(x, y File) int { return strings.Compare(x.Path, y.Path) })
		same(t, fmt.Sprintf("files of t%d", task), got, want)
	}
}

func TestReceiverIsWhoHearsOfTheTask(t *testing.T) {
	for _, tc := range []struct {
		name      string
		task      Task
		reporting map[string]bool
		main      string
		want      string
		ops       []op
	}{
		{"its supervisor's, read first", NewTask("t", "conv1", "sup", true), map[string]bool{"conv1": true}, "main", "sup", nil},
		{"the reporting conversation that opened it", NewTask("t", "conv1", "", true), map[string]bool{"conv1": true}, "main",
			"conv1", []op{{Kind: "reporting", Args: []string{"conv1"}}}},
		{"the main conversation for a quiet one", NewTask("t", "conv1", "", true), nil, "main", "main",
			[]op{{Kind: "reporting", Args: []string{"conv1"}}, {Kind: "main"}}},
		{"the one that opened a quiet one without a main conversation", NewTask("t", "conv1", "", true), nil, "", "conv1",
			[]op{{Kind: "reporting", Args: []string{"conv1"}}, {Kind: "main"}}},
		{"the one that opened it, without the settings", NewTask("t", "conv1", "", false), nil, "main", "conv1",
			[]op{{Kind: "reporting", Args: []string{"conv1"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{reporting: tc.reporting, main: tc.main}
			same(t, "receiver", New(h, &Book{}).Receiver(t.Context(), tc.task), tc.want)
			same(t, "host calls", h.take(), tc.ops)
		})
	}
}

func TestDeliverCopiesWhatTheReplyNames(t *testing.T) {
	a, b, c := []byte("# a\n"), []byte{0x89, 'P', 'N', 'G'}, []byte("c")
	h := &fakeHost{homes: map[string]string{"box": "/home/me"},
		files: map[string][]byte{"box:/home/me/a.md": a, "box:/abs/b.png": b, "box:/abs/c.md": c}}
	book := &Book{}
	tf := New(h, book)
	task := NewTask("todo_1", "conv1", "", false)

	// The copy outlives the caller: a context that has ended still copies, bounded by its own 90 seconds.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := tf.Deliver(ctx, task, "box", "server", "Here:\nfile: ~/a.md\nfile: /abs/b.png\n")
	want := []File{
		{Name: "n-a.md", Path: "~/a.md", Local: "/up/file/n-a.md", Size: int64(len(a))},
		{Name: "n-b.png", Path: "/abs/b.png", Local: "/up/file/n-b.png", Size: int64(len(b))},
	}
	same(t, "files", got, want)
	ops := []op{{Kind: "same", Args: []string{"box", "server"}}, {Kind: "home", Machine: "box"}}
	ops = append(ops, copied("box", "/home/me/a.md", "server", a, "/up/file/n-a.md")...)
	ops = append(ops, copied("box", "/abs/b.png", "server", b, "/up/file/n-b.png")...)
	same(t, "host calls", h.take(), ops)
	same(t, "the book", book.Now("todo_1"), want)

	// A later turn that names a file again does not copy it again, and answers everything handed over so far.
	got = tf.Deliver(t.Context(), task, "box", "server", "file: /abs/b.png\nfile: /abs/c.md\n")
	want = append(want, File{Name: "n-c.md", Path: "/abs/c.md", Local: "/up/file/n-c.md", Size: 1})
	same(t, "files of the second turn", got, want)
	ops = []op{{Kind: "same", Args: []string{"box", "server"}}, {Kind: "home", Machine: "box"}}
	ops = append(ops, copied("box", "/abs/c.md", "server", c, "/up/file/n-c.md")...)
	same(t, "host calls of the second turn", h.take(), ops)

	// A turn that names no file keeps what the task had, and asks nothing.
	same(t, "files of a turn without files", tf.Deliver(t.Context(), task, "box", "server", "All done."), want)
	same(t, "host calls of a turn without files", h.take(), []op(nil))
	same(t, "another task", tf.Deliver(t.Context(), NewTask("todo_2", "conv1", "", false), "box", "server", "ok"),
		[]File(nil))
	same(t, "host calls for another task", h.take(), []op(nil))
}

func TestDeliverCopiesNothingWhereTheFilesAlreadyAre(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, to string
		ops      []op
	}{
		{"one computer by two ids", "box", "box-alias",
			[]op{{Kind: "same", Args: []string{"box", "box-alias"}}, {Kind: "home", Machine: "box"}}},
		{"no Agent's computer", "", "server", []op{{Kind: "home", Machine: ""}}},
		{"no conversation's computer", "box", "", []op{{Kind: "home", Machine: "box"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{computers: map[string]string{"box-alias": "box"}, homes: map[string]string{"box": "/home/me"},
				files: map[string][]byte{"box:/home/me/a.md": []byte("a")}}
			got := New(h, &Book{}).Deliver(t.Context(), NewTask("todo_1", "conv1", "", false), tc.from, tc.to,
				"file: ~/a.md\nfile: /tmp/b.md\n")
			same(t, "files", got, []File{{Name: "a.md", Path: "~/a.md"}, {Name: "b.md", Path: "/tmp/b.md"}})
			same(t, "host calls", h.take(), tc.ops)
		})
	}
}

func TestDeliverSaysWhyAFileDidNotCome(t *testing.T) {
	data := []byte("x")
	h := &fakeHost{files: map[string][]byte{"box:/a.md": data, "box:/b.md": data},
		uploadErr: map[string]error{proto.UploadDestFile: errors.New("disk full")}}
	book := &Book{}
	tf := New(h, book)
	task := NewTask("todo_1", "conv1", "", false)

	// No home known: a path is read as the reply wrote it.
	got := tf.Deliver(t.Context(), task, "box", "server", "file: /gone.md\nfile: /a.md\nfile: ~/c.md\n")
	want := []File{
		{Name: "gone.md", Path: "/gone.md", Error: "no such file: /gone.md"},
		{Name: "a.md", Path: "/a.md", Error: "disk full"},
		{Name: "c.md", Path: "~/c.md", Error: "no such file: ~/c.md"},
	}
	same(t, "files", got, want)
	same(t, "host calls", h.take(), []op{
		{Kind: "same", Args: []string{"box", "server"}}, {Kind: "home", Machine: "box"},
		{Kind: "read", Machine: "box", Args: []string{"/gone.md"}, Live: true, Bound: 90 * time.Second},
		{Kind: "read", Machine: "box", Args: []string{"/a.md"}, Live: true, Bound: 90 * time.Second},
		{Kind: "upload", Machine: "server", Args: []string{"n-a.md", proto.UploadDestFile}, Data: data, Live: true, Bound: 90 * time.Second},
		{Kind: "read", Machine: "box", Args: []string{"~/c.md"}, Live: true, Bound: 90 * time.Second},
	})

	// A failed entry is tried again when a later turn names the file, and its copy takes the entry's place.
	h.uploadErr = nil
	got = tf.Deliver(t.Context(), task, "box", "server", "file: /a.md\n")
	want[1] = File{Name: "n-a.md", Path: "/a.md", Local: "/up/file/n-a.md", Size: 1}
	same(t, "files after a later turn", got, want)
	same(t, "host calls of the later turn", h.take(), append([]op{{Kind: "same", Args: []string{"box", "server"}},
		{Kind: "home", Machine: "box"}}, copied("box", "/a.md", "server", data, "/up/file/n-a.md")...))
}

func TestDeliverToAnOldNodePastesIntoTheTerminal(t *testing.T) {
	data := []byte("a")
	h := &fakeHost{files: map[string][]byte{"box:/a.md": data},
		uploadErr: map[string]error{proto.UploadDestFile: errors.New(`Unknown upload destination "file"`)}}
	got := New(h, &Book{}).Deliver(t.Context(), NewTask("todo_1", "conv1", "", false), "box", "server", "file: /a.md")
	same(t, "files", got, []File{{Name: "n-a.md", Path: "/a.md", Local: "/up/terminal/n-a.md", Size: 1}})
	same(t, "host calls", h.take(), []op{
		{Kind: "same", Args: []string{"box", "server"}}, {Kind: "home", Machine: "box"},
		{Kind: "read", Machine: "box", Args: []string{"/a.md"}, Live: true, Bound: 90 * time.Second},
		{Kind: "upload", Machine: "server", Args: []string{"n-a.md", proto.UploadDestFile}, Data: data, Live: true, Bound: 90 * time.Second},
		{Kind: "upload", Machine: "server", Args: []string{"n-a.md", proto.UploadDestTerminal}, Data: data, Live: true, Bound: 90 * time.Second},
		{Kind: "log", Args: []string{"task todo_1: file /a.md copied from box to /up/terminal/n-a.md"}},
	})
}

func TestDeliverKeepsToTheSizeLimits(t *testing.T) {
	big := make([]byte, taskFileMostBytes+1)
	most := big[:taskFileMostBytes] // one file at the limit, read three times
	h := &fakeHost{files: map[string][]byte{"box:/big": big, "box:/one": most, "box:/two": most, "box:/three": most}}
	got := New(h, &Book{}).Deliver(t.Context(), NewTask("todo_1", "conv1", "", false), "box", "server",
		"file: /big\nfile: /one\nfile: /two\nfile: /three\n")
	over := fmt.Sprintf("over %d MB", taskFilesMostBytes>>20)
	same(t, "files", got, []File{
		{Name: "big", Path: "/big", Error: over},
		{Name: "n-one", Path: "/one", Local: "/up/file/n-one", Size: taskFileMostBytes},
		{Name: "n-two", Path: "/two", Local: "/up/file/n-two", Size: taskFileMostBytes},
		{Name: "three", Path: "/three", Error: over},
	})
	if over != "over 100 MB" {
		t.Fatalf("the limit's words: %q", over)
	}
	ops := []op{{Kind: "same", Args: []string{"box", "server"}}, {Kind: "home", Machine: "box"},
		{Kind: "read", Machine: "box", Args: []string{"/big"}, Live: true, Bound: 90 * time.Second}}
	ops = append(ops, copied("box", "/one", "server", most, "/up/file/n-one")...)
	ops = append(ops, copied("box", "/two", "server", most, "/up/file/n-two")...)
	ops = append(ops, op{Kind: "read", Machine: "box", Args: []string{"/three"}, Live: true, Bound: 90 * time.Second})
	same(t, "host calls", h.take(), ops)

	// A file whose upload failed still counts toward the turn's limit: the rest fits only without it.
	rest := make([]byte, taskFilesMostBytes-taskFileMostBytes)
	h = &fakeHost{files: map[string][]byte{"box:/one": most, "box:/two": most, "box:/rest": rest},
		nameErr: map[string]error{"n-one": errors.New("disk full")}}
	got = New(h, &Book{}).Deliver(t.Context(), NewTask("todo_1", "conv1", "", false), "box", "server",
		"file: /one\nfile: /two\nfile: /rest\n")
	same(t, "files after a failed upload", got, []File{
		{Name: "one", Path: "/one", Error: "disk full"},
		{Name: "n-two", Path: "/two", Local: "/up/file/n-two", Size: taskFileMostBytes},
		{Name: "rest", Path: "/rest", Error: over},
	})
	ops = []op{{Kind: "same", Args: []string{"box", "server"}}, {Kind: "home", Machine: "box"},
		{Kind: "read", Machine: "box", Args: []string{"/one"}, Live: true, Bound: 90 * time.Second},
		{Kind: "upload", Machine: "server", Args: []string{"n-one", proto.UploadDestFile}, Data: most, Live: true, Bound: 90 * time.Second}}
	ops = append(ops, copied("box", "/two", "server", most, "/up/file/n-two")...)
	ops = append(ops, op{Kind: "read", Machine: "box", Args: []string{"/rest"}, Live: true, Bound: 90 * time.Second})
	same(t, "host calls after a failed upload", h.take(), ops)
}

func TestAnswerReadsAClippedReplyAgain(t *testing.T) {
	items := []proto.Item{
		{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Do it"},
		{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "First part", FullSize: 900},
		{ID: "a2", Role: "assistant", Kind: proto.KindText, Text: "The page's text", FullSize: 4000},
		{ID: "a3", Role: "assistant", Kind: proto.KindText, Text: "  "},
		{ID: "t1", Role: "assistant", Kind: proto.KindToolUse, Text: "a tool"},
	}
	reread := op{Kind: "call", Machine: "box", Args: []string{"session.item"},
		Params: map[string]any{"session_id": "s1", "item_id": "a2"}, Live: true, Bound: 5 * time.Second}
	report := "Done.\n\n### Persona work report\nstatus: done\n"
	for _, tc := range []struct {
		name    string
		items   []proto.Item
		sid     string
		full    map[string]proto.Item
		callErr error
		want    string
		ops     []op
	}{
		{"the whole item", items, "s1", map[string]proto.Item{"s1/a2": {ID: "a2", Text: "  The whole text  "}}, nil,
			"The whole text", []op{reread}},
		{"a report keeps its text as it is", items, "s1", map[string]proto.Item{"s1/a2": {ID: "a2", Text: report}}, nil,
			report, []op{reread}},
		{"a read that fails", items, "s1", nil, errors.New("offline"), "page", []op{reread}},
		{"an item cut again", items, "s1", map[string]proto.Item{"s1/a2": {ID: "a2", Text: "more", FullSize: 4000}}, nil,
			"page", []op{reread}},
		{"an empty item", items, "s1", map[string]proto.Item{"s1/a2": {ID: "a2", Text: " \n"}}, nil, "page", []op{reread}},
		{"no session", items, "", nil, nil, "page", nil},
		{"a last reply the node did not cut", append(items[:2:2], proto.Item{ID: "a9", Role: "assistant",
			Kind: proto.KindText, Text: "whole"}), "s1", nil, nil, "page", nil},
		{"the user's text after the reply", append(items[:3:3], proto.Item{ID: "u2", Role: "user",
			Kind: proto.KindText, Text: "And then?"}), "s1",
			map[string]proto.Item{"s1/a2": {ID: "a2", Text: "The whole text"}}, nil, "The whole text", []op{reread}},
		{"no reply", items[:1], "s1", nil, nil, "page", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{full: tc.full, callErr: tc.callErr}
			same(t, "answer", New(h, &Book{}).Answer(t.Context(), "box", tc.sid, tc.items, "page"), tc.want)
			same(t, "host calls", h.take(), tc.ops)
		})
	}

	// A caller that has ended ends the second read too, and the page's text is the answer.
	h := &fakeHost{full: map[string]proto.Item{"s1/a2": {ID: "a2", Text: "The whole text"}}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	same(t, "answer for an ended caller", New(h, &Book{}).Answer(ctx, "box", "s1", items, "page"), "page")
	ended := reread
	ended.Live = false
	same(t, "host calls for an ended caller", h.take(), []op{ended})
}

func TestLastTurnAnswer(t *testing.T) {
	h := &fakeHost{turns: map[string][]proto.Item{
		"box/s1": {{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Do it"},
			{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: " cut ", FullSize: 4000}},
		"box/s2": {{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: " short answer "}},
	}, full: map[string]proto.Item{"s1/a1": {ID: "a1", Text: "the whole answer"}}}
	tf := New(h, &Book{})
	same(t, "a cut answer", tf.LastTurnAnswer(t.Context(), "box", "s1"), "the whole answer")
	same(t, "host calls of a cut answer", h.take(), []op{{Kind: "items", Machine: "box", Args: []string{"s1"}},
		{Kind: "call", Machine: "box", Args: []string{"session.item"}, Params: map[string]any{"session_id": "s1", "item_id": "a1"},
			Live: true, Bound: 5 * time.Second}})
	same(t, "a whole answer", tf.LastTurnAnswer(t.Context(), "box", "s2"), "short answer")
	same(t, "host calls of a whole answer", h.take(), []op{{Kind: "items", Machine: "box", Args: []string{"s2"}}})
	same(t, "an unreadable turn", tf.LastTurnAnswer(t.Context(), "box", "s3"), "")
	same(t, "host calls of an unreadable turn", h.take(), []op{{Kind: "items", Machine: "box", Args: []string{"s3"}}})
}
