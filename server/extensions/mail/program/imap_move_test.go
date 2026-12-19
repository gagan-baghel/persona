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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

func moveServer(t *testing.T, capabilities ...imap.Cap) (*testIMAP, *Service) {
	t.Helper()
	caps := imap.CapSet{imap.CapIMAP4rev1: {}}
	for _, capability := range capabilities {
		caps[capability] = struct{}{}
	}
	srv := newTestIMAPCaps(t, caps)
	return srv, newServiceWithAccount(t, srv)
}

func testMoveRequest(t *testing.T, srv *testIMAP, mailbox string) (uint32, MoveRequest) {
	t.Helper()
	uid := srv.appendMessage(t, mailbox, rawMessage("Move this", "a@example.com", "body"))
	status, err := srv.user.Status(mailbox, &imap.StatusOptions{UIDValidity: true})
	if err != nil {
		t.Fatal(err)
	}
	return uint32(uid), MoveRequest{Mailbox: mailbox, UIDValidity: status.UIDValidity, To: string(RoleArchive)}
}

func moveBoxCount(t *testing.T, srv *testIMAP, mailbox string) uint32 {
	t.Helper()
	st, err := srv.user.Status(mailbox, &imap.StatusOptions{NumMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	return *st.NumMessages
}

func postMove(t *testing.T, srv *Service, uid uint32, req MoveRequest) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/mail/messages/acc_test/%d/move", uid), bytes.NewReader(raw))
	srv.Handler().ServeHTTP(w, r)
	return w
}

func requireMoveCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || moveResponseError(err).Code() != want {
		t.Fatalf("move error = %v, want %s", err, want)
	}
}

func requireMoveHTTPCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct{ Code string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != status || body.Code != code {
		t.Fatalf("HTTP %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
}

func moveCommand(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	if fields[1] == "UID" && len(fields) >= 3 {
		return "UID " + fields[2]
	}
	return fields[1]
}

func observeMove(t *testing.T, srv *testIMAP, s *Service, after func(int, string) bool, script imapProxyScript) (func() []string, *atomic.Int32) {
	t.Helper()
	var mu sync.Mutex
	var commands []string
	before := script.before
	script.before = func(line string) string {
		cmd := moveCommand(line)
		switch cmd {
		case "UID MOVE", "UID COPY", "UID STORE", "UID EXPUNGE", "EXPUNGE":
			mu.Lock()
			commands = append(commands, cmd)
			mu.Unlock()
		}
		if before != nil {
			return before(line)
		}
		return ""
	}
	proxy := newScriptedIMAPProxy(t, serverAddr(srv.host, srv.port), after, script)
	logins := countLogins(s, proxy.ln.Addr().String())
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(commands)
	}, logins
}

func TestMailMoveProtocolAndUndo(t *testing.T) {
	for _, tc := range []struct {
		name string
		caps []imap.Cap
		want []string
	}{
		{"native", []imap.Cap{imap.CapMove, imap.CapUIDPlus}, []string{"UID MOVE"}},
		{"rev2", []imap.Cap{imap.CapIMAP4rev2}, []string{"UID MOVE"}},
		{"UIDPLUS", []imap.Cap{imap.CapUIDPlus}, []string{"UID COPY", "UID STORE", "UID EXPUNGE"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, tc.caps...)
			uid, req := testMoveRequest(t, srv, "INBOX")
			req.To = string(RoleTrash)
			srv.appendMessage(t, "INBOX", rawMessage("Keep in inbox", "a@example.com", "body"), imap.FlagDeleted)
			srv.appendMessage(t, "Trash", rawMessage("Keep in trash", "a@example.com", "body"), imap.FlagDeleted)
			var extended atomic.Bool
			commands, _ := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
				if isListReturn([]byte(line)) {
					extended.Store(true)
				}
				return ""
			}})
			r := postMove(t, s, uid, req)
			var moved MoveResult
			if err := json.Unmarshal(r.Body.Bytes(), &moved); r.Code != http.StatusOK || err != nil || moved.Mailbox != "Trash" || moved.UID == 0 || moved.UIDValidity == 0 {
				t.Fatalf("move: HTTP %d %s (%v)", r.Code, r.Body, err)
			}
			if got := commands(); !slices.Equal(got, tc.want) {
				t.Fatalf("move commands = %v, want %v", got, tc.want)
			}
			if got := moveBoxCount(t, srv, "INBOX"); got != 1 {
				t.Fatalf("INBOX count = %d, want the other deleted message", got)
			}
			r = postMove(t, s, moved.UID, MoveRequest{Mailbox: moved.Mailbox, UIDValidity: moved.UIDValidity, ToMailbox: req.Mailbox})
			if r.Code != http.StatusOK || moveBoxCount(t, srv, "INBOX") != 2 || moveBoxCount(t, srv, "Trash") != 1 {
				t.Fatalf("undo: HTTP %d %s; INBOX %d, Trash %d", r.Code, r.Body, moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, "Trash"))
			}
			if got := commands(); !slices.Equal(got, append(slices.Clone(tc.want), tc.want...)) {
				t.Fatalf("undo commands = %v", got)
			}
			if tc.name == "UIDPLUS" && extended.Load() {
				t.Fatal("sent LIST RETURN without LIST-EXTENDED")
			}
		})
	}
}

func TestMailMoveRefusals(t *testing.T) {
	t.Run("UID validity changed and the UID was reused", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapUIDPlus)
		uid, req := testMoveRequest(t, srv, "Drafts")
		if err := srv.user.Delete("Drafts"); err != nil {
			t.Fatal(err)
		}
		if err := srv.user.Create("Drafts", nil); err != nil {
			t.Fatal(err)
		}
		if got := srv.appendMessage(t, "Drafts", rawMessage("Replacement", "a@example.com", "body")); uint32(got) != uid {
			t.Fatalf("recreated mailbox's UID = %d, want %d", got, uid)
		}
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
		requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusConflict, "mail_uid_validity_changed")
		if got := commands(); len(got) != 0 {
			t.Fatalf("changed UID validity issued writes: %v", got)
		}
	})
	for _, tc := range []struct {
		name   string
		change func(*MoveRequest)
		caps   []imap.Cap
		status int
		code   string
	}{
		{"no capabilities", func(*MoveRequest) {}, nil, 422, "unsupported"},
		{"same explicit source", func(r *MoveRequest) { r.To, r.ToMailbox = "", "inbox" }, []imap.Cap{imap.CapMove}, 400, "invalid_params"},
		{"same role source", func(r *MoveRequest) { r.To = string(RoleInbox) }, []imap.Cap{imap.CapMove}, 400, "invalid_params"},
		{"bad role", func(r *MoveRequest) { r.To = string(RoleDrafts) }, []imap.Cap{imap.CapMove}, 400, "invalid_params"},
		{"two destinations", func(r *MoveRequest) { r.ToMailbox = "Trash" }, []imap.Cap{imap.CapMove}, 400, "invalid_params"},
		{"no destination", func(r *MoveRequest) { r.To = "" }, []imap.Cap{imap.CapMove}, 400, "invalid_params"},
		{"no validity", func(r *MoveRequest) { r.UIDValidity = 0 }, []imap.Cap{imap.CapMove}, 400, "invalid_params"},
		{"unknown destination", func(r *MoveRequest) { r.To, r.ToMailbox = "", "Missing" }, []imap.Cap{imap.CapMove}, 404, "mailbox_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, tc.caps...)
			uid, req := testMoveRequest(t, srv, "INBOX")
			tc.change(&req)
			commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
			requireMoveHTTPCode(t, postMove(t, s, uid, req), tc.status, tc.code)
			if got := commands(); len(got) != 0 {
				t.Fatalf("refused move issued writes: %v", got)
			}
		})
	}
}

func TestMailMoveDestination(t *testing.T) {
	srv, s := moveServer(t, imap.CapUIDPlus, imap.CapListExtended, imap.CapSpecialUse)
	if err := srv.user.Create("Filtered", nil); err != nil {
		t.Fatal(err)
	}
	uid, req := testMoveRequest(t, srv, "INBOX")
	req.To = string(RoleJunk)
	observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
		if strings.HasPrefix(line, "* LIST ") && strings.Contains(line, "Filtered") {
			if strings.Contains(line, "()") {
				return strings.Replace(line, "()", `(\Junk)`, 1)
			}
			return strings.Replace(line, "(", `(\Junk `, 1)
		}
		return line
	}})
	result, err := s.moveMessage(context.Background(), "acc_test", uid, req)
	if err != nil || result.Mailbox != "Filtered" || moveBoxCount(t, srv, "Junk") != 0 {
		t.Fatalf("special-use destination = %+v, err = %v", result, err)
	}
}

func TestMailMoveWithoutMatchingCopyUID(t *testing.T) {
	for _, tc := range []struct {
		name string
		resp string
	}{
		{"missing", ""}, {"different source", "[COPYUID 5 99 1] "}, {"ambiguous destination", "[COPYUID 5 1 1:4] "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, imap.CapUIDPlus)
			uid, req := testMoveRequest(t, srv, "INBOX")
			observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
				if start := strings.Index(line, "[COPYUID "); start >= 0 {
					return line[:start] + tc.resp + line[start+strings.Index(line[start:], "]")+2:]
				}
				return line
			}})
			r := postMove(t, s, uid, req)
			if r.Code != http.StatusOK || strings.TrimSpace(r.Body.String()) != `{"mailbox":"Archive"}` || moveBoxCount(t, srv, "Archive") != 1 {
				t.Fatalf("HTTP %d %s, want the destination without a mapped identity", r.Code, r.Body)
			}
		})
	}
}

func injectListAttr(line, match, attr string) string {
	if !strings.HasPrefix(line, "* LIST ") || !strings.Contains(line, match) {
		return line
	}
	if strings.Contains(line, "()") {
		return strings.Replace(line, "()", "("+attr+")", 1)
	}
	return strings.Replace(line, "(", "("+attr+" ", 1)
}

func gmailAllMailMatch(name string) string {
	if prefix, _, ok := strings.Cut(name, "/"); ok {
		return prefix + "/"
	}
	return name
}

func postMoveWithLang(t *testing.T, srv *Service, uid uint32, req MoveRequest, lang i18n.Lang) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/mail/messages/acc_test/%d/move", uid), bytes.NewReader(raw))
	srv.Handler().ServeHTTP(mailLanguageWriter{w, lang}, r)
	return w
}

func TestMailMoveGmailArchive(t *testing.T) {
	for _, tc := range []struct {
		name, provider, auth, host, allMail, source, undoTo string
		caps                                                []imap.Cap
		wantCmds                                            []string
	}{
		{
			name:     "OAuth native All Mail",
			provider: ProviderGmail, auth: AuthOAuth2,
			allMail: "[Gmail]/All Mail", source: "INBOX", undoTo: string(RoleInbox),
			caps:     []imap.Cap{imap.CapMove, imap.CapUIDPlus, imap.CapListExtended, imap.CapSpecialUse},
			wantCmds: []string{"UID MOVE"},
		},
		{
			name:     "app password localized All Mail",
			provider: ProviderGmail, auth: AuthPassword,
			allMail: "[Gmail]/所有邮件", source: "inbox", undoTo: string(RoleInbox),
			caps:     []imap.Cap{imap.CapMove, imap.CapListExtended, imap.CapSpecialUse},
			wantCmds: []string{"UID MOVE"},
		},
		{
			name:     "custom imap.gmail.com UIDPLUS",
			provider: ProviderIMAP, auth: AuthPassword, host: "IMAP.GMAIL.COM",
			allMail: "[Google Mail]/All Mail", source: "INBOX", undoTo: "",
			caps:     []imap.Cap{imap.CapUIDPlus, imap.CapListExtended, imap.CapSpecialUse},
			wantCmds: []string{"UID COPY", "UID STORE", "UID EXPUNGE"},
		},
		{
			name:     "custom imap.googlemail.com native",
			provider: ProviderIMAP, auth: AuthPassword, host: "IMAP.GOOGLEMAIL.COM",
			allMail: "[Google Mail]/All Mail", source: "INBOX", undoTo: string(RoleInbox),
			caps:     []imap.Cap{imap.CapMove, imap.CapListExtended, imap.CapSpecialUse},
			wantCmds: []string{"UID MOVE"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, tc.caps...)
			if err := srv.user.Create(tc.allMail, nil); err != nil {
				t.Fatal(err)
			}
			a := s.accts["acc_test"]
			a.Provider, a.Auth = tc.provider, tc.auth
			if tc.host != "" {
				a.IMAPHost = tc.host
			}
			uid, req := testMoveRequest(t, srv, "INBOX")
			req.Mailbox = tc.source
			allMatch := gmailAllMailMatch(tc.allMail)
			// Even if a user label named "Archive" carries \Archive, Gmail archive must target \All exclusively.
			commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
				line = injectListAttr(line, `"Archive"`, `\Archive`)
				return injectListAttr(line, allMatch, `\All`)
			}})
			r := postMove(t, s, uid, req)
			var moved MoveResult
			if err := json.Unmarshal(r.Body.Bytes(), &moved); r.Code != http.StatusOK || err != nil ||
				moved.Mailbox != tc.allMail || moved.UID == 0 || moved.UIDValidity == 0 {
				t.Fatalf("Gmail archive: HTTP %d %s (%v)", r.Code, r.Body, err)
			}
			if got := commands(); !slices.Equal(got, tc.wantCmds) {
				t.Fatalf("Gmail archive commands = %v, want %v", got, tc.wantCmds)
			}
			if inbox, all, archive := moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, tc.allMail), moveBoxCount(t, srv, "Archive"); inbox != 0 || all != 1 || archive != 0 {
				t.Fatalf("counts after archive: INBOX=%d, AllMail=%d, Archive=%d", inbox, all, archive)
			}
			undoReq := MoveRequest{Mailbox: moved.Mailbox, UIDValidity: moved.UIDValidity}
			if tc.undoTo != "" {
				undoReq.To = tc.undoTo
			} else {
				undoReq.ToMailbox = "INBOX"
			}
			r = postMove(t, s, moved.UID, undoReq)
			if r.Code != http.StatusOK || moveBoxCount(t, srv, "INBOX") != 1 || moveBoxCount(t, srv, tc.allMail) != 0 {
				t.Fatalf("Gmail archive undo: HTTP %d %s; INBOX=%d, AllMail=%d", r.Code, r.Body, moveBoxCount(t, srv, "INBOX"), moveBoxCount(t, srv, tc.allMail))
			}
			// Other roles and explicit destinations remain unchanged on Gmail.
			for _, box := range []string{string(RoleJunk), string(RoleTrash), string(RoleInbox), "explicit"} {
				source := "INBOX"
				if box == string(RoleInbox) {
					source = "Drafts"
				}
				uid, req := testMoveRequest(t, srv, source)
				req.To = box
				if box == "explicit" {
					req.To, req.ToMailbox = "", "Archive"
				}
				if r := postMove(t, s, uid, req); r.Code != http.StatusOK {
					t.Fatalf("%s: HTTP %d %s", box, r.Code, r.Body)
				}
			}
		})
	}
}

func TestMailMoveGmailArchiveRefusals(t *testing.T) {
	t.Run("source is All Mail", func(t *testing.T) {
		for _, allMail := range []string{"[Gmail]/All Mail", "[Gmail]/所有邮件"} {
			t.Run(allMail, func(t *testing.T) {
				srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
				if err := srv.user.Create(allMail, nil); err != nil {
					t.Fatal(err)
				}
				s.accts["acc_test"].Provider = ProviderGmail
				uid, req := testMoveRequest(t, srv, allMail)
				allMatch := gmailAllMailMatch(allMail)
				commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
					return injectListAttr(line, allMatch, `\All`)
				}})
				requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusBadRequest, "invalid_params")
				if got := commands(); len(got) != 0 {
					t.Fatalf("All Mail archive issued writes: %v", got)
				}
			})
		}
	})

	t.Run("non-INBOX source rejected with localized guidance", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
		if err := srv.user.Create("[Gmail]/All Mail", nil); err != nil {
			t.Fatal(err)
		}
		if err := srv.user.Create("Work", nil); err != nil {
			t.Fatal(err)
		}
		s.accts["acc_test"].Provider = ProviderGmail
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			return injectListAttr(line, `[Gmail]/All Mail`, `\All`)
		}})
		for _, source := range []string{"Work", "Archive", "Drafts"} {
			uid, req := testMoveRequest(t, srv, source)
			seen := map[string]bool{}
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				rec := postMoveWithLang(t, s, uid, req, lang)
				requireMoveHTTPCode(t, rec, http.StatusUnprocessableEntity, "unsupported")
				var body struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil ||
					!strings.Contains(body.Error, "INBOX") || !strings.Contains(body.Error, "to_mailbox") {
					t.Fatalf("source=%s lang=%s error = %q (%v)", source, lang, body.Error, err)
				}
				seen[body.Error] = true
			}
			if len(seen) != 3 {
				t.Fatalf("expected 3 localized messages for %s, got %v", source, seen)
			}
		}
		if got := commands(); len(got) != 0 {
			t.Fatalf("non-INBOX Gmail archive issued writes: %v", got)
		}
	})

	t.Run("missing All Mail never falls back to Archive", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
		s.accts["acc_test"].Provider = ProviderGmail
		uid, req := testMoveRequest(t, srv, "INBOX")
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			return injectListAttr(line, `"Archive"`, `\Archive`)
		}})
		requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusNotFound, "mailbox_not_found")
		if got := commands(); len(got) != 0 || moveBoxCount(t, srv, "Archive") != 0 || moveBoxCount(t, srv, "INBOX") != 1 {
			t.Fatalf("commands=%v, Archive=%d, INBOX=%d", got, moveBoxCount(t, srv, "Archive"), moveBoxCount(t, srv, "INBOX"))
		}
	})

	for _, hiddenAttr := range []struct {
		name, attr string
	}{
		{"All Mail Noselect", `\Noselect`},
		{"All Mail NonExistent", `\NonExistent`},
	} {
		t.Run(hiddenAttr.name, func(t *testing.T) {
			srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
			if err := srv.user.Create("[Gmail]/All Mail", nil); err != nil {
				t.Fatal(err)
			}
			s.accts["acc_test"].Provider = ProviderGmail
			uid, req := testMoveRequest(t, srv, "INBOX")
			commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
				line = injectListAttr(line, `[Gmail]/All Mail`, `\All`)
				return injectListAttr(line, `[Gmail]/All Mail`, hiddenAttr.attr)
			}})
			requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusNotFound, "mailbox_not_found")
			if got := commands(); len(got) != 0 {
				t.Fatalf("%s issued writes: %v", hiddenAttr.name, got)
			}
		})
	}

	t.Run("no SPECIAL-USE never guesses by name", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove)
		if err := srv.user.Create("[Gmail]/All Mail", nil); err != nil {
			t.Fatal(err)
		}
		s.accts["acc_test"].Provider = ProviderGmail
		uid, req := testMoveRequest(t, srv, "INBOX")
		var extended atomic.Bool
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
			if isListReturn([]byte(line)) {
				extended.Store(true)
			}
			return ""
		}})
		requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusNotFound, "mailbox_not_found")
		if extended.Load() || len(commands()) != 0 {
			t.Fatalf("extended=%v, commands=%v", extended.Load(), commands())
		}
	})

	t.Run("no MOVE or UIDPLUS capability", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapListExtended, imap.CapSpecialUse)
		if err := srv.user.Create("[Gmail]/All Mail", nil); err != nil {
			t.Fatal(err)
		}
		s.accts["acc_test"].Provider = ProviderGmail
		uid, req := testMoveRequest(t, srv, "INBOX")
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			return injectListAttr(line, `[Gmail]/All Mail`, `\All`)
		}})
		requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusUnprocessableEntity, "unsupported")
		if got := commands(); len(got) != 0 {
			t.Fatalf("unsupported server issued writes: %v", got)
		}
	})

	t.Run("UIDVALIDITY mismatch", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
		if err := srv.user.Create("[Gmail]/All Mail", nil); err != nil {
			t.Fatal(err)
		}
		s.accts["acc_test"].Provider = ProviderGmail
		uid, req := testMoveRequest(t, srv, "INBOX")
		req.UIDValidity++
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			return injectListAttr(line, `[Gmail]/All Mail`, `\All`)
		}})
		requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusConflict, "mail_uid_validity_changed")
		if got := commands(); len(got) != 0 {
			t.Fatalf("stale UIDVALIDITY issued writes: %v", got)
		}
	})
}

func TestMailMoveGmailArchiveConnectionLoss(t *testing.T) {
	for _, tc := range []struct {
		name, command, code string
		caps                []imap.Cap
		drop                bool
	}{
		{"native reply lost", "UID MOVE", "mail_move_unknown", []imap.Cap{imap.CapMove, imap.CapListExtended, imap.CapSpecialUse}, true},
		{"copy acknowledged", "UID COPY", "mail_move_partial", []imap.Cap{imap.CapUIDPlus, imap.CapListExtended, imap.CapSpecialUse}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, tc.caps...)
			const allMail = "[Gmail]/All Mail"
			if err := srv.user.Create(allMail, nil); err != nil {
				t.Fatal(err)
			}
			s.accts["acc_test"].Provider = ProviderGmail
			uid, req := testMoveRequest(t, srv, "INBOX")
			commands, logins := observeMove(t, srv, s, func(conn int, line string) bool {
				return conn == 1 && moveCommand(line) == tc.command
			}, imapProxyScript{reply: func(line string, hangup bool) string {
				if tc.drop && hangup {
					return ""
				}
				return injectListAttr(line, `[Gmail]/All Mail`, `\All`)
			}})
			requireMoveHTTPCode(t, postMove(t, s, uid, req), http.StatusConflict, tc.code)
			var writes int
			for _, cmd := range commands() {
				if cmd == tc.command {
					writes++
				}
			}
			if writes != 1 || logins.Load() != 1 || moveBoxCount(t, srv, allMail) != 1 {
				t.Fatalf("commands=%v, logins=%d, AllMail=%d", commands(), logins.Load(), moveBoxCount(t, srv, allMail))
			}
		})
	}
}

func TestMailMoveGmailArchivePrepareMove(t *testing.T) {
	t.Run("binds localized All Mail and is single-use", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
		const allMail = "[Gmail]/所有邮件"
		if err := srv.user.Create(allMail, nil); err != nil {
			t.Fatal(err)
		}
		if err := srv.user.Create("Other", nil); err != nil {
			t.Fatal(err)
		}
		s.accts["acc_test"].Provider = ProviderGmail
		uid, req := testMoveRequest(t, srv, "INBOX")
		var shifted atomic.Bool
		allMatch := gmailAllMailMatch(allMail)
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
			if shifted.Load() {
				return injectListAttr(line, `"Other"`, `\All`)
			}
			return injectListAttr(line, allMatch, `\All`)
		}})
		ctx := i18n.With(context.Background(), i18n.En)
		args := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uid":%d,"uid_validity":%d,"to":"archive"}`, uid, req.UIDValidity))
		summary, apply, err := s.PrepareMove(ctx, args)
		if err != nil || !strings.Contains(summary, fmt.Sprintf("to %q", allMail)) || len(commands()) != 0 {
			t.Fatalf("preview: summary=%q, err=%v, commands=%v", summary, err, commands())
		}
		shifted.Store(true)
		outcome, err := apply(ctx)
		if err != nil || outcome.Single == nil || outcome.Single.Mailbox != allMail || outcome.Single.UID == 0 || outcome.Single.UIDValidity == 0 {
			t.Fatalf("apply: outcome=%+v, err=%v", outcome, err)
		}
		if moveBoxCount(t, srv, allMail) != 1 || moveBoxCount(t, srv, "Other") != 0 || moveBoxCount(t, srv, "Archive") != 0 {
			t.Fatalf("counts: AllMail=%d, Other=%d, Archive=%d", moveBoxCount(t, srv, allMail), moveBoxCount(t, srv, "Other"), moveBoxCount(t, srv, "Archive"))
		}
		_, err = apply(ctx)
		requireMoveCode(t, err, "approval_required")
		if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) {
			t.Fatalf("approved Gmail archive sent %v", got)
		}
	})

	t.Run("rechecks UIDVALIDITY and destination existence after approval", func(t *testing.T) {
		for _, mode := range []string{"uid_validity", "destination_deleted"} {
			t.Run(mode, func(t *testing.T) {
				srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
				const allMail = "[Gmail]/All Mail"
				if err := srv.user.Create(allMail, nil); err != nil {
					t.Fatal(err)
				}
				s.accts["acc_test"].Provider = ProviderGmail
				uid, req := testMoveRequest(t, srv, "INBOX")
				var bumpValidity atomic.Bool
				commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
					if bumpValidity.Load() && strings.Contains(line, "[UIDVALIDITY ") {
						return fmt.Sprintf("* OK [UIDVALIDITY %d] UIDs valid\r\n", req.UIDValidity+1)
					}
					return injectListAttr(line, `[Gmail]/All Mail`, `\All`)
				}})
				ctx := i18n.With(context.Background(), i18n.En)
				args := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uid":%d,"uid_validity":%d,"to":"archive"}`, uid, req.UIDValidity))
				_, apply, err := s.PrepareMove(ctx, args)
				if err != nil || len(commands()) != 0 {
					t.Fatalf("PrepareMove err=%v, commands=%v", err, commands())
				}
				if mode == "uid_validity" {
					bumpValidity.Store(true)
					_, err = apply(ctx)
					requireMoveCode(t, err, "mail_uid_validity_changed")
				} else {
					if err := srv.user.Delete(allMail); err != nil {
						t.Fatal(err)
					}
					_, err = apply(ctx)
					requireMoveCode(t, err, "mailbox_not_found")
				}
				if got := commands(); len(got) != 0 {
					t.Fatalf("stale approval issued writes: %v", got)
				}
			})
		}
	})

	t.Run("refuses non-INBOX and missing All Mail before showing approval", func(t *testing.T) {
		srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
		if err := srv.user.Create("Work", nil); err != nil {
			t.Fatal(err)
		}
		s.accts["acc_test"].Provider = ProviderGmail
		commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
		ctx := i18n.With(context.Background(), i18n.En)

		workUID, workReq := testMoveRequest(t, srv, "Work")
		args := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"Work","uid":%d,"uid_validity":%d,"to":"archive"}`, workUID, workReq.UIDValidity))
		if _, _, err := s.PrepareMove(ctx, args); err == nil || moveResponseError(err).Code() != "unsupported" {
			t.Fatalf("PrepareMove Work err = %v, want unsupported", err)
		}

		inboxUID, inboxReq := testMoveRequest(t, srv, "INBOX")
		args = json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uid":%d,"uid_validity":%d,"to":"archive"}`, inboxUID, inboxReq.UIDValidity))
		if _, _, err := s.PrepareMove(ctx, args); err == nil || moveResponseError(err).Code() != "mailbox_not_found" {
			t.Fatalf("PrepareMove missing All Mail err = %v, want mailbox_not_found", err)
		}

		if got := commands(); len(got) != 0 {
			t.Fatalf("refused PrepareMove issued writes: %v", got)
		}
	})
}

func TestMailMoveFallbackStopsOnFailure(t *testing.T) {
	steps := []string{"UID COPY", "UID STORE", "UID EXPUNGE"}
	for i, stop := range steps {
		t.Run(stop, func(t *testing.T) {
			srv, s := moveServer(t, imap.CapUIDPlus)
			uid, req := testMoveRequest(t, srv, "INBOX")
			commands, logins := observeMove(t, srv, s, nil, imapProxyScript{before: func(line string) string {
				if moveCommand(line) == stop {
					tag, _, _ := strings.Cut(line, " ")
					return tag + " NO rejected\r\n"
				}
				return ""
			}})
			_, err := s.moveMessage(context.Background(), "acc_test", uid, req)
			if i == 0 {
				requireMoveCode(t, err, "mail_move_failed")
			} else {
				requireMoveCode(t, err, "mail_move_partial")
			}
			if got := commands(); !slices.Equal(got, steps[:i+1]) || logins.Load() != 1 {
				t.Fatalf("commands = %v, logins = %d", got, logins.Load())
			}
		})
	}
}

func TestMailMoveNativeTaggedErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		apply  bool
		status int
		code   string
	}{
		{"BAD before applying", false, http.StatusBadGateway, "mail_move_failed"},
		{"NO after applying", true, http.StatusConflict, "mail_move_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, imap.CapMove)
			uid, req := testMoveRequest(t, srv, "INBOX")
			var moveTag atomic.Pointer[string]
			commands, logins := observeMove(t, srv, s, nil, imapProxyScript{
				before: func(line string) string {
					if moveCommand(line) != "UID MOVE" {
						return ""
					}
					tag, _, _ := strings.Cut(line, " ")
					if !tc.apply {
						return tag + " BAD unsupported arguments\r\n"
					}
					moveTag.Store(&tag)
					return ""
				},
				reply: func(line string, _ bool) string {
					// RFC 6851 §3.3 permits a tagged NO even if a message moved.
					if tag := moveTag.Load(); tag != nil && strings.HasPrefix(line, *tag+" OK ") {
						return *tag + " NO move failed\r\n"
					}
					return line
				},
			})
			requireMoveHTTPCode(t, postMove(t, s, uid, req), tc.status, tc.code)
			if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) || logins.Load() != 1 {
				t.Fatalf("commands = %v, logins = %d; want one UID MOVE without replay", got, logins.Load())
			}
			wantArchive := uint32(0)
			if tc.apply {
				wantArchive = 1
			}
			if archive, inbox := moveBoxCount(t, srv, "Archive"), moveBoxCount(t, srv, "INBOX"); archive != wantArchive || inbox != 1-wantArchive {
				t.Fatalf("archive = %d, inbox = %d; want %d and %d", archive, inbox, wantArchive, 1-wantArchive)
			}
		})
	}
}

func TestMailMoveConnectionLoss(t *testing.T) {
	for _, tc := range []struct {
		name, command, code string
		cap                 imap.Cap
		drop                bool
		logins              int32
	}{
		{"native reply lost", "UID MOVE", "mail_move_unknown", imap.CapMove, true, 1},
		{"copy reply lost", "UID COPY", "mail_move_unknown", imap.CapUIDPlus, true, 1},
		{"copy acknowledged", "UID COPY", "mail_move_partial", imap.CapUIDPlus, false, 1},
		{"safe reconnect before write", "UID FETCH", "", imap.CapUIDPlus, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, s := moveServer(t, tc.cap)
			uid, req := testMoveRequest(t, srv, "INBOX")
			commands, logins := observeMove(t, srv, s, func(conn int, line string) bool {
				return conn == 1 && moveCommand(line) == tc.command
			}, imapProxyScript{reply: func(line string, hangup bool) string {
				if tc.drop && hangup {
					return ""
				}
				return line
			}})
			w := postMove(t, s, uid, req)
			if tc.code == "" {
				if w.Code != http.StatusOK {
					t.Fatalf("pre-write reconnect: HTTP %d %s", w.Code, w.Body)
				}
			} else {
				requireMoveHTTPCode(t, w, http.StatusConflict, tc.code)
			}
			write := "UID COPY"
			if tc.cap == imap.CapMove {
				write = "UID MOVE"
			}
			var writes int
			for _, cmd := range commands() {
				if cmd == write {
					writes++
				}
			}
			if writes != 1 || logins.Load() != tc.logins || moveBoxCount(t, srv, "Archive") != 1 {
				t.Fatalf("commands = %v, logins = %d, copies = %d", commands(), logins.Load(), moveBoxCount(t, srv, "Archive"))
			}
		})
	}
}

func TestMailMoveCancelAndTimeoutAfterCopy(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint("cancel=", canceled), func(t *testing.T) {
			srv, s := moveServer(t, imap.CapUIDPlus)
			uid, req := testMoveRequest(t, srv, "INBOX")
			copyReply := make(chan struct{})
			commands, logins := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
				if strings.Contains(line, "[COPYUID ") {
					close(copyReply)
					return ""
				}
				return line
			}})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if canceled {
				go func() {
					select {
					case <-copyReply:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			_, err := s.moveMessage(ctx, "acc_test", uid, req)
			requireMoveCode(t, err, "mail_move_unknown")
			if got := commands(); !slices.Equal(got, []string{"UID COPY"}) || logins.Load() != 1 || moveBoxCount(t, srv, "Archive") != 1 {
				t.Fatalf("commands = %v, logins = %d, copies = %d", got, logins.Load(), moveBoxCount(t, srv, "Archive"))
			}
		})
	}
}

func TestMailMoveDirectToolNeedsApproval(t *testing.T) {
	srv, s := moveServer(t, imap.CapUIDPlus)
	uid, req := testMoveRequest(t, srv, "INBOX")
	ctx := i18n.With(context.Background(), i18n.En)
	args := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"INBOX","uid":%d,"uid_validity":%d,"to":"archive"}`, uid, req.UIDValidity))
	commands, _ := observeMove(t, srv, s, nil, imapProxyScript{})
	if out, _ := s.CallRef(ctx, ToolMove, args, nil); !out.IsError || len(commands()) != 0 {
		t.Fatalf("ungated tool = %+v, wrote %v", out, commands())
	}
	for _, allow := range []bool{false, true} {
		out, ref := s.CallRef(ctx, ToolMove, args, func(_ context.Context, summary string, got json.RawMessage) bool {
			if summary != "Move an email in \"me@example.com\" from \"INBOX\" to \"Archive\"\nSubject: \"Move this\"" || !bytes.Equal(got, args) || len(commands()) != 0 {
				t.Fatalf("approval summary %q, args %s, premature commands %v", summary, got, commands())
			}
			return allow
		})
		if out.IsError == allow || ref != "" {
			t.Fatalf("approval %v: %+v, ref %q", allow, out, ref)
		}
	}
	if got := commands(); !slices.Equal(got, []string{"UID COPY", "UID STORE", "UID EXPUNGE"}) || moveBoxCount(t, srv, "Archive") != 1 {
		t.Fatalf("commands = %v, copies = %d", got, moveBoxCount(t, srv, "Archive"))
	}
}

func TestMailMoveApprovalBindsDestinationAndRechecksIdentity(t *testing.T) {
	for _, recreate := range []bool{false, true} {
		t.Run(fmt.Sprint("recreate=", recreate), func(t *testing.T) {
			srv, s := moveServer(t, imap.CapMove, imap.CapListExtended, imap.CapSpecialUse)
			if err := srv.user.Create("Other", nil); err != nil {
				t.Fatal(err)
			}
			uid, req := testMoveRequest(t, srv, "Drafts")
			var changed atomic.Bool
			commands, _ := observeMove(t, srv, s, nil, imapProxyScript{reply: func(line string, _ bool) string {
				if changed.Load() && strings.HasPrefix(line, "* LIST ") && strings.Contains(line, "Other") {
					if strings.Contains(line, "()") {
						return strings.Replace(line, "()", `(\Archive)`, 1)
					}
					return strings.Replace(line, "(", `(\Archive `, 1)
				}
				return line
			}})
			ctx := i18n.With(context.Background(), i18n.En)
			args := json.RawMessage(fmt.Sprintf(`{"account_id":"acc_test","mailbox":"Drafts","uid":%d,"uid_validity":%d,"to":"archive"}`, uid, req.UIDValidity))
			summary, apply, err := s.PrepareMove(ctx, args)
			if err != nil || !strings.Contains(summary, `to "Archive"`) || len(commands()) != 0 {
				t.Fatalf("preview: summary = %q, err = %v, commands = %v", summary, err, commands())
			}
			changed.Store(true)
			if recreate {
				if err := srv.user.Delete("Drafts"); err != nil {
					t.Fatal(err)
				}
				if err := srv.user.Create("Drafts", nil); err != nil {
					t.Fatal(err)
				}
				srv.appendMessage(t, "Drafts", rawMessage("Replacement", "a@example.com", "body"))
			}
			outcome, err := apply(ctx)
			if recreate {
				requireMoveCode(t, err, "mail_uid_validity_changed")
				if len(commands()) != 0 {
					t.Fatalf("stale approval issued a write: %v", commands())
				}
				return
			}
			if err != nil || outcome.Single == nil || outcome.Single.Mailbox != "Archive" || moveBoxCount(t, srv, "Other") != 0 {
				t.Fatalf("after the role changed, outcome = %+v, err = %v", outcome, err)
			}
			_, err = apply(ctx)
			requireMoveCode(t, err, "approval_required")
			if got := commands(); !slices.Equal(got, []string{"UID MOVE"}) {
				t.Fatalf("approved move sent %v", got)
			}
		})
	}
}
