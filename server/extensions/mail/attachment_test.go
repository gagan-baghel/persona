package mail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

func TestAttachmentRequiresRequestedAccount(t *testing.T) {
	// This host deliberately returns the same authorized login for any key.
	// Reject the mismatch before dialing or creating a temporary file.
	h := newReaderHost(t, &MailAccount{ID: "owner"})
	s := NewIMAP(h, IMAPLimits{})
	_, data, err := s.FetchAttachment(t.Context(), "other", 1, "", "1-"+strings.Repeat("0", 64), 10)
	if !errors.Is(err, errAttachmentNotFound) || data != nil {
		t.Fatal("wrong account snapshot accepted")
	}
}

func TestRawBodyAndPhysicalAttachmentOrder(t *testing.T) {
	for charset, encoded := range map[string]string{
		"UTF-16LE": "UABsAGEAbgAgAD3Yztw=",
		"UTF-16BE": "AFAAbABhAG4AINg93M4=",
		"UTF-16":   "//5QAGwAYQBuACAAPdjO3A==",
	} {
		raw := "References: <root> <parent>\r\nContent-Type: multipart/mixed; boundary=p\r\n\r\n" +
			"--p\r\nContent-Type: text/plain; charset=" + charset + "\r\nContent-Transfer-Encoding: base64\r\n\r\n" + encoded + "\r\n" +
			"--p\r\nContent-Type: image/png\r\nContent-Disposition: inline; filename=image.png\r\n\r\nimage\r\n" +
			"--p\r\nContent-Type: application/pdf\r\nContent-Transfer-Encoding: base64\r\n\r\n!!!!\r\n" +
			"--p\r\nContent-Type: application/pdf\r\nContent-Disposition: inline; filename*=utf-8''Q1%20report.pdf\r\n\r\nabc\r\n" +
			"--p\r\nContent-Type: text/plain\r\n\r\nend\r\n--p--\r\n"
		var msg MailMessage
		ParseMessage([]byte(raw), &msg)
		if msg.Text != "Plan 📎\nend" || TextFromRaw([]byte(raw)) != "Plan 📎" || strings.Join(msg.References, ",") != "root,parent" {
			t.Errorf("%s body %q, headers %q", charset, msg.Text, msg.References)
		}
		if len(msg.Attachments) != 1 || msg.Attachments[0].Filename != "Q1 report.pdf" || !strings.HasPrefix(msg.Attachments[0].ID.String(), "2-") {
			t.Fatalf("unexpected parts: %+v", msg.Attachments)
		}
		var out strings.Builder
		got, err := spoolPart(strings.NewReader(raw), 2, &out)
		if err != nil || got != msg.Attachments[0] || out.String() != "abc" {
			t.Fatalf("part 2 differs from listing: %+v, %v", got, err)
		}
	}
}

// Lose authorization or cancel after FETCH has started. Neither path may
// release decoded bytes or leave the temporary file behind.
func TestAttachmentInterruptedFetch(t *testing.T) {
	for _, retire := range []bool{false, true} {
		name, want := "cancel", context.Canceled
		if retire {
			name, want = "retire", ErrRetired
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			h := newReaderHost(t, &MailAccount{ID: "a"})
			client, peer := net.Pipe()
			defer client.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer peer.Close()
				fmt.Fprint(peer, "* PREAUTH [CAPABILITY IMAP4rev1] ready\r\n")
				sc := bufio.NewScanner(peer)
				for sc.Scan() {
					tag, cmd, _ := strings.Cut(sc.Text(), " ")
					switch {
					case strings.HasPrefix(cmd, "EXAMINE "):
						fmt.Fprint(peer, "* 1 EXISTS\r\n")
					case strings.HasPrefix(cmd, "UID FETCH 1 ") && strings.Contains(cmd, "BODY.PEEK"):
						const raw = "Content-Type: application/pdf\r\nContent-Disposition: attachment; filename=test.pdf\r\n\r\nabc"
						fmt.Fprintf(peer, "* 1 FETCH (UID 1 BODY[] {%d}\r\n%s", len(raw), raw)
						if !retire {
							cancel()
							io.Copy(io.Discard, peer)
							return
						}
						h.grant.Retire()
						fmt.Fprint(peer, ")\r\n")
					default:
						t.Errorf("unexpected command %s", cmd)
						return
					}
					fmt.Fprintf(peer, "%s OK done\r\n", tag)
				}
			}()
			h.dial = func(context.Context, *MailAccount) (*imapclient.Client, error) {
				c := imapclient.New(client, nil)
				return c, c.WaitGreeting()
			}
			s := NewIMAP(h, IMAPLimits{})
			const id = "1-3bd1aca0ade7ef3d43d756d7297b1c7e47490af7a19959ac72b4cd74b4689d4d"
			_, data, err := s.FetchAttachment(ctx, "a", 1, "", id, 3)
			if !errors.Is(err, want) || data != nil {
				t.Fatalf("read %d bytes, error %v", len(data), err)
			}
			<-done
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("spool was not removed")
			}
		})
	}
}
