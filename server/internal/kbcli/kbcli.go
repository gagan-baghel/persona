// Package kbcli implements `personad kb put-doc`: the official, credential-free command for local scripts and
// cross-direction automation to write a controlled knowledge-base document as the owner.
//
// The command builds a kbwire.DocWrite from flags or a structured --input-json feed and sends it over the node's
// local socket (nodeclient.KBPutDocKind). The resident node forwards the call on its authenticated link to the
// manager's knowledge module, which runs kb.Engine.PutUserDoc (writer "user"): the same SHA-256 idempotency,
// revision increments, project existence checks, sensitive-category forcing and cross-writer refusal as the HTTP
// route PUT /api/v1/kb/docs/{id}/content with a full role (#19192). The command never reads hub.json or a token;
// the node's paired link is the authenticated identity, exactly as for `personad notify` and `personad ask`.
//
// The package is a thin command client: flag parsing, payload assembly, exit codes and output, with every effect
// (the node-socket dialer, file reads, the stdio streams) injected through the unexported runner and parameters.
// It holds no domain concept; the kb.put_doc contract lives in internal/kbwire and internal/kb, so the domain
// layer guard classifies it as a library rather than an effectful application package.
//
//persona:layer library
package kbcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// Exit codes, aligned with the other script-facing CLIs (toolcli/scriptcli).
const (
	exitOK          = 0
	exitFailed      = 1 // the node, hub or knowledge base rejected the write (authorization, conflict, bad state)
	exitUsage       = 2 // the command line or the local payload is wrong
	exitUnavailable = 3 // the local node, the hub link or the knowledge base cannot be reached
	exitInterrupted = 130
)

// callTimeout bounds one write through the node and the manager. The engine write is local; the margin covers a
// busy search-index rebuild and a hub/node reconnect. A variable so tests can shorten it if needed.
var callTimeout = 5 * time.Minute

// kbPutDocReply is the one-line JSON answer from the local node's kb put-doc handler (the node package's
// kbPutDocSockReply shape). Result is the manager's kbwire.DocWriteResult JSON when OK. It is unexported: the
// socket line is a local DTO, and this new application package adds no exported record to the domain ratchets.
type kbPutDocReply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Code   string          `json:"code,omitempty"`
}

// putDocNode sends one request line to the local node and decodes its envelope. A transport failure is returned
// (wrapping nodeclient.ErrNoNode when nothing listens); a failure the node or manager reported is carried in the
// reply. An older node answering the legacy {"error":"unknown kind"} line (no "ok") becomes an unavailable reply.
func putDocNode(ctx context.Context, dial nodeclient.Dialer, doc json.RawMessage) (kbPutDocReply, error) {
	line, err := dial(ctx, nodeclient.Request{Kind: nodeclient.KBPutDocKind, Input: doc})
	if err != nil {
		return kbPutDocReply{}, err
	}
	var rep kbPutDocReply
	if err := json.Unmarshal(line, &rep); err == nil {
		var probe struct {
			OK    *bool  `json:"ok"`
			Error string `json:"error"`
		}
		if json.Unmarshal(line, &probe) == nil && probe.OK == nil && probe.Error != "" {
			return kbPutDocReply{OK: false, Code: "unavailable", Error: probe.Error}, nil
		}
		return rep, nil
	}
	return kbPutDocReply{}, fmt.Errorf("bad answer from the Persona node: %w", err)
}

const kbUsage = `usage: personad kb <command>
  personad kb put-doc [options]  write one controlled knowledge-base document as the owner
                                 (personad kb put-doc -h for the flags and exit codes)`

const putDocUsage = `usage: personad kb put-doc --id <id> --title <title> (--body <text> | --body-file <path> | --body-file -)
                         [--summary <text>] [--category <slug>] [--tags a,b] [--projects slug,...]
                         [--sensitive] [--at <RFC3339>] [--expected-revision <n>]
                         [--input-json <file|->] [--json]
  Write one controlled knowledge-base document as the owner through this machine's Persona node.
  The node forwards the call to the hub's manager; this command never reads a token or hub.json.
  The manager applies the kb.put_doc contract: a SHA-256 payload digest makes an unchanged retry return
  unchanged with the same revision; a changed body bumps the revision; unknown project slugs are rejected;
  documents in finance, health, relationships, emotion or legal_id categories are always marked sensitive;
  a document owned by another writer is refused.
  --body-file - and --input-json - read from standard input (only one may use stdin).
  --input-json takes a full kbwire.DocWrite JSON object; explicit flags override its fields.
  --json prints the DocWriteResult as one JSON line on success and a JSON error on failure.
  Exit codes: 0 written or unchanged, 1 the write was rejected, 2 bad command line or payload,
  3 the node/hub/knowledge base is unavailable, 130 interrupted.
  Docs: docs/assistant/knowledge.md "Command line: personad kb put-doc".`

// stringList is a repeatable comma-separated flag (--tags a,b --tags c).
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*l = append(*l, part)
		}
	}
	return nil
}

// runner is what the command needs from the machine it runs on (replaced by tests in this package). It is
// unexported: this new application package adds no exported record to the domain ratchets.
type runner struct {
	dial     nodeclient.Dialer
	readFile func(string) ([]byte, error)
}

func defaultRunner() runner {
	return runner{dial: nodeclient.DialInterruptible, readFile: os.ReadFile}
}

// Main runs `personad kb …` and returns the process exit code.
func Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return defaultRunner().run(ctx, args, stdin, stdout, stderr)
}

func (r runner) run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, kbUsage)
		return exitUsage
	}
	switch args[0] {
	case "-h", "--help", "-help", "help":
		if len(args) > 1 && args[1] == "put-doc" {
			fmt.Fprintln(stdout, putDocUsage)
			return exitOK
		}
		fmt.Fprintln(stdout, kbUsage)
		return exitOK
	case "put-doc":
		return r.runPutDoc(ctx, args[1:], stdin, stdout, stderr)
	default:
		if strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(stderr, "personad kb: unknown option %s\n%s\n", args[0], kbUsage)
		} else {
			fmt.Fprintf(stderr, "personad kb: unknown subcommand %q (only put-doc)\n%s\n", args[0], kbUsage)
		}
		return exitUsage
	}
}

// putDocFlags holds the parsed command line.
type putDocFlags struct {
	id               string
	title            string
	summary          string
	body             string
	bodyFile         string
	category         string
	tags             stringList
	projects         stringList
	sensitive        bool
	at               string
	expectedRevision int64
	inputJSON        string
	jsonOut          bool
}

func (r runner) runPutDoc(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kb put-doc", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the usage text is ours
	var f putDocFlags
	fs.StringVar(&f.id, "id", "", "controlled document id (ASCII slug, <=120 bytes)")
	fs.StringVar(&f.title, "title", "", "document title (<=200 characters)")
	fs.StringVar(&f.summary, "summary", "", "short summary (<=1000 characters)")
	fs.StringVar(&f.body, "body", "", "document body text")
	fs.StringVar(&f.bodyFile, "body-file", "", "read the body from this file (- for stdin)")
	fs.StringVar(&f.category, "category", "", "optional lowercase category slug (finance, health, … force sensitive)")
	fs.Var(&f.tags, "tags", "comma-separated tags (at most 32)")
	fs.Var(&f.projects, "projects", "comma-separated existing project slugs or names (at most 20)")
	fs.BoolVar(&f.sensitive, "sensitive", false, "mark the document sensitive (categories finance/health/… do so anyway)")
	fs.StringVar(&f.at, "at", "", "document time as RFC3339 (for deterministic idempotent payloads)")
	fs.Int64Var(&f.expectedRevision, "expected-revision", 0, "optimistic concurrency: the revision the write must still have")
	fs.StringVar(&f.inputJSON, "input-json", "", "full DocWrite JSON from this file (- for stdin); explicit flags override")
	fs.BoolVar(&f.jsonOut, "json", false, "print the result as one JSON line")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, putDocUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "personad kb put-doc: %v\n%s\n", err, putDocUsage)
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "personad kb put-doc: unexpected arguments %v\n%s\n", fs.Args(), putDocUsage)
		return exitUsage
	}
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })

	w, err := r.buildWrite(&f, set, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "personad kb put-doc: %v\n", err)
		return exitUsage
	}
	if err := validateWrite(w); err != nil {
		fmt.Fprintf(stderr, "personad kb put-doc: %v\n", err)
		return exitUsage
	}
	raw, err := json.Marshal(w)
	if err != nil {
		fmt.Fprintf(stderr, "personad kb put-doc: cannot encode the document: %v\n", err)
		return exitUsage
	}

	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	rep, err := putDocNode(callCtx, r.dial, raw)
	if err != nil {
		if ctx.Err() != nil { // Ctrl-C / SIGTERM: the dial hung up and the node withdrew the call
			fmt.Fprintln(stderr, "personad kb put-doc: interrupted")
			return exitInterrupted
		}
		if errors.Is(err, nodeclient.ErrNoNode) {
			fmt.Fprintln(stderr, "personad kb put-doc: the Persona node on this machine is not reachable: is the resident node running and connected to its hub?")
			return exitUnavailable
		}
		fmt.Fprintf(stderr, "personad kb put-doc: cannot reach the local Persona node: %v\n", err)
		return exitUnavailable
	}
	if !rep.OK {
		code := rep.Code
		if code == "" {
			code = "failed"
		}
		msg := rep.Error
		if msg == "" {
			msg = "the node or hub rejected the write"
		}
		if f.jsonOut {
			writeJSONError(stderr, code, msg)
		} else {
			fmt.Fprintf(stderr, "personad kb put-doc: %s\n", msg)
		}
		return exitForCode(code)
	}
	var res kbwire.DocWriteResult
	if err := json.Unmarshal(rep.Result, &res); err != nil {
		fmt.Fprintf(stderr, "personad kb put-doc: bad result from the Persona node: %v\n", err)
		return exitFailed
	}
	if f.jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(res)
		return exitOK
	}
	state := "updated"
	switch {
	case res.Created:
		state = "created"
	case res.Unchanged:
		state = "unchanged"
	}
	sensitive := ""
	if res.Sensitive {
		sensitive = " [sensitive]"
	}
	fmt.Fprintf(stdout, "personad kb put-doc: %s revision %d (%s)%s\n", res.ID, res.Revision, state, sensitive)
	return exitOK
}

// buildWrite assembles the DocWrite from --input-json and the explicit flags (flags win).
func (r runner) buildWrite(f *putDocFlags, set map[string]bool, stdin io.Reader) (kbwire.DocWrite, error) {
	var w kbwire.DocWrite
	fromInput := false
	if f.inputJSON != "" {
		if f.inputJSON == "-" && f.bodyFile == "-" && set["body-file"] {
			return w, errors.New("stdin can supply only one of --input-json and --body-file")
		}
		raw, err := r.readBytes(f.inputJSON, stdin, 1<<20+1)
		if err != nil {
			return w, fmt.Errorf("reading --input-json: %w", err)
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&w); err != nil {
			return w, fmt.Errorf("invalid --input-json DocWrite: %w", err)
		}
		var extra any
		if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
			return w, errors.New("invalid --input-json: expected one JSON object")
		}
		fromInput = true
	}
	if set["id"] {
		w.ID = kbwire.DocID(strings.TrimSpace(f.id))
	}
	if set["title"] {
		w.Title = f.title
	}
	if set["summary"] {
		w.Summary = f.summary
	}
	if set["category"] {
		w.Category = f.category
	}
	if set["tags"] {
		w.Tags = []string(f.tags)
	}
	if set["projects"] {
		w.Projects = []string(f.projects)
	}
	if set["sensitive"] {
		w.Sensitive = f.sensitive
	}
	if set["at"] {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(f.at))
		if err != nil {
			return w, fmt.Errorf("--at must be an RFC3339 timestamp like 2026-12-05T12:00:00Z: %w", err)
		}
		w.At = at
	}
	if set["expected-revision"] {
		rev := f.expectedRevision
		w.ExpectedRevision = &rev
	}
	bodySet := set["body"]
	bodyFileSet := set["body-file"]
	if bodySet && bodyFileSet {
		return w, errors.New("--body and --body-file are mutually exclusive")
	}
	switch {
	case bodySet:
		w.Body = f.body
	case bodyFileSet:
		raw, err := r.readBytes(f.bodyFile, stdin, 1<<20+1)
		if err != nil {
			return w, fmt.Errorf("reading --body-file: %w", err)
		}
		w.Body = string(raw)
	}
	if !bodySet && !bodyFileSet && (!fromInput || strings.TrimSpace(w.Body) == "") {
		return w, errors.New("body is required: pass --body, --body-file (or --body-file -), or include body in --input-json")
	}
	w.Tags = cleanList(w.Tags)
	w.Projects = cleanList(w.Projects)
	if cat, ok := kbwire.NormalizeCategory(w.Category); ok {
		w.Category = cat // send the canonical lowercase slug; the manager normalizes again for its digest
	}
	return w, nil
}

// readBytes reads a file path, or stdin when path is "-", bounded by limit+1 bytes.
func (r runner) readBytes(path string, stdin io.Reader, limit int64) ([]byte, error) {
	if path == "-" {
		b, err := io.ReadAll(io.LimitReader(stdin, limit))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) >= limit {
			return nil, fmt.Errorf("input is larger than %d bytes", limit-1)
		}
		return b, nil
	}
	b, err := r.readFile(path)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit-1 {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit-1)
	}
	return b, nil
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// validateWrite mirrors the client-side half of kb.checkDocWrite with clear CLI errors; the manager remains the
// authoritative validator (project existence, traversal-safe id, normalized category).
func validateWrite(w kbwire.DocWrite) error {
	id := string(w.ID)
	if id == "" {
		return errors.New("--id is required (an ASCII slug of letters, digits, '.', '_' and '-', <=120 bytes)")
	}
	if !kbwire.ValidDocID(id) {
		return fmt.Errorf("invalid --id %q: use 1-%d ASCII [a-zA-Z0-9._-], starting and ending with an alphanumeric character, without '..'", id, kbwire.DocWriteMaxIDBytes)
	}
	title := strings.TrimSpace(w.Title)
	if title == "" {
		return errors.New("--title is required")
	}
	if utf8.RuneCountInString(title) > kbwire.DocWriteMaxTitleRunes {
		return fmt.Errorf("--title must be at most %d characters", kbwire.DocWriteMaxTitleRunes)
	}
	if utf8.RuneCountInString(strings.TrimSpace(w.Summary)) > kbwire.DocWriteMaxSummaryRunes {
		return fmt.Errorf("--summary must be at most %d characters", kbwire.DocWriteMaxSummaryRunes)
	}
	body := strings.TrimSpace(w.Body)
	if body == "" {
		return errors.New("body must not be empty")
	}
	if len(body) > kbwire.DocWriteMaxBodyBytes {
		return fmt.Errorf("body must be at most %d bytes", kbwire.DocWriteMaxBodyBytes)
	}
	if cat, ok := kbwire.NormalizeCategory(w.Category); !ok {
		return fmt.Errorf("--category must be a lowercase slug of at most %d characters", kbwire.DocWriteMaxCategoryLen)
	} else {
		w.Category = cat
	}
	if len(w.Tags) > kbwire.DocWriteMaxTags {
		return fmt.Errorf("at most %d tags", kbwire.DocWriteMaxTags)
	}
	for _, tag := range w.Tags {
		if utf8.RuneCountInString(tag) > kbwire.DocWriteMaxTagRunes {
			return fmt.Errorf("each tag must be at most %d characters: %q", kbwire.DocWriteMaxTagRunes, tag)
		}
	}
	if len(w.Projects) > kbwire.DocWriteMaxProjects {
		return fmt.Errorf("at most %d projects", kbwire.DocWriteMaxProjects)
	}
	if w.ExpectedRevision != nil && *w.ExpectedRevision < 0 {
		return errors.New("--expected-revision must be nonnegative")
	}
	return nil
}

// exitForCode maps a manager/node structured error code to a CLI exit code.
func exitForCode(code string) int {
	switch code {
	case bus.CodeInvalidParams:
		return exitUsage
	case assistantwire.CodeKBReadOnly, assistantwire.CodeKBDisabled, assistantwire.CodeKBUnavailable, "unavailable":
		return exitUnavailable
	default:
		return exitFailed
	}
}

func writeJSONError(w io.Writer, code, msg string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "code": code, "error": msg})
}
