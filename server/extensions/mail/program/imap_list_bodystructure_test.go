package program

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func TestListMessagesMalformedBodyStructure(t *testing.T) {
	const malformed = `(("TEXT" "PLAIN" NIL NIL NIL "7BIT" 12 1)("MESSAGE" "GLOBAL" NIL NIL NIL "7BIT" 42 NIL NIL 2) "MIXED")`
	const newValidity = 1_000_000_000
	for _, tc := range []struct {
		name, structure string
		resetValidity   bool
	}{
		{name: "nested message", structure: malformed},
		{name: "top-level NIL", structure: "NIL"},
		{name: "unpaired parameter", structure: `("TEXT" "PLAIN" ("CHARSET") NIL NIL "7BIT" 12 1)`},
		{name: "UID validity changed", structure: malformed, resetValidity: true},
		{name: "healthy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestIMAP(t)
			s := newServiceWithAccount(t, srv)
			s.fetch.batch = 2
			withFile := bodyMessage("Test Mail", "multipart/mixed", "parts", bodyPlainPart+"Receipt body", bodyPhotoPart,
				"Content-Type: application/pdf\r\nContent-Disposition: attachment; filename=receipt.pdf\r\n\r\nPDF")
			srv.appendMessage(t, "INBOX", rawMessage("Old", "sender@example.com", "Old body"))
			srv.appendMessage(t, "INBOX", withFile, imap.FlagSeen, imap.FlagAnswered, imap.FlagFlagged)
			srv.appendMessage(t, "INBOX", rawMessage("Plain", "sender@example.com", "Plain body"))
			srv.appendMessage(t, "INBOX", withFile)

			var mu sync.Mutex
			var fetches []string
			searches := 0
			var selectsSeen atomic.Int32
			proxy := newScriptedIMAPProxy(t, serverAddr(srv.host, srv.port), nil, imapProxyScript{
				before: func(line string) string {
					if selects(line) {
						selectsSeen.Add(1)
					}
					fields := strings.Fields(line)
					if len(fields) < 4 || fields[1] != "UID" {
						return ""
					}
					mu.Lock()
					defer mu.Unlock()
					switch fields[2] {
					case "SEARCH":
						searches++
					case "FETCH":
						set := fields[3]
						structure := strings.Contains(line, "BODYSTRUCTURE")
						fetches = append(fetches, fmt.Sprintf("%s structure=%t", set, structure))
						if tc.structure != "" && set == "1:2" && structure {
							return fmt.Sprintf("* 2 FETCH (UID 2 BODYSTRUCTURE %s)\r\n%s OK FETCH\r\n", tc.structure, fields[0])
						}
					}
					return ""
				},
				reply: func(line string, _ bool) string {
					if tc.resetValidity && selectsSeen.Load() > 1 && strings.HasPrefix(line, "* OK [UIDVALIDITY ") {
						return fmt.Sprintf("* OK [UIDVALIDITY %d] UIDs changed\r\n", newValidity)
					}
					return line
				},
			})
			logins := countLogins(s, proxy.ln.Addr().String())
			res, err := s.ListMessages(context.Background(), ListOptions{AccountID: "acc_test"})
			if err != nil {
				t.Fatalf("list mailbox: %v", err)
			}
			if want := []string{"Receipt", "Plain", "Receipt", "Old"}; !reflect.DeepEqual(subjectsOf(res.Messages), want) {
				t.Fatalf("messages = %+v, want %v", res.Messages, want)
			}
			if res.Messages[0].HasAttach != !tc.resetValidity || res.Messages[1].HasAttach || res.Messages[3].HasAttach {
				t.Fatalf("attachment indicators for healthy messages: %+v", res.Messages)
			}
			m := res.Messages[2]
			if m.UID != 2 || m.Mailbox != "INBOX" || m.Snippet != "Receipt body" || m.MessageID != "receipt@example.com" ||
				m.From.Email != "sender@example.com" || len(m.To) != 1 || m.To[0].Email != "me@example.com" ||
				m.Date != "2026-11-12T01:41:00Z" || !m.Seen || !m.Answered || !m.Flagged || m.HasAttach != (tc.structure == "") {
				t.Fatalf("summary = %+v", m)
			}
			wantFetches := []string{"3:4 structure=true", "1:2 structure=true"}
			wantLogins := int32(1)
			wantSearches := 1
			if tc.resetValidity {
				if res.UIDValidity != newValidity {
					t.Fatalf("UIDVALIDITY = %d, want %d from the new connection", res.UIDValidity, newValidity)
				}
				wantFetches = append(wantFetches, "3:4 structure=false")
				wantSearches++
			}
			if tc.structure != "" {
				wantFetches = append(wantFetches, "1:2 structure=false")
				wantLogins++
			}
			mu.Lock()
			defer mu.Unlock()
			if searches != wantSearches || !reflect.DeepEqual(fetches, wantFetches) || logins.Load() != wantLogins {
				t.Fatalf("%d searches, fetched %v, %d logins, want %d, %v, %d", searches, fetches, logins.Load(), wantSearches, wantFetches, wantLogins)
			}
		})
	}
}

func TestListMessagesBodyStructureTransportRetry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		malformed bool
		wantFetch []bool // BODYSTRUCTURE on each summary FETCH
	}{
		{name: "connection keeps dropping", wantFetch: []bool{true, true}},
		{name: "parser failure after transport retry", malformed: true, wantFetch: []bool{true, true, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestIMAP(t)
			s := newServiceWithAccount(t, srv)
			srv.appendMessage(t, "INBOX", rawMessage("Memo", "sender@example.com", "Memo body"))

			var mu sync.Mutex
			var fetches []bool
			var truncating atomic.Bool
			proxy := newScriptedIMAPProxy(t, serverAddr(srv.host, srv.port), func(conn int, line string) bool {
				return (!tc.malformed || conn == 1) && strings.Contains(line, " UID FETCH ")
			}, imapProxyScript{
				before: func(line string) string {
					if !strings.Contains(line, " UID FETCH ") {
						return ""
					}
					mu.Lock()
					defer mu.Unlock()
					structure := strings.Contains(line, "BODYSTRUCTURE")
					fetches = append(fetches, structure)
					if tc.malformed && len(fetches) > 1 && structure {
						return "* 1 FETCH (UID 1 BODYSTRUCTURE NIL)\r\n"
					}
					return ""
				},
				reply: func(line string, hangup bool) string {
					if hangup {
						truncating.Store(false)
						return ""
					}
					if strings.HasPrefix(line, "* 1 FETCH (") && strings.Contains(line, "BODYSTRUCTURE") {
						truncating.Store(true)
						return `* 1 FETCH (UID 1 BODYSTRUCTURE ("TEXT" `
					}
					if truncating.Load() {
						return ""
					}
					return line
				},
			})
			logins := countLogins(s, proxy.ln.Addr().String())

			opts := ListOptions{AccountID: "acc_test", Query: "memo"}
			if tc.malformed {
				other := newTestIMAP(t)
				a := other.testAccount()
				a.ID = "other"
				s.mu.Lock()
				s.accts[a.ID.String()] = a
				s.mu.Unlock()
				other.appendMessage(t, "INBOX", rawMessage("Other memo", "sender@example.com", "Other body"))
				proxyDial := s.imapDial
				proxiedID := opts.AccountID
				s.imapDial = func(a *MailAccount) (*imapclient.Client, error) {
					if a.ID == proxiedID {
						return proxyDial(a)
					}
					return dialAndLogin(a, "", nil)
				}
				opts.AccountID = ""
			}
			res, err := s.ListMessages(context.Background(), opts)
			if tc.malformed {
				if err != nil || res == nil {
					t.Fatalf("combined search = %+v, %v, want both accounts", res, err)
				}
				subjects := subjectsOf(res.Messages)
				slices.Sort(subjects)
				if !slices.Equal(subjects, []string{"Memo", "Other memo"}) {
					t.Fatalf("combined search subjects = %v, want both memos", subjects)
				}
			} else {
				var unreachable *UnreachableError
				var step *stepError
				if res != nil || !errors.As(err, &unreachable) || !errors.As(err, &step) ||
					!strings.Contains(step.Unwrap().Error(), "in body-type-1part: unexpected EOF") {
					t.Fatalf("list = %+v, error %v, cause %v, want truncated BODYSTRUCTURE transport failure", res, err, step)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(fetches, tc.wantFetch) || int(logins.Load()) != len(tc.wantFetch) {
				t.Fatalf("BODYSTRUCTURE per fetch = %v, logins = %d, want %v and %d", fetches, logins.Load(), tc.wantFetch, len(tc.wantFetch))
			}
		})
	}
}
