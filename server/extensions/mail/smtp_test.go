package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
)

// net.Pipe has no send buffer. Closing the peer as soon as it reads one
// body line forces the DATA writer itself to fail, before the final dot.
func TestSMTPDisconnectDuringBodyKeepsIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a := &MailAccount{ID: "one", Email: "sender@example.com", Provider: ProviderOutlook, SMTPHost: "example.test", SMTPPort: 587}
	var dials atomic.Int32
	seen := make(chan string, 1)
	transport := SMTP{
		auth: func(context.Context, *MailAccount) (*SMTPClient, error) { return nil, nil },
		dial: func(context.Context, string, string, *tls.Config) (*smtp.Client, error) {
			dials.Add(1)
			client, peer := net.Pipe()
			go func() {
				defer peer.Close()
				fmt.Fprint(peer, "220 example.test ESMTP\r\n")
				scanner := bufio.NewScanner(peer)
				for scanner.Scan() {
					if scanner.Text() == "DATA" {
						break
					}
					fmt.Fprint(peer, "250 OK\r\n")
				}
				fmt.Fprint(peer, "354 send\r\n")
				var id string
				for scanner.Scan() {
					line := scanner.Text()
					if key, value, ok := strings.Cut(line, ": "); ok && strings.EqualFold(key, "message-id") {
						id = trimMsgID(value)
					}
					if line == "" {
						break
					}
				}
				scanner.Scan()
				seen <- id
			}()
			return smtp.NewClient(client), nil
		},
	}
	d := Draft{SendRequest: SendRequest{AccountID: a.ID, To: []Address{{Email: "to@example.com"}}, Text: strings.Repeat("line\n", 10000)}}
	id, err := NewIMAP(newReaderHost(t, a), IMAPLimits{}).Deliver(ctx, d, func(ctx context.Context, a *MailAccount, rcpts []string, raw []byte) error {
		return transport.Send(ctx, a, a.Email, rcpts, raw)
	})
	if !errors.Is(err, ErrMaybeSent) || !strings.Contains(err.Error(), "write body") || id == "" || dials.Load() != 1 {
		t.Fatalf("id=%q, err=%v, attempts=%d", id, err, dials.Load())
	}
	if got := <-seen; got != id {
		t.Fatalf("DATA Message-ID=%q, receipt=%q", got, id)
	}
}
