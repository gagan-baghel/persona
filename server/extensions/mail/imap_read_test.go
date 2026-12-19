package mail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

type readerHost struct {
	IMAPHost
	account *MailAccount
	clock   time.Time
	cached  Session
	gate    AccountLock
	grant   *Grant
	dial    func(context.Context, *MailAccount) (*imapclient.Client, error)
	logf    func(string, ...any)
}

func (h *readerHost) Account(string) (*MailAccount, error)     { return h.account, nil }
func (h *readerHost) Turn(string) AccountLock                  { return h.gate }
func (h *readerHost) UpdateSession(_ string, f func(*Session)) { f(&h.cached) }
func (h *readerHost) Grant(*MailAccount) (*Grant, error)       { return h.grant, nil }
func (h *readerHost) RecordLogin(*MailAccount, error) bool     { return true }
func (h *readerHost) Dial(ctx context.Context, a *MailAccount) (*imapclient.Client, error) {
	return h.dial(ctx, a)
}
func (h *readerHost) Now() time.Time                  { return h.clock }
func (h *readerHost) Logf(format string, args ...any) { h.logf(format, args...) }

func newReaderHost(t *testing.T, a *MailAccount) *readerHost {
	return &readerHost{account: a, gate: make(AccountLock, 1), grant: NewGrant(a), logf: t.Logf, clock: time.Now()}
}

// The first connection fails during a fetch, the next answers with a
// malformed BODYSTRUCTURE. The last retry must omit it without searching
// again. After an idle period the server stops answering NOOP.
func TestIMAPReadRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a := &MailAccount{ID: "one", Username: "one", Password: "fixture", IMAPHost: "example.test", IMAPPort: 143, IMAPSecurity: "none"}
	var dials, searches, probes, fetches atomic.Int32
	var wg sync.WaitGroup
	dial := func(context.Context, string) (net.Conn, error) {
		client, peer := net.Pipe()
		n := dials.Add(1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer peer.Close()
			fmt.Fprint(peer, "* OK [CAPABILITY IMAP4rev1] ready\r\n")
			scanner := bufio.NewScanner(peer)
			for scanner.Scan() {
				line := scanner.Text()
				fields := strings.Fields(line)
				switch fields[1] {
				case "CAPABILITY":
					fmt.Fprint(peer, "* CAPABILITY IMAP4rev1\r\n")
				case "LOGIN":
				case "EXAMINE":
					fmt.Fprint(peer, "* 2 EXISTS\r\n* OK [UIDVALIDITY 7] current\r\n")
				case "UID":
					switch fields[2] {
					case "SEARCH":
						searches.Add(1)
						if strings.Contains(line, "UID 1") {
							fmt.Fprint(peer, "* SEARCH 1\r\n")
						} else {
							fmt.Fprint(peer, "* SEARCH 1 2\r\n")
						}
					case "FETCH":
						fetches.Add(1)
						if n == 1 {
							return
						}
						if n == 2 {
							fmt.Fprint(peer, "* 2 FETCH (UID 2 BODYSTRUCTURE NIL)\r\n")
							return
						}
						if strings.Contains(line, "BODYSTRUCTURE") != (n == 4) || !strings.Contains(line, "BODY.PEEK") {
							t.Errorf("dial %d unexpected fetch: %s", n, line)
						}
						fmt.Fprintf(peer, "* %s FETCH (UID %s FLAGS ())\r\n", fields[3], fields[3])
					}
				case "NOOP":
					probes.Add(1)
					_, _ = io.Copy(io.Discard, peer)
					return
				default:
					t.Errorf("unexpected command %q", fields[1])
					return
				}
				fmt.Fprintf(peer, "%s OK done\r\n", fields[0])
			}
		}()
		return client, nil
	}
	host := newReaderHost(t, a)
	host.dial = func(ctx context.Context, a *MailAccount) (*imapclient.Client, error) {
		return DialIMAP(ctx, a, dial, func() (string, error) { return "", nil }, nil)
	}
	s := NewIMAP(host, IMAPLimits{MaxAge: time.Hour, IdleTimeout: 10 * time.Minute, ProbeAfter: time.Minute, ProbeWait: 100 * time.Millisecond})
	defer func() {
		if host.cached.client != nil {
			host.cached.client.Close()
		}
		wg.Wait()
	}()
	opts := ListOptions{AccountID: a.ID, Limit: 1}
	page, err := s.ListMessages(ctx, opts)
	if err != nil || page.UIDValidity != 7 || len(page.Messages) != 1 || page.Messages[0].UID != 2 || !page.HasMore || page.NextBeforeUID != 2 || dials.Load() != 3 || searches.Load() != 1 {
		t.Fatalf("first page %+v %v, dials=%d searches=%d", page, err, dials.Load(), searches.Load())
	}
	host.clock = host.clock.Add(2 * time.Minute)
	opts.BeforeUID = page.NextBeforeUID
	page, err = s.ListMessages(ctx, opts)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].UID != 1 || page.HasMore || probes.Load() != 1 || dials.Load() != 4 {
		t.Fatalf("second page %+v %v, dials=%d probes=%d", page, err, dials.Load(), probes.Load())
	}
	if _, err := s.GetMessage(ctx, "one", 1, "INBOX", 6); err == nil || fetches.Load() != 4 {
		t.Fatalf("stale UID fetched across generations, %v, fetches=%d", err, fetches.Load())
	}
}

func TestIMAPLoginClassification(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  error
		tries int
	}{
		{"refused", &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAuthenticationFailed}, ErrLoginRefused, 1},
		{"disconnected", io.ErrUnexpectedEOF, io.ErrUnexpectedEOF, 2},
		{"cancelled", context.Canceled, context.Canceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &MailAccount{ID: "one"}
			var attempts atomic.Int32
			host := newReaderHost(t, a)
			host.dial = func(context.Context, *MailAccount) (*imapclient.Client, error) { attempts.Add(1); return nil, tc.cause }
			s := NewIMAP(host, IMAPLimits{})
			_, err := s.Mailboxes(t.Context(), "one")
			var lost *UnreachableError
			if !errors.Is(err, tc.want) || !errors.Is(err, tc.cause) || errors.As(err, &lost) != (tc.tries == 2) || int(attempts.Load()) != tc.tries {
				t.Fatalf("got %T %v after %d tries", err, err, attempts.Load())
			}
		})
	}
}
