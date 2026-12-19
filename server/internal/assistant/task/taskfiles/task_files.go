package taskfiles

import (
	"context"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnread"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Task files (#10511): a task's Agent names the files it made for the user by their absolute paths in its final reply
// (prompts/agents/task_files.md), and the manager copies them from the Agent's computer to the computer of the
// conversation that hears of the task. The assistant then reads them with its own file tools and can give the user
// their paths, instead of the file's content being pasted into a reply that every hop clips: the task notice keeps
// 1500 characters of the reply, the receipt 600, triage 1500, and a paged message is cut at 24 KiB.
//
// The closeout's `artifact: file <path>` is accepted too (closeout.Example). A copy goes through the same node RPCs
// as the attachments in the other direction (internal/assistant/attachments): file.chunk reads it on the Agent's
// computer, with the node's path guard refusing credentials and iCloud, and file.upload dest=file writes it on the
// conversation's computer, where it is kept (not swept).

// Most is how many files one turn hands over; taskFileMostBytes is one file, taskFilesMostBytes all of them.
const (
	Most               = 5
	taskFileMostBytes  = proto.MaxFileUploadBytes
	taskFilesMostBytes = 100 << 20
)

// taskFileLine is a hand-over line in a reply: `file: /a/b`, or `文件：/a/b`.
// i18n-ignore: the marker matched in an Agent's reply (prompts/agents/task_files.md), not text anyone reads.
var taskFileLine = lazyre.New(`(?mi)^[ \t]*(?:file|文件)[ \t]*[:：][ \t]*(.+?)[ \t]*$`)

// taskFilePath is p as a file path to copy, or "": absolute or ~/, without the quotes or backticks a model likes to
// wrap it in.
func taskFilePath(p string) string {
	p = strings.Trim(strings.TrimSpace(p), "`'\"「」") // i18n-ignore: quote marks trimmed off a path in an Agent's reply
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "/") {
		return p
	}
	return ""
}

// Paths are the files reply hands over: its `file:` lines, then what its closeout names as `artifact: file`,
// distinct, at most Most, in the order it wrote them.
func Paths(reply string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p = taskFilePath(p); p == "" || seen[p] || len(out) >= Most {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, m := range taskFileLine.FindAllStringSubmatch(reply, -1) {
		add(m[1])
	}
	if _, arts, ok := closeout.Parse(reply); ok {
		for _, a := range arts {
			if a.Kind == "file" {
				add(a.Ref)
			}
		}
	}
	return out
}

// File is one file a task handed over: where the Agent had it, and where it is now on the computer of the conversation
// that hears of the task (Local "" when there was nothing to copy: the same computer, or a copy that failed, with Error
// saying why). A task's receipt lists the files of its turn (files); clients that do not know them ignore them.
//
// File is the root's taskFile, moved under its own name, under a name the root package can write. The record stays out
// of the contract package assistantwire, where its Error field would be a new weak name for the wire types ratchet
// (scripts/ci/wire_types_ratchet.py). It is an alias over an unexported struct because an exported struct here would be
// a new exported-field record for archguard's TestDomainLayers, which does not count an alias.
type File = taskFile

type taskFile struct {
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Local string `json:"local,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Error string `json:"error,omitempty"`
}

// Local is where the conversation finds file f: its copy, else the original (the same computer, or one that could not
// come).
func Local(f File) string {
	if f.Local != "" {
		return f.Local
	}
	return f.Path
}

// Prompt is f as a notice or a supervision message lists it (prompts/assistant/task_notice.md, supervise.md): where the
// conversation finds it, or why it did not come and where it stayed.
func Prompt(f File) prompts.TaskFile {
	if f.Local == "" && f.Error != "" {
		return prompts.TaskFile{Name: f.Name, Path: f.Path, Error: textfmt.Clip(f.Error, 160)}
	}
	return prompts.TaskFile{Name: f.Name, Path: Local(f)}
}

// Book is what each task handed over, by todo id. The copies themselves live on the conversation's computer;
// this is only what a notice, a receipt or a supervision message says about them.
type Book struct {
	mu    sync.Mutex
	files map[string][]File
}

// Now is task id's files, oldest first.
func (b *Book) Now(id string) []File {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]File(nil), b.files[id]...)
}

// Keep merges files into task id's list, replacing an entry with the same path: a copy replaces a failed
// entry, and a failure never replaces a copy.
func (b *Book) Keep(id string, files []File) []File {
	if id == "" || len(files) == 0 {
		return b.Now(id)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.files == nil {
		b.files = map[string][]File{}
	}
	cur := b.files[id]
	for _, f := range files {
		replaced := false
		for i := range cur {
			if cur[i].Path != f.Path {
				continue
			}
			if f.Local != "" || cur[i].Local == "" {
				cur[i] = f
			}
			replaced = true
			break
		}
		if !replaced {
			cur = append(cur, f)
		}
	}
	b.files[id] = cur
	return append([]File(nil), cur...)
}

// Prompts is files as a notice or a supervision message lists them.
func Prompts(files []File) []prompts.TaskFile {
	out := make([]prompts.TaskFile, 0, len(files))
	for _, f := range files {
		out = append(out, Prompt(f))
	}
	return out
}

// Receiver is the conversation told of task t's result: its supervisor's, the reporting conversation that opened
// it, the main conversation for a quiet one, else the one that opened it. It is the one whose computer the files are
// copied to.
func (c *Component) Receiver(ctx context.Context, t Task) string {
	if t.supervisor != "" {
		return t.supervisor
	}
	if c.host.Reporting(ctx, t.origin) {
		return t.origin
	}
	if t.quiet {
		if main := c.host.MainConversation(ctx); main != "" {
			return main
		}
	}
	return t.origin
}

// Deliver copies the files reply hands over from the Agent's computer (from) to the conversation's (to), and
// answers everything the task handed over so far. It never fails: a file that cannot come keeps its path and says why,
// and the task goes on. A task that names no file keeps what it already had.
func (c *Component) Deliver(ctx context.Context, t Task, from, to, reply string) []File {
	paths := Paths(reply)
	if len(paths) == 0 {
		return c.book.Now(t.id)
	}
	return c.book.Keep(t.id, c.copyTaskFiles(ctx, t, from, to, paths))
}

// copyTaskFiles copies paths (on from, the Agent's computer) to to (the conversation's), skipping the ones the task
// already handed over. Empty from or to, or one computer for both, copies nothing: those files are already where the
// conversation is.
func (c *Component) copyTaskFiles(ctx context.Context, t Task, from, to string, paths []string) []File {
	prior := c.book.Now(t.id)
	done := map[string]bool{}
	for _, f := range prior {
		if f.Error == "" { // a failed entry is tried again when a later turn names the file
			done[f.Path] = true
		}
	}
	same := from == "" || to == "" || c.host.SameMachine(from, to)
	home := c.host.MachineHome(from)
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	var out []File
	total := int64(0)
	for _, p := range paths {
		if done[p] || len(out) >= Most {
			continue
		}
		f := File{Name: path.Base(p), Path: p}
		if same {
			out = append(out, f)
			continue
		}
		src := p
		if home != "" {
			src = proto.ExpandHome(p, home)
		}
		name, data, err := c.host.ReadFile(cctx, from, src)
		if err != nil {
			f.Error = err.Error()
			out = append(out, f)
			continue
		}
		if len(data) > taskFileMostBytes || total+int64(len(data)) > taskFilesMostBytes {
			f.Error = fmt.Sprintf("over %d MB", taskFilesMostBytes>>20)
			out = append(out, f)
			continue
		}
		total += int64(len(data))
		at, err := c.host.UploadFile(cctx, to, name, data, proto.UploadDestFile)
		if err != nil && oldNodeUpload(err) {
			// A node from before dest=file: a terminal paste is what it knows, and swept after 7 days.
			at, err = c.host.UploadFile(cctx, to, name, data, proto.UploadDestTerminal)
		}
		if err != nil {
			f.Error = err.Error()
			out = append(out, f)
			continue
		}
		f.Name, f.Local, f.Size = name, at, int64(len(data))
		out = append(out, f)
		c.host.Logf("task %s: file %s copied from %s to %s", t.id, src, from, at)
	}
	return out
}

// oldNodeUpload: a node that does not know the upload destination (it was built before dest=file).
func oldNodeUpload(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "unknown upload destination")
}

// Answer is a turn's last assistant text whole: the page's text, or the item again when the node cut it
// (FullSize set) and session.item can give the whole one. A second read that fails keeps what the page had.
func (c *Component) Answer(ctx context.Context, machine, sid string, items []proto.Item, text string) string {
	var id string
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Role == "assistant" && it.Kind == proto.KindText && strings.TrimSpace(it.Text) != "" {
			if it.FullSize > 0 {
				id = it.ID
			}
			break
		}
	}
	if id == "" || sid == "" {
		return text
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var full proto.Item
	if err := c.host.Call(cctx, machine, "session.item", map[string]any{"session_id": sid, "item_id": id}, &full); err != nil ||
		full.FullSize > 0 || strings.TrimSpace(full.Text) == "" {
		return text
	}
	return turnread.ReplyText(full.Text, false)
}

// LastTurnAnswer is the latest turn's answer whole (lastTurn with the paged tail read again).
func (c *Component) LastTurnAnswer(ctx context.Context, machine, sid string) string {
	items, ok := c.host.LastTurnItems(ctx, machine, sid)
	if !ok {
		return ""
	}
	_, answer := turnread.Exchange(items)
	return c.Answer(ctx, machine, sid, items, answer)
}
