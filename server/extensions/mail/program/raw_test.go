package program

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func startRawGmailSearchServer(t *testing.T, respond func(cmd string) []string) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("* OK Gimap ready\r\n"))
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					tag, cmd, ok := strings.Cut(sc.Text(), " ")
					if !ok {
						continue
					}
					if strings.HasPrefix(cmd, "UID SEARCH X-GM-RAW ") {
						for _, line := range respond(cmd) {
							_, _ = c.Write([]byte(line + "\r\n"))
						}
					}
					_, _ = c.Write([]byte(tag + " OK done\r\n"))
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestGmailSearchSortsAndDeduplicatesUIDsForPagination(t *testing.T) {
	ctx := context.Background()

	// Real test IMAP server backs SELECT and FETCH, while the Gmail raw search socket returns
	// descending/unsorted and duplicate * SEARCH responses (permitted by RFC 3501).
	srv := newTestIMAP(t)
	for i := 1; i <= 5; i++ {
		srv.appendMessage(t, "INBOX", fmt.Sprintf("From: alice@example.com\r\nTo: me@example.com\r\nSubject: Hit %d\r\n\r\nbody %d\r\n", i, i))
	}

	rawPort := startRawGmailSearchServer(t, func(cmd string) []string {
		switch {
		case strings.Contains(cmd, " UID 1:3"):
			return []string{"* SEARCH 3 1 2 2"}
		case strings.Contains(cmd, " UID 1:1"):
			return []string{"* SEARCH 1"}
		default:
			return []string{"* SEARCH 5 3 0 1", "* SEARCH 4 3 2"}
		}
	})

	s, err := newTestService(t.TempDir(), newMemRecords())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer s.Close()

	gmailAcct := &MailAccount{
		ID:           "acc_gmail",
		Email:        "me@example.com",
		Username:     "me@example.com",
		Password:     "secret",
		Provider:     ProviderGmail,
		Auth:         AuthPassword,
		IMAPHost:     "127.0.0.1",
		IMAPPort:     rawPort,
		IMAPSecurity: "none",
	}
	s.mu.Lock()
	s.accts[gmailAcct.ID.String()] = gmailAcct
	s.mu.Unlock()
	s.imapDial = func(*MailAccount) (*imapclient.Client, error) {
		a := srv.testAccount()
		return dialAndLogin(a, "", nil)
	}

	uids, err := s.imap().GmailSearch(ctx, gmailAcct, "INBOX", "from:alice@example.com", 0)
	if err != nil {
		t.Fatalf("gmailSearch: %v", err)
	}
	wantUIDs := []imap.UID{1, 2, 3, 4, 5}
	if !slices.Equal(uids, wantUIDs) {
		t.Fatalf("gmailSearch UIDs = %v, want %v", uids, wantUIDs)
	}

	page1, err := s.ListMessages(ctx, ListOptions{AccountID: gmailAcct.ID, Mailbox: "INBOX", Query: "from:alice@example.com", Limit: 2})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if len(page1.Messages) != 2 || page1.Messages[0].UID != 5 || page1.Messages[1].UID != 4 || !page1.HasMore || page1.NextBeforeUID != 4 {
		t.Fatalf("page1 = %+v, want UIDs [5 4], HasMore=true, NextBeforeUID=4", page1)
	}

	page2, err := s.ListMessages(ctx, ListOptions{AccountID: gmailAcct.ID, Mailbox: "INBOX", Query: "from:alice@example.com", Limit: 2, BeforeUID: page1.NextBeforeUID})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if len(page2.Messages) != 2 || page2.Messages[0].UID != 3 || page2.Messages[1].UID != 2 || !page2.HasMore || page2.NextBeforeUID != 2 {
		t.Fatalf("page2 = %+v, want UIDs [3 2], HasMore=true, NextBeforeUID=2", page2)
	}

	page3, err := s.ListMessages(ctx, ListOptions{AccountID: gmailAcct.ID, Mailbox: "INBOX", Query: "from:alice@example.com", Limit: 2, BeforeUID: page2.NextBeforeUID})
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if len(page3.Messages) != 1 || page3.Messages[0].UID != 1 || page3.HasMore {
		t.Fatalf("page3 = %+v, want UIDs [1], HasMore=false", page3)
	}
}

func TestGmailSearchEncodesUTF7MailboxAndUTF8LiteralQuery(t *testing.T) {
	ctx := context.Background()

	type recorded struct {
		selectArg  string
		searchHead string
		searchBody string
		searchTail string
	}

	startStrictServer := func(t *testing.T, rejectSearch bool, uids []imap.UID) (int, *sync.Mutex, *[]recorded) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		t.Cleanup(func() { ln.Close() })

		var mu sync.Mutex
		var recs []recorded
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					_, _ = io.WriteString(c, "* OK Gimap ready\r\n")
					br := bufio.NewReader(c)
					var rec recorded
					for {
						line, err := br.ReadString('\n')
						if err != nil {
							return
						}
						line = strings.TrimRight(line, "\r\n")
						tag, cmd, ok := strings.Cut(line, " ")
						if !ok {
							continue
						}
						// RFC 3501 commands without UTF8=ACCEPT must be 7-bit ASCII on the command line.
						hasNonASCII := false
						for i := 0; i < len(cmd); i++ {
							if cmd[i] >= 0x80 {
								hasNonASCII = true
								break
							}
						}
						if hasNonASCII {
							_, _ = io.WriteString(c, tag+" BAD non-ASCII byte in command line\r\n")
							continue
						}
						switch {
						case strings.HasPrefix(cmd, "LOGIN "):
							_, _ = io.WriteString(c, tag+" OK logged in\r\n")
						case strings.HasPrefix(cmd, "SELECT "):
							arg := strings.TrimPrefix(cmd, "SELECT ")
							rec.selectArg = arg
							_, _ = io.WriteString(c, tag+" OK [READ-WRITE] selected\r\n")
						case strings.HasPrefix(cmd, "UID SEARCH "):
							if rejectSearch {
								_, _ = io.WriteString(c, tag+" NO [BADCHARSET (US-ASCII)] charset unsupported\r\n")
								continue
							}
							rec.searchHead = cmd
							if open := strings.LastIndexByte(cmd, '{'); open >= 0 && strings.HasSuffix(cmd, "}") {
								n, err := strconv.Atoi(cmd[open+1 : len(cmd)-1])
								if err != nil || n < 0 {
									_, _ = io.WriteString(c, tag+" BAD invalid literal length\r\n")
									continue
								}
								_, _ = io.WriteString(c, "+ go ahead\r\n")
								buf := make([]byte, n)
								if _, err := io.ReadFull(br, buf); err != nil {
									return
								}
								tail, err := br.ReadString('\n')
								if err != nil {
									return
								}
								rec.searchBody = string(buf)
								rec.searchTail = strings.TrimRight(tail, "\r\n")
							}
							mu.Lock()
							recs = append(recs, rec)
							mu.Unlock()
							if len(uids) > 0 {
								var parts []string
								for _, u := range uids {
									parts = append(parts, strconv.FormatUint(uint64(u), 10))
								}
								_, _ = io.WriteString(c, "* SEARCH "+strings.Join(parts, " ")+"\r\n")
							}
							_, _ = io.WriteString(c, tag+" OK SEARCH completed\r\n")
						default:
							_, _ = io.WriteString(c, tag+" BAD unknown command\r\n")
						}
					}
				}(conn)
			}
		}()
		return ln.Addr().(*net.TCPAddr).Port, &mu, &recs
	}

	s, err := newTestService(t.TempDir(), newMemRecords())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer s.Close()

	port, mu, recs := startStrictServer(t, false, []imap.UID{9, 4})
	acct := &MailAccount{
		ID:           "acc_gmail_utf8",
		Email:        "me@example.com",
		Username:     "me@example.com",
		Password:     "secret",
		Provider:     ProviderGmail,
		Auth:         AuthPassword,
		IMAPHost:     "127.0.0.1",
		IMAPPort:     port,
		IMAPSecurity: "none",
	}
	registerTestAccount(s, acct)

	cases := []struct {
		name       string
		mailbox    string
		wantSelect string
		query      string
		beforeUID  uint32
	}{
		{
			name:       "ampersand mailbox and UTF-8 query",
			mailbox:    "R&D",
			wantSelect: `"R&-D"`,
			query:      "from:alice@example.com 发票",
		},
		{
			name:       "RFC 3501 modified UTF-7 vector with beforeUID",
			mailbox:    "~peter/mail/台北/日本語",
			wantSelect: `"~peter/mail/&U,BTFw-/&ZeVnLIqe-"`,
			query:      "会议纪要",
			beforeUID:  8,
		},
		{
			name:       "Gmail CJK label and emoji query",
			mailbox:    "[Gmail]/已发送邮件",
			wantSelect: `"[Gmail]/&XfJT0ZABkK5O9g-"`,
			query:      "subject:报告 📎",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			*recs = nil
			mu.Unlock()

			uids, err := s.imap().GmailSearch(ctx, acct, tc.mailbox, tc.query, tc.beforeUID)
			if err != nil {
				t.Fatalf("gmailSearch(%q, %q): %v", tc.mailbox, tc.query, err)
			}
			if !slices.Equal(uids, []imap.UID{4, 9}) {
				t.Fatalf("uids = %v, want [4 9]", uids)
			}

			mu.Lock()
			got := slices.Clone(*recs)
			mu.Unlock()
			if len(got) != 1 {
				t.Fatalf("recorded %d searches, want 1", len(got))
			}
			if got[0].selectArg != tc.wantSelect {
				t.Fatalf("SELECT arg = %s, want %s", got[0].selectArg, tc.wantSelect)
			}
			if !strings.Contains(got[0].searchHead, "CHARSET UTF-8") {
				t.Fatalf("search head %q missing CHARSET UTF-8", got[0].searchHead)
			}
			if got[0].searchBody != tc.query {
				t.Fatalf("literal query = %q, want %q", got[0].searchBody, tc.query)
			}
			if tc.beforeUID > 1 {
				wantRange := fmt.Sprintf("UID 1:%d", tc.beforeUID-1)
				if !strings.Contains(got[0].searchHead, wantRange) && !strings.Contains(got[0].searchTail, wantRange) {
					t.Fatalf("beforeUID range %q missing from head %q / tail %q", wantRange, got[0].searchHead, got[0].searchTail)
				}
			}
		})
	}

	// Early tagged NO before literal continuation must return the server error cleanly without hanging.
	rejectPort, _, _ := startStrictServer(t, true, nil)
	rejectAcct := *acct
	rejectAcct.IMAPPort = rejectPort
	registerTestAccount(s, &rejectAcct)
	if _, err := s.imap().GmailSearch(ctx, &rejectAcct, "INBOX", "发票", 0); err == nil || !strings.Contains(err.Error(), "BADCHARSET") {
		t.Fatalf("early rejection err = %v, want BADCHARSET error", err)
	}
}
