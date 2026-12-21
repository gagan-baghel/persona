package imessagetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	standard "github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// TestWriteParityGoldens is the opt-in writer that gives the official imessage package (nwverse/persona-extensions,
// extensions/imessage) one reproducible source of parity goldens for issue #16271 (slice T16271-2). It records, as
// JSON, what the built-in answers on the synthetic Messages home:
//
//   - reader/*.json: every reader case through the same standard.ServeReader the node dispatches, as
//     {method, params, mac, result} or {method, params, mac, error:{code, message}};
//   - hub/status.json: the built-in Remote's Status and Detail for the list and Caller-failure cases;
//   - hub/inbox.json: the canned node answers, the Inbox things after look, and Collect with Hand to Persona off;
//   - hub/archive.json: Remote.Changes batches, cursor and more from the reader's changes_first answer, plus the
//     Hand-to-Persona-off result;
//   - hub/tools.json: the rendered read-tool list (name, description, input_schema);
//   - hub/tool_calls.json: each case persona_json_test.go runs, with its text and CallJSON answer;
//   - hub/catalog.json: Catalog sources and the inbox_things catalog answer after look.
//
// The generated tree is committed in the package repository, pinned to PERSONA_IMESSAGE_PARITY_COMMIT; this
// repository never commits generated goldens. The test skips unless PERSONA_IMESSAGE_PARITY_OUT is set, so ordinary
// `go test ./internal/connector/conformance/imessagetest/` runs are unchanged. The tree format and the command are documented in
// testdata/parity/README.md.
func TestWriteParityGoldens(t *testing.T) {
	out := os.Getenv("PERSONA_IMESSAGE_PARITY_OUT")
	if out == "" {
		t.Skip("set PERSONA_IMESSAGE_PARITY_OUT to a directory to write the iMessage parity goldens (testdata/parity/README.md)")
	}
	commit := strings.TrimSpace(os.Getenv("PERSONA_IMESSAGE_PARITY_COMMIT"))
	if commit == "" {
		t.Fatal("PERSONA_IMESSAGE_PARITY_COMMIT must name the persona commit the goldens are pinned to (for example $(git rev-parse HEAD))")
	}
	// Writing the reader cases needs the real sqlite3 -json path. Unlike the ordinary tests, a missing or old
	// sqlite3 is a fatal setup error here: the goldens cannot be produced without it.
	sqlite := fixtureSQLite(t)

	ctx := context.Background()
	now := time.Now().UTC()
	home, err := filepath.Abs(messagesHome)
	if err != nil {
		t.Fatal(err)
	}
	readerDir := filepath.Join(out, "reader")
	hubDir := filepath.Join(out, "hub")

	parityWriteJSON(t, filepath.Join(out, "meta.json"), parityMeta{
		SourceCommit: commit,
		Now:          now.Format(time.RFC3339Nano),
		MachineID:    "m-studio",
		MachineName:  "Studio Mac",
	})

	// The reader is the one the parity consumer drives too: the synthetic home by absolute path, sqlite3 from PATH,
	// the resident-node via value and the Persona app path the launchd guide names.
	r := reader.New(home, sqlite, "launchd", "/Applications/Persona.app/Contents/MacOS/personad")
	readerResults := map[string]any{}
	runReader := func(name, method string, params any, mac bool) any {
		t.Helper()
		rawParams, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("%s: marshal params: %v", name, err)
		}
		local := r
		if !mac {
			local = nil
		}
		res, callErr := standard.ServeReader(ctx, local, method, rawParams)
		entry := parityReaderGolden{Method: method, Params: rawParams, Mac: mac}
		if callErr != nil {
			entry.Error = parityErrorOf(callErr)
		} else {
			entry.Result = res
			readerResults[name] = res
		}
		parityWriteJSON(t, filepath.Join(readerDir, name+".json"), entry)
		return res
	}

	// connector.list: a healthy Mac with the resident node (launchd), and a computer that is not a Mac.
	runReader("list_mac", imessagewire.MethodList, map[string]any{}, true)
	runReader("list_not_mac", imessagewire.MethodList, map[string]any{}, false)

	// The conversation list: the full app view, a two-conversation page with its next cursor, and the
	// contacts-only view Hand to Persona uses.
	allChats := runReader("chats_all", imessagewire.MethodChats,
		map[string]any{"id": ID, "limit": 50}, true).(reader.ChatsPage)
	smallChats := runReader("chats_small", imessagewire.MethodChats,
		map[string]any{"id": ID, "limit": 2}, true).(reader.ChatsPage)
	runReader("chats_small_next", imessagewire.MethodChats, map[string]any{
		"id": ID, "limit": 2, "before": smallChats.Before,
	}, true)
	runReader("chats_contacts", imessagewire.MethodChats, map[string]any{
		"id": ID, "limit": 50, "keep": KeepContacts,
	}, true)

	// Every conversation of the full list gets its own history golden: once as the app's own view (no keep, codes
	// as stored) and once as Persona's contacts-only view (the unkept code conversation answers no_chat).
	for _, chat := range allChats.Chats {
		runReader("older_"+string(chat.ID), imessagewire.MethodOlder, map[string]any{
			"id": ID, "chat": chat.ID, "limit": 200,
		}, true)
		runReader("older_contacts_"+string(chat.ID), imessagewire.MethodOlder, map[string]any{
			"id": ID, "chat": chat.ID, "limit": 200, "keep": KeepContacts,
		}, true)
	}

	// Archive changes: the first page far enough back to hold the whole synthetic home, a three-message page and
	// the page after its returned cursor.
	runReader("changes_first", imessagewire.MethodChanges, map[string]any{
		"id": ID, "cursor": "", "limit": 300, "days": 36500, "keep": KeepContacts,
	}, true)
	smallChanges := runReader("changes_small", imessagewire.MethodChanges, map[string]any{
		"id": ID, "cursor": "", "limit": 3, "days": 36500, "keep": KeepContacts,
	}, true).(reader.ChangesPage)
	runReader("changes_small_next", imessagewire.MethodChanges, map[string]any{
		"id": ID, "cursor": smallChanges.Next, "limit": 3, "days": 36500, "keep": KeepContacts,
	}, true)

	// Every query string the two search tests exercise, in first-use order with duplicates kept once. The blank
	// query is an error answer (the reader rejects it).
	searchQueries := []string{"周五", "验证码", "EXAMPLE.COM", "示例", " ", "123456", "1234", "654321", "482913", "verification code"}
	for i, query := range searchQueries {
		runReader(fmt.Sprintf("search_%02d", i+1), imessagewire.MethodSearch, map[string]any{
			"id": ID, "query": query, "limit": 20, "days": 36500, "keep": KeepContacts,
		}, true)
	}

	// The protocol's error answers: an unknown conversation, an unknown method label and a connector id this node
	// does not serve.
	runReader("err_no_chat", imessagewire.MethodOlder, map[string]any{
		"id": ID, "chat": "imessage-ffffffffffff", "limit": 200,
	}, true)
	runReader("err_unknown_method", "connector.nope", map[string]any{"id": ID}, true)
	runReader("err_other_id", imessagewire.MethodChats, map[string]any{"id": "other", "limit": 50}, true)

	writeHubStatus(t, ctx, hubDir, readerResults)
	writeHubInbox(t, ctx, hubDir, now)
	writeHubArchive(t, ctx, hubDir, readerResults["changes_first"])
	writeHubToolsAndCalls(t, ctx, hubDir)
	writeHubCatalog(t, ctx, hubDir, now)

	readerFiles, _ := os.ReadDir(readerDir)
	t.Logf("parity goldens written to %s (source commit %s): meta.json, %d reader cases, hub/status.json, hub/inbox.json, hub/archive.json, hub/tools.json, hub/tool_calls.json, hub/catalog.json",
		out, commit, len(readerFiles))
}

// parityMeta is meta.json: the persona commit the tree is pinned to, the instant the hub cases build their
// time-relative canned answers (the package replays its clock at this instant), and the fixed machine identity.
type parityMeta struct {
	SourceCommit string `json:"source_commit"`
	Now          string `json:"now"`
	MachineID    string `json:"machine_id"`
	MachineName  string `json:"machine_name"`
}

// parityReaderGolden is one reader/*.json case. Exactly one of Result and Error is set.
type parityReaderGolden struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Mac    bool            `json:"mac"`
	Result any             `json:"result,omitempty"`
	Error  *parityRPCError `json:"error,omitempty"`
}

// parityRPCError is the error envelope the parity consumer compares: the *ext.Error code (empty for errors the
// in-process handler returns without a wire code) and its message.
type parityRPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func parityErrorOf(err error) *parityRPCError {
	var re *ext.Error
	if errors.As(err, &re) {
		return &parityRPCError{Code: re.Code, Message: re.Message}
	}
	return &parityRPCError{Code: "", Message: err.Error()}
}

// parityWriteJSON writes v as two-space-indented JSON with one trailing newline, the golden file convention.
func parityWriteJSON(t *testing.T, path string, v any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create directory for %s: %v", path, err)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// parityRawAnswers turns the method→JSON-string answer map the test Callers take into nested JSON values for the
// golden files.
func parityRawAnswers(in map[string]string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(in))
	for method, answer := range in {
		out[method] = json.RawMessage(answer)
	}
	return out
}

// parityCannedCaller is a Caller that answers every call with answer (decoded into out) or returns callErr.
func parityCannedCaller(answer any, callErr error) imessagewire.Caller {
	var raw json.RawMessage
	if answer != nil {
		b, err := json.Marshal(answer)
		if err != nil {
			panic(err) // the writer's own fixtures only
		}
		raw = b
	}
	return func(_ context.Context, _ string, _ any, out any) error {
		if callErr != nil {
			return callErr
		}
		return json.Unmarshal(raw, out)
	}
}

// parityCallErrorAnswer is the status.json "answer" value for a Caller failure: the kind the package's node API
// maps back to the same sentinel, and the sentinel's message.
func parityCallErrorAnswer(kind string, err error) any {
	return map[string]any{"error": map[string]string{"kind": kind, "message": err.Error()}}
}

// parityStatusGolden is one hub/status.json entry: the canned node answer (or a Caller-error descriptor), the
// built-in Remote's Status with LastSync zeroed, and its Detail.
type parityStatusGolden struct {
	Name   string               `json:"name"`
	Answer any                  `json:"answer"`
	Status wire.ConnectorStatus `json:"status"`
	Detail imessagewire.Detail  `json:"detail"`
}

// writeHubStatus records the status cases the package's status port must reproduce: the three connector.list
// outcomes (healthy launchd, no-permission ssh guide, empty list on a non-Mac) and the four Caller failures.
func writeHubStatus(t *testing.T, ctx context.Context, hubDir string, readerResults map[string]any) {
	t.Helper()

	// A real no-permission connector.list answer from the synthetic home with a sqlite3 shim that refuses the
	// database, mirroring TestLocalConnectorWithoutPermission: the built-in's Chinese ssh guide, verbatim.
	deniedSQLite := filepath.Join(t.TempDir(), "sqlite3")
	shim := "#!/bin/sh\necho 'Error: in prepare, authorization denied (23)' >&2\nexit 1\n"
	if err := os.WriteFile(deniedSQLite, []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	home, err := filepath.Abs(messagesHome)
	if err != nil {
		t.Fatal(err)
	}
	deniedList, err := standard.ServeReader(ctx, reader.New(home, deniedSQLite, "ssh", ""),
		imessagewire.MethodList, nil)
	if err != nil {
		t.Fatal(err)
	}

	plainErr := errors.New("simulated node call failure")
	cases := []struct {
		name   string
		answer any
		caller imessagewire.Caller
	}{
		{"list_ok_launchd", readerResults["list_mac"], parityCannedCaller(readerResults["list_mac"], nil)},
		{"list_no_permission_ssh", deniedList, parityCannedCaller(deniedList, nil)},
		{"list_empty_not_mac", readerResults["list_not_mac"], parityCannedCaller(readerResults["list_not_mac"], nil)},
		{"caller_offline", parityCallErrorAnswer("offline", ErrOffline), parityCannedCaller(nil, ErrOffline)},
		{"caller_node_too_old", parityCallErrorAnswer("node_too_old", ErrNodeTooOld), parityCannedCaller(nil, ErrNodeTooOld)},
		{"caller_no_permission", parityCallErrorAnswer("no_permission", ErrNoPermission), parityCannedCaller(nil, ErrNoPermission)},
		{"caller_plain_error", parityCallErrorAnswer("plain", plainErr), parityCannedCaller(nil, plainErr)},
	}

	golden := make([]parityStatusGolden, 0, len(cases))
	for _, tc := range cases {
		c := newRemote("m-studio", "Studio Mac", tc.caller)
		c.SetZone(func() *time.Location { return time.UTC })
		c.Check(ctx)
		st := c.Status(ctx)
		// Check stamps LastSync with the wall clock on an ok list; the golden records the state and words only.
		st.LastSync = time.Time{}
		golden = append(golden, parityStatusGolden{
			Name:   tc.name,
			Answer: tc.answer,
			Status: st,
			Detail: detail(c),
		})
	}
	parityWriteJSON(t, filepath.Join(hubDir, "status.json"), golden)
}

// writeHubInbox records the canned chats/older answers built from the run's now, the Inbox things look keeps them
// as (Hand to Persona on), and Collect after SetAI(false) (empty).
func writeHubInbox(t *testing.T, ctx context.Context, hubDir string, now time.Time) {
	t.Helper()
	answers := map[string]string{
		"connector.chats": chatsPage(now),
		"connector.older": olderPage,
	}
	c, _ := personaRemote(t, answers)
	c.Look(ctx, func(string) {})
	things, err := c.Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.SetAI(false)
	thingsOff, err := c.Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if thingsOff == nil {
		thingsOff = []wire.ConnectorInboxThing{}
	}
	parityWriteJSON(t, filepath.Join(hubDir, "inbox.json"), map[string]any{
		"now":           now.Format(time.RFC3339Nano),
		"answers":       parityRawAnswers(answers),
		"things":        things,
		"things_ai_off": thingsOff,
	})
}

// writeHubArchive feeds Remote.Changes the exact reader/changes_first answer and records the mapped knowledge-base
// batches, cursor and more; the ai_off block is what Changes returns with Hand to Persona off (no node call).
func writeHubArchive(t *testing.T, ctx context.Context, hubDir string, changesFirst any) {
	t.Helper()
	rawChanges, err := json.Marshal(changesFirst)
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string]string{"connector.changes": string(rawChanges)}
	c, _ := personaRemote(t, answers)
	batches, next, more, err := c.Changes(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	c.SetAI(false)
	offBatches, offNext, offMore, err := c.Changes(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if offBatches == nil {
		offBatches = []wire.ConnectorChatBatch{}
	}
	parityWriteJSON(t, filepath.Join(hubDir, "archive.json"), map[string]any{
		"answers": map[string]json.RawMessage{"connector.changes": rawChanges},
		"batches": batches,
		"next":    next,
		"more":    more,
		"ai_off": map[string]any{
			"batches": offBatches,
			"next":    offNext,
			"more":    offMore,
		},
	})
}

// parityToolAnswers is the canned node map TestReadToolsAnswerJSON and TestToolsReadTheMac use (the fixed 2026-10-30
// instant keeps the text and JSON answers deterministic).
func parityToolAnswers() map[string]string {
	return map[string]string{
		"connector.chats": chatsPage(time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)),
		"connector.older": olderPage,
		"connector.search": `{"hits":[{"chat":{"id":"imessage-000000000001","name":"张三","members":[],"services":[],"last":"2026-10-30T08:00:00Z"},
  "message":{"id":"21","at":"2026-10-30T07:59:00Z","kind":"message","sender":` + zhangJSON + `,"text":"示例：周五见"}}]}`,
	}
}

// parityToolCallGolden is one hub/tool_calls.json case: the tool and arguments persona_json_test.go runs, the canned
// answers its Caller was fed, and both the model-facing text (Call) and the subscription JSON (CallJSON).
type parityToolCallGolden struct {
	Tool    string                     `json:"tool"`
	Args    json.RawMessage            `json:"args"`
	Answers map[string]json.RawMessage `json:"answers"`
	Text    string                     `json:"text"`
	JSON    json.RawMessage            `json:"json"`
}

// writeHubToolsAndCalls records the rendered tool list and the three read-tool cases' text and JSON answers.
func writeHubToolsAndCalls(t *testing.T, ctx context.Context, hubDir string) {
	t.Helper()
	answers := parityToolAnswers()
	c, _ := personaRemote(t, answers)
	parityWriteJSON(t, filepath.Join(hubDir, "tools.json"), c.Tools())

	cases := []struct {
		name string
		args string
	}{
		{"imessage_chats", `{}`},
		{"imessage_read", `{"chat":"imessage-000000000001","limit":5}`},
		{"imessage_search", `{"query":"周五"}`},
	}
	rawAnswers := parityRawAnswers(answers)
	golden := make([]parityToolCallGolden, 0, len(cases))
	for _, tc := range cases {
		args := json.RawMessage(tc.args)
		text, err := c.Call(ctx, tc.name, args)
		if err != nil {
			t.Fatalf("Call %s: %v", tc.name, err)
		}
		out, ok, err := c.CallJSON(ctx, tc.name, args)
		if err != nil || !ok {
			t.Fatalf("CallJSON %s: ok=%v err=%v", tc.name, ok, err)
		}
		golden = append(golden, parityToolCallGolden{
			Tool:    tc.name,
			Args:    args,
			Answers: rawAnswers,
			Text:    text,
			JSON:    out,
		})
	}
	parityWriteJSON(t, filepath.Join(hubDir, "tool_calls.json"), golden)
}

// writeHubCatalog records the derived catalog sources (the three read tools plus inbox_things) and the
// inbox_things catalog call's JSON answer after a look.
func writeHubCatalog(t *testing.T, ctx context.Context, hubDir string, now time.Time) {
	t.Helper()
	answers := map[string]string{
		"connector.chats": chatsPage(now),
		"connector.older": olderPage,
	}
	c, _ := personaRemote(t, answers)
	c.Look(ctx, func(string) {})
	sources, err := c.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inboxOut, err := c.CatalogCall(ctx, wire.ConnectorCatalogCallParams{
		Source: ID,
		Tool:   standard.InboxThings,
		Args:   json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	parityWriteJSON(t, filepath.Join(hubDir, "catalog.json"), map[string]any{
		"sources":      sources,
		"inbox_things": json.RawMessage(inboxOut),
	})
}
