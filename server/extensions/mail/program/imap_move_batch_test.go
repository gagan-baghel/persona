package program

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

func postBatchMove(t *testing.T, srv *Service, req BatchMoveRequest) *httptest.ResponseRecorder {
	t.Helper()
	return postBatchMoveWithLang(t, srv, req, i18n.En)
}

func postBatchMoveWithLang(t *testing.T, srv *Service, req BatchMoveRequest, lang i18n.Lang) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/mail/messages/acc_test/move", bytes.NewReader(raw))
	r = r.WithContext(i18n.With(r.Context(), lang))
	srv.Handler().ServeHTTP(mailLanguageWriter{w, lang}, r)
	return w
}

func appendBatchMessages(t *testing.T, srv *testIMAP, mailbox string, n int) ([]uint32, uint32) {
	t.Helper()
	uids := make([]uint32, 0, n)
	for i := 1; i <= n; i++ {
		uid := srv.appendMessage(t, mailbox, rawMessage(
			fmt.Sprintf("Subject %d", i),
			fmt.Sprintf("Sender %d <sender%d@example.com>", i, i),
			fmt.Sprintf("body %d", i),
		))
		uids = append(uids, uint32(uid))
	}
	st, err := srv.user.Status(mailbox, &imap.StatusOptions{UIDValidity: true})
	if err != nil {
		t.Fatal(err)
	}
	return uids, st.UIDValidity
}

func decodeBatchMove(t *testing.T, rec *httptest.ResponseRecorder) BatchMoveResult {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d %s, want 200", rec.Code, rec.Body)
	}
	var out BatchMoveResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode BatchMoveResult: %v (%s)", err, rec.Body)
	}
	if sum := out.Moved + out.Missing + out.Failed + out.Partial + out.Unknown + out.Skipped; sum != out.Total || out.Total != len(out.Results) {
		t.Fatalf("counts mismatch: %+v", out)
	}
	return out
}

func TestBatchMoveValidationAndDedup(t *testing.T) {
	srv, s := moveServer(t, imap.CapMove, imap.CapUIDPlus)
	uids, validity := appendBatchMessages(t, srv, "INBOX", 3)
	commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})

	// Oversized raw slice (> MaxBatchMove) must be rejected BEFORE deduplication even if all elements repeat.
	oversized := make([]uint32, MaxBatchMove+1)
	for i := range oversized {
		oversized[i] = uids[0]
	}

	for _, tc := range []struct {
		name   string
		req    BatchMoveRequest
		status int
		code   string
	}{
		{"empty uids", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)}, UIDs: []uint32{}}, 400, "invalid_params"},
		{"nil uids", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)}}, 400, "invalid_params"},
		{"zero uid in slice", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)}, UIDs: []uint32{uids[0], 0}}, 400, "invalid_params"},
		{"over max batch before dedup", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)}, UIDs: oversized}, 400, "invalid_params"},
		{"missing validity", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", To: string(RoleArchive)}, UIDs: uids}, 400, "invalid_params"},
		{"both destinations", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive), ToMailbox: "Trash"}, UIDs: uids}, 400, "invalid_params"},
		{"no destination", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity}, UIDs: uids}, 400, "invalid_params"},
		{"same mailbox", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, ToMailbox: "inbox"}, UIDs: uids}, 400, "invalid_params"},
		{"unknown destination", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, ToMailbox: "NoSuchBox"}, UIDs: uids}, 404, "mailbox_not_found"},
		{"stale validity", BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity + 1, To: string(RoleArchive)}, UIDs: uids}, 409, "mail_uid_validity_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := postBatchMove(t, s, tc.req)
			requireMoveHTTPCode(t, rec, tc.status, tc.code)
		})
	}

	// Unknown account returns 404 mail_account_unknown.
	t.Run("unknown account", func(t *testing.T) {
		raw, _ := json.Marshal(BatchMoveRequest{MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)}, UIDs: uids})
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/mail/messages/missing_acc/move", bytes.NewReader(raw))
		s.Handler().ServeHTTP(w, r)
		requireMoveHTTPCode(t, w, http.StatusNotFound, "mail_account_unknown")
	})
	if got := commands(); len(got) != 0 {
		t.Fatalf("refused batch requests issued writes: %v", got)
	}

	// Deduplication preserves first-appearance order ([u3, u1, u3, u2, u1] -> [u3, u1, u2]).
	t.Run("dedup preserves first-appearance order", func(t *testing.T) {
		in := []uint32{uids[2], uids[0], uids[2], uids[1], uids[0]}
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        in,
		}))
		if res.Mailbox != "Archive" || res.Total != 3 || res.Moved != 3 {
			t.Fatalf("dedup result = %+v", res)
		}
		wantOrder := []uint32{uids[2], uids[0], uids[1]}
		for i, wantUID := range wantOrder {
			item := res.Results[i]
			if item.UID != wantUID || item.Status != BatchMoveMoved || item.DestUID == 0 || item.DestUIDValidity == 0 {
				t.Fatalf("results[%d] = %+v, want uid=%d moved with COPYUID", i, item, wantUID)
			}
		}
		if moveBoxCount(t, srv, "INBOX") != 0 || moveBoxCount(t, srv, "Archive") != 3 {
			t.Fatalf("counts INBOX=%d Archive=%d", moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, "Archive"))
		}
	})

	// Unsupported provider (neither MOVE nor UIDPLUS) returns 422 unsupported with zero writes.
	t.Run("unsupported provider", func(t *testing.T) {
		srvNoCap, sNoCap := moveServer(t)
		u, v := appendBatchMessages(t, srvNoCap, "INBOX", 2)
		cmds, _ := observeMove(t, srvNoCap, sNoCap, nil, imapProxyScript{})
		requireMoveHTTPCode(t, postBatchMove(t, sNoCap, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: v, To: string(RoleArchive)},
			UIDs:        u,
		}), http.StatusUnprocessableEntity, "unsupported")
		if len(cmds()) != 0 {
			t.Fatalf("unsupported provider issued writes: %v", cmds())
		}
	})
}

func TestBatchMoveMultiChunkAndUndo(t *testing.T) {
	const count = 125 // 3 chunks: 50 + 50 + 25
	for _, tc := range []struct {
		name      string
		caps      []imap.Cap
		wantChunk []string
	}{
		{"native UID MOVE", []imap.Cap{imap.CapMove, imap.CapUIDPlus}, []string{"UID MOVE"}},
		{"UIDPLUS fallback", []imap.Cap{imap.CapUIDPlus}, []string{"UID COPY", "UID STORE", "UID EXPUNGE"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, tc.caps...)
			uids, validity := appendBatchMessages(t, srv, "INBOX", count)
			commands, logins := observeMove(t, srv, s, nil, imapProxyScript{})

			res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
				MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
				UIDs:        uids,
			}))
			if res.Mailbox != "Archive" || res.Total != count || res.Moved != count {
				t.Fatalf("batch move = %+v", res)
			}
			var wantCmds []string
			for range 3 {
				wantCmds = append(wantCmds, tc.wantChunk...)
			}
			if got := commands(); !slices.Equal(got, wantCmds) {
				t.Fatalf("commands = %v, want %v", got, wantCmds)
			}
			if logins.Load() != 1 {
				t.Fatalf("logins = %d, want 1", logins.Load())
			}
			if moveBoxCount(t, srv, "INBOX") != 0 || moveBoxCount(t, srv, "Archive") != count {
				t.Fatalf("counts INBOX=%d Archive=%d", moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, "Archive"))
			}

			// Batch Undo using returned dest_uid and dest_uid_validity.
			undoUIDs := make([]uint32, 0, count)
			var destValidity uint32
			seenDest := map[uint32]bool{}
			for i, item := range res.Results {
				if item.UID != uids[i] || item.Status != BatchMoveMoved || item.DestUID == 0 || item.DestUIDValidity == 0 {
					t.Fatalf("item[%d] = %+v", i, item)
				}
				if seenDest[item.DestUID] {
					t.Fatalf("duplicate dest_uid %d", item.DestUID)
				}
				seenDest[item.DestUID] = true
				destValidity = item.DestUIDValidity
				undoUIDs = append(undoUIDs, item.DestUID)
			}
			undo := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
				MoveRequest: MoveRequest{Mailbox: res.Mailbox, UIDValidity: destValidity, ToMailbox: "INBOX"},
				UIDs:        undoUIDs,
			}))
			if undo.Mailbox != "INBOX" || undo.Total != count || undo.Moved != count {
				t.Fatalf("batch undo = %+v", undo)
			}
			if moveBoxCount(t, srv, "INBOX") != count || moveBoxCount(t, srv, "Archive") != 0 {
				t.Fatalf("after undo INBOX=%d Archive=%d", moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, "Archive"))
			}
		})
	}
}

func TestBatchMoveGmailArchiveAndUndo(t *testing.T) {
	srv, s := moveServer(t, imap.CapMove, imap.CapUIDPlus, imap.CapListExtended, imap.CapSpecialUse)
	const allMail = "[Gmail]/所有邮件"
	if err := srv.user.Create(allMail, nil); err != nil {
		t.Fatal(err)
	}
	if err := srv.user.Create("Work", nil); err != nil {
		t.Fatal(err)
	}
	s.accts["acc_test"].Provider = ProviderGmail
	uids, validity := appendBatchMessages(t, srv, "INBOX", 65) // 2 chunks: 50 + 15
	workUIDs, workValidity := appendBatchMessages(t, srv, "Work", 2)

	var hideAllMail atomic.Bool
	allMatch := gmailAllMailMatch(allMail)
	commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
		if hideAllMail.Load() {
			return line
		}
		return injectListAttr(line, allMatch, `\All`)
	}})

	// Refusals: Work -> 422 unsupported, All Mail -> 400 invalid_params, missing \All -> 404 mailbox_not_found.
	requireMoveHTTPCode(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "Work", UIDValidity: workValidity, To: string(RoleArchive)},
		UIDs:        workUIDs,
	}), http.StatusUnprocessableEntity, "unsupported")

	allMailStatus, err := srv.user.Status(allMail, &imap.StatusOptions{UIDValidity: true})
	if err != nil {
		t.Fatal(err)
	}
	requireMoveHTTPCode(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: allMail, UIDValidity: allMailStatus.UIDValidity, To: string(RoleArchive)},
		UIDs:        []uint32{1},
	}), http.StatusBadRequest, "invalid_params")

	hideAllMail.Store(true)
	requireMoveHTTPCode(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
		UIDs:        uids[:2],
	}), http.StatusNotFound, "mailbox_not_found")
	if len(commands()) != 0 {
		t.Fatalf("refused Gmail batch archives wrote: %v", commands())
	}
	hideAllMail.Store(false)

	// Happy path: archive 65 INBOX messages to localized \All (never touching user "Archive" folder).
	res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
		UIDs:        uids,
	}))
	if res.Mailbox != allMail || res.Total != 65 || res.Moved != 65 {
		t.Fatalf("Gmail batch archive = %+v", res)
	}
	if moveBoxCount(t, srv, "INBOX") != 0 || moveBoxCount(t, srv, allMail) != 65 || moveBoxCount(t, srv, "Archive") != 0 {
		t.Fatalf("counts INBOX=%d AllMail=%d Archive=%d", moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, allMail), moveBoxCount(t, srv, "Archive"))
	}
	if got := commands(); !slices.Equal(got, []string{"UID MOVE", "UID MOVE"}) {
		t.Fatalf("Gmail archive commands = %v", got)
	}

	// Undo back to INBOX using to: "inbox" and returned COPYUID mappings.
	undoUIDs := make([]uint32, 0, len(res.Results))
	var destValidity uint32
	for _, item := range res.Results {
		if item.DestUID == 0 || item.DestUIDValidity == 0 {
			t.Fatalf("missing COPYUID in Gmail archive item: %+v", item)
		}
		destValidity = item.DestUIDValidity
		undoUIDs = append(undoUIDs, item.DestUID)
	}
	undo := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: res.Mailbox, UIDValidity: destValidity, To: string(RoleInbox)},
		UIDs:        undoUIDs,
	}))
	if undo.Mailbox != "INBOX" || undo.Moved != 65 || moveBoxCount(t, srv, "INBOX") != 65 || moveBoxCount(t, srv, allMail) != 0 {
		t.Fatalf("Gmail batch undo = %+v, INBOX=%d AllMail=%d", undo, moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, allMail))
	}
}

func TestBatchMovePartialAndAllMissing(t *testing.T) {
	srv, s := moveServer(t, imap.CapMove)
	uids, validity := appendBatchMessages(t, srv, "INBOX", 2)
	commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})

	// All missing -> 404 message_not_found, zero writes.
	requireMoveHTTPCode(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
		UIDs:        []uint32{9991, 9992},
	}), http.StatusNotFound, "message_not_found")
	if len(commands()) != 0 {
		t.Fatalf("all-missing issued writes: %v", commands())
	}

	// Partial missing -> 200 with missing items honestly reported in deduplicated order.
	res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
		UIDs:        []uint32{uids[0], 9998, uids[1], 9999, 9998},
	}))
	if res.Total != 4 || res.Moved != 2 || res.Missing != 2 {
		t.Fatalf("partial missing = %+v", res)
	}
	wantStatuses := []struct {
		uid    uint32
		status BatchMoveStatus
	}{
		{uids[0], BatchMoveMoved},
		{9998, BatchMoveMissing},
		{uids[1], BatchMoveMoved},
		{9999, BatchMoveMissing},
	}
	for i, want := range wantStatuses {
		got := res.Results[i]
		if got.UID != want.uid || got.Status != want.status {
			t.Fatalf("results[%d] = %+v, want %+v", i, got, want)
		}
	}
}

func TestMoveOversizedCopyUID(t *testing.T) {
	// Live wire test: oversized COPYUID range in IMAP reply is safely omitted without failing the move.
	t.Run("live oversized COPYUID omitted safely", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", 2)
		observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			if start := strings.Index(line, "[COPYUID "); start >= 0 {
				end := start + strings.Index(line[start:], "]") + 1
				return line[:start] + "[COPYUID 9 1:1000000000 1:1000000000]" + line[end:]
			}
			return line
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 2 || res.Results[0].DestUID != 0 || res.Results[0].DestUIDValidity != 0 {
			t.Fatalf("oversized live COPYUID = %+v", res)
		}
	})
}

func TestBatchMoveChunkFailureNoReplayAndStopsRemaining(t *testing.T) {
	const count = 110 // 3 chunks: 50 + 50 + 10

	t.Run("native BAD on chunk 2 marks failed and skips chunk 3", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", count)
		var moveCalls atomic.Int32
		commands, logins := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if moveCommand(line) == "UID MOVE" && moveCalls.Add(1) == 2 {
				return strings.Fields(line)[0] + " BAD rejected\r\n"
			}
			return ""
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 50 || res.Failed != 50 || res.Skipped != 10 {
			t.Fatalf("counts = %+v", res)
		}
		if res.Results[0].DestUID == 0 || res.Results[50].Status != BatchMoveFailed || res.Results[50].Code != "mail_move_failed" || res.Results[100].Status != BatchMoveSkipped {
			t.Fatalf("sample items: [0]=%+v [50]=%+v [100]=%+v", res.Results[0], res.Results[50], res.Results[100])
		}
		if got := commands(); !slices.Equal(got, []string{"UID MOVE", "UID MOVE"}) || logins.Load() != 1 {
			t.Fatalf("commands=%v logins=%d", got, logins.Load())
		}
	})

	t.Run("native NO on chunk 2 marks unknown and skips chunk 3", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", count)
		var moveCalls atomic.Int32
		commands, logins := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if moveCommand(line) == "UID MOVE" && moveCalls.Add(1) == 2 {
				return strings.Fields(line)[0] + " NO uncertain\r\n"
			}
			return ""
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 50 || res.Unknown != 50 || res.Skipped != 10 || res.Results[50].Code != "mail_move_unknown" || res.Results[100].Status != BatchMoveSkipped {
			t.Fatalf("native NO result = %+v", res)
		}
		if got := commands(); !slices.Equal(got, []string{"UID MOVE", "UID MOVE"}) || logins.Load() != 1 {
			t.Fatalf("commands=%v logins=%d", got, logins.Load())
		}
	})

	t.Run("native disconnect mid-reply on chunk 2 never replays", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", count)
		var moveCalls atomic.Int32
		commands, logins := observeMove(t, srv, s, func(_ int, line string) bool {
			return moveCommand(line) == "UID MOVE" && moveCalls.Add(1) == 2
		}, imapProxyScript{reply: func(line string, hangup bool) string {
			if hangup {
				return ""
			}
			return line
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 50 || res.Unknown != 50 || res.Skipped != 10 || res.Results[50].Code != "mail_move_unknown" {
			t.Fatalf("native disconnect result = %+v", res)
		}
		if got := commands(); !slices.Equal(got, []string{"UID MOVE", "UID MOVE"}) || logins.Load() != 1 {
			t.Fatalf("commands=%v logins=%d (must never reconnect/replay after write)", got, logins.Load())
		}
	})

	t.Run("UIDPLUS COPY NO on chunk 2 marks failed without STORE/EXPUNGE", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapUIDPlus)
		uids, validity := appendBatchMessages(t, srv, "INBOX", count)
		var copyCalls atomic.Int32
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if moveCommand(line) == "UID COPY" && copyCalls.Add(1) == 2 {
				return strings.Fields(line)[0] + " NO over quota\r\n"
			}
			return ""
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 50 || res.Failed != 50 || res.Skipped != 10 || res.Results[50].Code != "mail_move_failed" {
			t.Fatalf("UIDPLUS COPY NO = %+v", res)
		}
		if got := commands(); !slices.Equal(got, []string{"UID COPY", "UID STORE", "UID EXPUNGE", "UID COPY"}) {
			t.Fatalf("commands = %v", got)
		}
	})

	t.Run("UIDPLUS COPY disconnect before reply marks unknown without replay", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapUIDPlus)
		uids, validity := appendBatchMessages(t, srv, "INBOX", count)
		var copyCalls atomic.Int32
		commands, logins := observeMove(t, srv, s, func(_ int, line string) bool {
			return moveCommand(line) == "UID COPY" && copyCalls.Add(1) == 2
		}, imapProxyScript{reply: func(line string, hangup bool) string {
			if hangup {
				return ""
			}
			return line
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 50 || res.Unknown != 50 || res.Skipped != 10 || res.Results[50].Code != "mail_move_unknown" {
			t.Fatalf("UIDPLUS COPY lost = %+v", res)
		}
		if got := commands(); !slices.Equal(got, []string{"UID COPY", "UID STORE", "UID EXPUNGE", "UID COPY"}) || logins.Load() != 1 {
			t.Fatalf("commands=%v logins=%d", got, logins.Load())
		}
	})

	t.Run("UIDPLUS EXPUNGE failure after COPY preserves COPYUID on partial items", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapUIDPlus)
		uids, validity := appendBatchMessages(t, srv, "INBOX", count)
		var expungeCalls atomic.Int32
		commands, logins := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if moveCommand(line) == "UID EXPUNGE" && expungeCalls.Add(1) == 2 {
				return strings.Fields(line)[0] + " NO expunge failed\r\n"
			}
			return ""
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Moved != 50 || res.Partial != 50 || res.Skipped != 10 {
			t.Fatalf("partial counts = %+v", res)
		}
		for i := 50; i < 100; i++ {
			item := res.Results[i]
			if item.Status != BatchMovePartial || item.Code != "mail_move_partial" || item.DestUID == 0 || item.DestUIDValidity == 0 {
				t.Fatalf("partial item[%d] = %+v, want partial with preserved COPYUID", i, item)
			}
		}
		if got := commands(); !slices.Equal(got, []string{"UID COPY", "UID STORE", "UID EXPUNGE", "UID COPY", "UID STORE", "UID EXPUNGE"}) || logins.Load() != 1 {
			t.Fatalf("commands=%v logins=%d", got, logins.Load())
		}
	})

	t.Run("UIDPLUS chunk 0 partial returns HTTP 200 preserving COPYUID", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapUIDPlus)
		uids, validity := appendBatchMessages(t, srv, "INBOX", 60)
		observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if moveCommand(line) == "UID STORE" {
				return strings.Fields(line)[0] + " NO store failed\r\n"
			}
			return ""
		}})
		res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}))
		if res.Partial != 50 || res.Skipped != 10 || res.Results[0].DestUID == 0 || res.Results[0].DestUIDValidity == 0 {
			t.Fatalf("chunk 0 partial = %+v", res)
		}
	})
}

func TestBatchMoveExhaustedReconnectKeepsSkippedDiagnostic(t *testing.T) {
	srv, s := moveServer(t, imap.CapMove)
	uids, validity := appendBatchMessages(t, srv, "INBOX", 110)
	commands, logins := observeMove(t, srv, s, nil, imapProxyScript{})
	s.beforeBatchChunk = func(chunk int, c *imapclient.Client) {
		// The second chunk uses the only reconnect. The third must stay unwritten.
		if chunk > 0 {
			_ = c.Close()
			<-c.Closed()
		}
	}
	res := decodeBatchMove(t, postBatchMoveWithLang(t, s, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
		UIDs:        uids,
	}, i18n.Ja))
	if res.Moved != 100 || res.Skipped != 10 || logins.Load() != 2 || !slices.Equal(commands(), []string{"UID MOVE", "UID MOVE"}) {
		t.Fatalf("moved=%d skipped=%d logins=%d commands=%v", res.Moved, res.Skipped, logins.Load(), commands())
	}
	want := i18n.T(i18n.Ja, "mail-errors.unreachable")
	for i, item := range res.Results[100:] {
		if item.UID != uids[100+i] || item.Status != BatchMoveSkipped || item.Code != "mail_unreachable" || item.Message != want {
			t.Fatalf("skipped item = %+v, want mail_unreachable and %q", item, want)
		}
	}
}

func TestBatchMovePreWriteReconnectAndValidityRecheck(t *testing.T) {
	const count = 60 // 2 chunks: 50 + 10

	for _, mode := range []string{"ok", "validity_changed", "destination_deleted"} {
		t.Run("disconnect before chunk 2: "+mode, func(t *testing.T) {
			srv, s := moveServer(t, imap.CapMove)
			uids, validity := appendBatchMessages(t, srv, "INBOX", count)
			var bumpValidity atomic.Bool
			commands, logins := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
				if bumpValidity.Load() && strings.Contains(line, "[UIDVALIDITY ") {
					return fmt.Sprintf("* OK [UIDVALIDITY %d] UIDs valid\r\n", validity+1)
				}
				return line
			}})
			s.beforeBatchChunk = func(chunk int, c *imapclient.Client) {
				if chunk != 1 {
					return
				}
				if mode == "validity_changed" {
					bumpValidity.Store(true)
				} else if mode == "destination_deleted" {
					if err := srv.user.Delete("Archive"); err != nil {
						t.Errorf("delete Archive: %v", err)
					}
				}
				_ = c.Close()
				<-c.Closed()
			}
			res := decodeBatchMove(t, postBatchMove(t, s, BatchMoveRequest{
				MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
				UIDs:        uids,
			}))
			if logins.Load() != 2 {
				t.Fatalf("logins = %d, want 2 (1 reconnect before chunk 2)", logins.Load())
			}
			switch mode {
			case "ok":
				if res.Moved != 60 || moveBoxCount(t, srv, "Archive") != 60 {
					t.Fatalf("reconnected batch = %+v", res)
				}
				if got := commands(); !slices.Equal(got, []string{"UID MOVE", "UID MOVE"}) {
					t.Fatalf("commands = %v", got)
				}
			case "validity_changed":
				if res.Moved != 50 || res.Skipped != 10 || res.Results[50].Code != "mail_uid_validity_changed" || res.Results[50].Message == "" {
					t.Fatalf("validity changed on reconnect = %+v", res)
				}
				if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) {
					t.Fatalf("changed validity still wrote chunk 2: %v", got)
				}
			case "destination_deleted":
				if res.Moved != 50 || res.Skipped != 10 || res.Results[50].Code != "mailbox_not_found" {
					t.Fatalf("deleted dest on reconnect = %+v", res)
				}
				if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) {
					t.Fatalf("missing dest still wrote chunk 2: %v", got)
				}
			}
		})
	}

	t.Run("disconnect before chunk 0 with changed validity returns HTTP 409", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", 5)
		var bumpValidity atomic.Bool
		commands, logins := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			if bumpValidity.Load() && strings.Contains(line, "[UIDVALIDITY ") {
				return fmt.Sprintf("* OK [UIDVALIDITY %d] UIDs valid\r\n", validity+1)
			}
			return line
		}})
		s.beforeBatchChunk = func(chunk int, c *imapclient.Client) {
			if chunk == 0 {
				bumpValidity.Store(true)
				_ = c.Close()
				<-c.Closed()
			}
		}
		requireMoveHTTPCode(t, postBatchMove(t, s, BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		}), http.StatusConflict, "mail_uid_validity_changed")
		if logins.Load() != 2 || len(commands()) != 0 {
			t.Fatalf("logins=%d commands=%v", logins.Load(), commands())
		}
	})
}

func TestBatchMovePrepareMoveAndApproval(t *testing.T) {
	t.Run("trilingual summary, lock released before apply, single-use, missing reported", func(t *testing.T) {
		for _, tc := range []struct {
			lang       i18n.Lang
			wantHeader string
			wantMore   string
		}{
			{i18n.En, `Move 7 emails in "me@example.com" from "INBOX" to "Archive" (2 missing skipped)`, "... and 2 more"},
			{i18n.ZhHans, `将 "me@example.com" 中的 7 封邮件从 "INBOX" 移到 "Archive"（跳过 2 封已不存在的邮件）`, "……其余 2 封已省略"},
			{i18n.Ja, `"me@example.com" の 7 通のメールを "INBOX" から "Archive" に移動（見つからない 2 通をスキップ）`, "…ほか 2 通は省略"},
		} {
			t.Run(string(tc.lang), func(t *testing.T) {
				srv, s := moveServer(t, imap.CapMove)
				uids, validity := appendBatchMessages(t, srv, "INBOX", 7)
				commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})

				reqUIDs := append(slices.Clone(uids), 9991, 9992)
				args, _ := json.Marshal(map[string]any{
					"account_id":   "acc_test",
					"mailbox":      "INBOX",
					"uids":         reqUIDs,
					"uid_validity": validity,
					"to":           "archive",
				})
				ctx := i18n.With(context.Background(), tc.lang)
				summary, apply, err := s.PrepareMove(ctx, args)
				if err != nil || len(commands()) != 0 {
					t.Fatalf("PrepareMove err=%v commands=%v", err, commands())
				}
				lines := strings.Split(summary, "\n")
				// 1 header + 5 preview items + 1 overflow line = 7 lines
				if len(lines) != 7 {
					t.Fatalf("summary lines=%d want 7:\n%s", len(lines), summary)
				}
				if lines[0] != tc.wantHeader || lines[6] != tc.wantMore {
					t.Fatalf("header=%q more=%q\nwant header=%q more=%q", lines[0], lines[6], tc.wantHeader, tc.wantMore)
				}
				if !strings.Contains(lines[1], `"Sender 1 <sender1@example.com>"`) || !strings.Contains(lines[1], `"Subject 1"`) {
					t.Fatalf("preview line 1 = %q", lines[1])
				}

				// Verify accountLock was released while waiting for approval: another read succeeds immediately.
				if _, err := s.Mailboxes(ctx, "acc_test"); err != nil {
					t.Fatalf("accountLock held while waiting for approval: %v", err)
				}

				outcome, err := apply(ctx)
				if err != nil || outcome.Batch == nil {
					t.Fatalf("apply outcome=%+v err=%v", outcome, err)
				}
				if outcome.Batch.Total != 9 || outcome.Batch.Moved != 7 || outcome.Batch.Missing != 2 || outcome.Batch.Mailbox != "Archive" {
					t.Fatalf("batch outcome = %+v", outcome.Batch)
				}
				// Second apply must fail with approval_required and issue zero extra writes.
				_, err = apply(ctx)
				requireMoveCode(t, err, "approval_required")
				if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) {
					t.Fatalf("commands = %v", got)
				}
			})
		}
	})

	t.Run("all missing returns 404 without card", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		_, validity := appendBatchMessages(t, srv, "INBOX", 1)
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
		args := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uids":[9991,9992],"uid_validity":%d,"to":"archive"}`, validity))
		_, _, err := s.PrepareMove(context.Background(), args)
		requireMoveCode(t, err, "message_not_found")
		if len(commands()) != 0 {
			t.Fatalf("commands = %v", commands())
		}
	})

	t.Run("binds resolved destination and rechecks UIDVALIDITY on approval", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
		if err := srv.user.Create("Other", nil); err != nil {
			t.Fatal(err)
		}
		uids, validity := appendBatchMessages(t, srv, "INBOX", 3)
		var shifted atomic.Bool
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			if shifted.Load() {
				return injectListAttr(line, `"Other"`, `\Archive`)
			}
			return line
		}})
		args, _ := json.Marshal(map[string]any{
			"account_id":   "acc_test",
			"mailbox":      "INBOX",
			"uids":         uids,
			"uid_validity": validity,
			"to":           "archive",
		})
		ctx := i18n.With(context.Background(), i18n.En)
		summary, apply, err := s.PrepareMove(ctx, args)
		if err != nil || !strings.Contains(summary, `to "Archive"`) || len(commands()) != 0 {
			t.Fatalf("preview err=%v summary=%q commands=%v", err, summary, commands())
		}
		shifted.Store(true)
		outcome, err := apply(ctx)
		if err != nil || outcome.Batch == nil || outcome.Batch.Mailbox != "Archive" || outcome.Batch.Moved != 3 || moveBoxCount(t, srv, "Other") != 0 {
			t.Fatalf("shifted apply outcome=%+v err=%v Other=%d", outcome, err, moveBoxCount(t, srv, "Other"))
		}
	})

	t.Run("uid and uids mutual exclusion and direct CallRef gate", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", 2)
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
		ctx := i18n.With(context.Background(), i18n.En)

		// Both uid and uids -> invalid_params
		both := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uid":%d,"uids":[%d],"uid_validity":%d,"to":"archive"}`, uids[0], uids[1], validity))
		if _, _, err := s.PrepareMove(ctx, both); err == nil || moveResponseError(err).Code() != "invalid_params" {
			t.Fatalf("both uid and uids err = %v, want invalid_params", err)
		}
		// Neither uid nor uids -> invalid_params
		neither := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uid_validity":%d,"to":"archive"}`, validity))
		if _, _, err := s.PrepareMove(ctx, neither); err == nil || moveResponseError(err).Code() != "invalid_params" {
			t.Fatalf("neither uid nor uids err = %v, want invalid_params", err)
		}

		// Batch via CallRef: nil approve refused, false approve refused, true approve moves once and returns BatchMoveResult JSON.
		batchArgs := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uids":[%d,%d],"uid_validity":%d,"to":"archive"}`, uids[0], uids[1], validity))
		if out, _ := s.CallRef(ctx, ToolMove, batchArgs, nil); !out.IsError || len(commands()) != 0 {
			t.Fatalf("nil approve = %+v cmds=%v", out, commands())
		}
		if out, _ := s.CallRef(ctx, ToolMove, batchArgs, func(context.Context, string, json.RawMessage) bool { return false }); !out.IsError || len(commands()) != 0 {
			t.Fatalf("declined approve = %+v cmds=%v", out, commands())
		}
		out, ref := s.CallRef(ctx, ToolMove, batchArgs, func(_ context.Context, summary string, got json.RawMessage) bool {
			if !strings.HasPrefix(summary, `Move 2 emails in "me@example.com" from "INBOX" to "Archive"`) || !bytes.Equal(got, batchArgs) || len(commands()) != 0 {
				t.Errorf("unexpected summary=%q got=%s cmds=%v", summary, got, commands())
				return false
			}
			return true
		})
		if out.IsError || ref != "" {
			t.Fatalf("approved CallRef = %+v ref=%q", out, ref)
		}
		var res BatchMoveResult
		if err := json.Unmarshal([]byte(out.Content[0].Text), &res); err != nil || res.Moved != 2 || res.Total != 2 {
			t.Fatalf("batch CallRef JSON = %q err=%v", out.Content[0].Text, err)
		}
	})
}

func TestBatchMoveCancelBetweenChunksAndLargePreview(t *testing.T) {
	t.Run("context cancel between chunks preserves moved chunk and skips remaining", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", 60) // 2 chunks: 50 + 10
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s.beforeBatchChunk = func(chunk int, _ *imapclient.Client) {
			if chunk == 1 {
				cancel()
			}
		}
		res, err := s.moveMessages(ctx, "acc_test", BatchMoveRequest{
			MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleArchive)},
			UIDs:        uids,
		})
		if err != nil {
			t.Fatalf("cancel after chunk 0 should return partial BatchMoveResult, got err=%v", err)
		}
		if res.Total != 60 || res.Moved != 50 || res.Skipped != 10 || res.Results[0].DestUID == 0 || res.Results[50].Status != BatchMoveSkipped {
			t.Fatalf("canceled between chunks = %+v", res)
		}
		if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) {
			t.Fatalf("commands = %v, want single UID MOVE", got)
		}
	})

	t.Run("preview over 100 UIDs chunks FETCH ENVELOPE and handles post-preview missing UID", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		uids, validity := appendBatchMessages(t, srv, "INBOX", 125)
		var fetchCount atomic.Int32
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if moveCommand(line) == "UID FETCH" {
				fetchCount.Add(1)
			}
			return ""
		}})
		args, _ := json.Marshal(map[string]any{
			"account_id":   "acc_test",
			"mailbox":      "INBOX",
			"uids":         uids,
			"uid_validity": validity,
			"to":           "archive",
		})
		ctx := i18n.With(context.Background(), i18n.En)
		summary, apply, err := s.PrepareMove(ctx, args)
		if err != nil || len(commands()) != 0 {
			t.Fatalf("PrepareMove 125 err=%v cmds=%v", err, commands())
		}
		if fetchCount.Load() != 2 {
			t.Fatalf("preview FETCH count = %d, want 2 (100 + 25)", fetchCount.Load())
		}
		if !strings.HasPrefix(summary, `Move 125 emails in "me@example.com" from "INBOX" to "Archive"`) || !strings.HasSuffix(summary, "... and 120 more") {
			t.Fatalf("unexpected 125-item summary:\n%s", summary)
		}

		// Delete one message on the server between PrepareMove and apply; apply should move the remaining 124 and mark 1 missing.
		if _, err := s.moveMessage(ctx, "acc_test", uids[124], MoveRequest{Mailbox: "INBOX", UIDValidity: validity, To: string(RoleTrash)}); err != nil {
			t.Fatalf("pre-delete msg: %v", err)
		}
		outcome, err := apply(ctx)
		if err != nil || outcome.Batch == nil {
			t.Fatalf("apply 124 err=%v outcome=%+v", err, outcome)
		}
		if outcome.Batch.Total != 125 || outcome.Batch.Moved != 124 || outcome.Batch.Missing != 1 || outcome.Batch.Results[124].Status != BatchMoveMissing {
			t.Fatalf("post-preview missing batch = %+v", outcome.Batch)
		}
	})
}
