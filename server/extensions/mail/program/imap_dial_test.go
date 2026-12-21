package program

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestGetConnCancelClosesHungIMAPDial(t *testing.T) {
	for _, tc := range []struct {
		name     string
		security string
		greeting string
	}{
		{name: "plain_stalled_greeting", security: "none"},
		{name: "starttls_stalled_greeting", security: "starttls"},
		{name: "plain_stalled_login", security: "none", greeting: "* OK IMAP ready\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			defer ln.Close()

			accepted := make(chan struct{})
			peerClosed := make(chan struct{})
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				if tc.greeting != "" {
					_, _ = io.WriteString(conn, tc.greeting)
				}
				close(accepted)
				_, _ = io.Copy(io.Discard, conn)
				close(peerClosed)
			}()

			host, portStr, err := net.SplitHostPort(ln.Addr().String())
			if err != nil {
				t.Fatalf("split addr: %v", err)
			}
			port, err := strconv.Atoi(portStr)
			if err != nil {
				t.Fatalf("parse port: %v", err)
			}

			s, err := newTestService(t.TempDir(), newMemRecords())
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer s.Close()

			acct := &MailAccount{
				ID:           "acc_hung",
				Email:        "me@example.com",
				Username:     "me@example.com",
				Password:     "secret",
				IMAPHost:     host,
				IMAPPort:     port,
				IMAPSecurity: tc.security,
			}
			registerTestAccount(s, acct)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			errCh := make(chan error, 1)
			go func() {
				c, err := s.getConn(ctx, acct)
				if c != nil {
					c.Close()
				}
				errCh <- err
			}()

			select {
			case <-accepted:
			case <-time.After(2 * time.Second):
				t.Fatal("server never accepted IMAP connection")
			}
			cancel()

			select {
			case err := <-errCh:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("getConn err = %v, want context.Canceled", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("getConn did not return after context cancellation")
			}

			select {
			case <-peerClosed:
			case <-time.After(2 * time.Second):
				t.Fatal("canceled IMAP dial left the TCP connection open")
			}
		})
	}
}
