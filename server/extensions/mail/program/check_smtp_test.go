package program

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// smtpAccount points the test IMAP account's SMTP side at addr with the given security.
func smtpAccount(t *testing.T, srv *testIMAP, addr, security string) *MailAccount {
	t.Helper()
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)
	a := srv.testAccount()
	a.SMTPHost, a.SMTPPort, a.SMTPSecurity = host, port, security
	return a
}

// A server that accepted the login and then hung up on QUIT has a working account: adding it must not fail
// because of the goodbye (#4616).
func TestCheckSMTPSucceedsWhenQuitFailsAfterLogin(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	addr, _ := hangUpSMTP(t)
	a := smtpAccount(t, srv, addr, "none")
	registerTestAccount(s, a)
	if err := s.checkSMTP(context.Background(), a); err != nil {
		t.Fatalf("checkSMTP = %v, want success: the login was accepted", err)
	}
}

// A STARTTLS server that takes the connection but never greets must not hold the account check past the
// caller's deadline; go-smtp alone waits five minutes for the greeting (#4616).
func TestCheckSMTPGivesUpWhenTheGreetingNeverComes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() }) // keep it open and silent
		}
	}()
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	a := smtpAccount(t, srv, ln.Addr().String(), "starttls")
	registerTestAccount(s, a)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.checkSMTP(ctx, a) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("checkSMTP = %v, want the deadline error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("checkSMTP still waiting for the greeting long after its deadline")
	}
}

func startScriptedSMTP(t *testing.T, handle func(c net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
			go handle(c)
		}
	}()
	return ln.Addr().String()
}

func TestCheckSMTPCancelsOnHungGreetingAndAuth(t *testing.T) {
	t.Run("none security hung greeting", func(t *testing.T) {
		addr := startScriptedSMTP(t, func(c net.Conn) {
			_, _ = io.Copy(io.Discard, c)
		})
		srv := newTestIMAP(t)
		s := newServiceWithAccount(t, srv)
		a := smtpAccount(t, srv, addr, "none")
		registerTestAccount(s, a)

		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- s.checkSMTP(ctx, a) }()

		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("checkSMTP = %v, want context.DeadlineExceeded", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("checkSMTP hung past context deadline on silent none-security server")
		}
	})

	t.Run("hung auth after greeting", func(t *testing.T) {
		authSeen := make(chan struct{}, 1)
		addr := startScriptedSMTP(t, func(c net.Conn) {
			_, _ = io.WriteString(c, "220 example.com ESMTP\r\n")
			r := bufio.NewReader(c)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				upper := strings.ToUpper(strings.TrimSpace(line))
				switch {
				case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
					_, _ = io.WriteString(c, "250-example.com\r\n250 AUTH PLAIN\r\n")
				case strings.HasPrefix(upper, "AUTH"):
					select {
					case authSeen <- struct{}{}:
					default:
					}
					_, _ = io.Copy(io.Discard, r)
					return
				}
			}
		})
		srv := newTestIMAP(t)
		s := newServiceWithAccount(t, srv)
		a := smtpAccount(t, srv, addr, "none")
		registerTestAccount(s, a)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- s.checkSMTP(ctx, a) }()

		select {
		case <-authSeen:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received AUTH")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("checkSMTP = %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("checkSMTP hung past context cancellation during AUTH")
		}
	})
}

func TestSMTPSendCancelsOnHungCommandAndDataFinish(t *testing.T) {
	t.Run("hung MAIL FROM cancels without ErrMaybeSent", func(t *testing.T) {
		mailSeen := make(chan struct{}, 1)
		addr := startScriptedSMTP(t, func(c net.Conn) {
			_, _ = io.WriteString(c, "220 example.com ESMTP\r\n")
			r := bufio.NewReader(c)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				upper := strings.ToUpper(strings.TrimSpace(line))
				switch {
				case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
					_, _ = io.WriteString(c, "250-example.com\r\n250 AUTH PLAIN\r\n")
				case strings.HasPrefix(upper, "AUTH"):
					_, _ = io.WriteString(c, "235 OK\r\n")
				case strings.HasPrefix(upper, "MAIL"):
					select {
					case mailSeen <- struct{}{}:
					default:
					}
					_, _ = io.Copy(io.Discard, r)
					return
				}
			}
		})
		srv := newTestIMAP(t)
		s := newServiceWithAccount(t, srv)
		a := smtpAccount(t, srv, addr, "none")
		registerTestAccount(s, a)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- s.smtpSend(ctx, a, "me@example.com", []string{"to@example.com"}, []byte("Subject: hi\r\n\r\nbody\r\n"))
		}()

		select {
		case <-mailSeen:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received MAIL FROM")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("smtpSend = %v, want context.Canceled", err)
			}
			if errors.Is(err, ErrMaybeSent) {
				t.Fatalf("smtpSend = %v, must not wrap ErrMaybeSent before DATA", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("smtpSend hung past context cancellation during MAIL FROM")
		}
	})

	t.Run("hung DATA finish cancels with ErrMaybeSent", func(t *testing.T) {
		bodyFinished := make(chan struct{}, 1)
		addr := startScriptedSMTP(t, func(c net.Conn) {
			_, _ = io.WriteString(c, "220 example.com ESMTP\r\n")
			r := bufio.NewReader(c)
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				upper := strings.ToUpper(strings.TrimSpace(line))
				switch {
				case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
					_, _ = io.WriteString(c, "250-example.com\r\n250 AUTH PLAIN\r\n")
				case strings.HasPrefix(upper, "AUTH"):
					_, _ = io.WriteString(c, "235 OK\r\n")
				case strings.HasPrefix(upper, "MAIL"), strings.HasPrefix(upper, "RCPT"):
					_, _ = io.WriteString(c, "250 OK\r\n")
				case upper == "DATA":
					_, _ = io.WriteString(c, "354 Go ahead\r\n")
					for {
						bodyLine, err := r.ReadString('\n')
						if err != nil {
							return
						}
						if bodyLine == ".\r\n" || bodyLine == ".\n" {
							select {
							case bodyFinished <- struct{}{}:
							default:
							}
							_, _ = io.Copy(io.Discard, r)
							return
						}
					}
				}
			}
		})
		srv := newTestIMAP(t)
		s := newServiceWithAccount(t, srv)
		a := smtpAccount(t, srv, addr, "none")
		registerTestAccount(s, a)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- s.smtpSend(ctx, a, "me@example.com", []string{"to@example.com"}, []byte("Subject: hi\r\n\r\nbody\r\n"))
		}()

		select {
		case <-bodyFinished:
		case <-time.After(2 * time.Second):
			t.Fatal("server never received end of DATA")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, ErrMaybeSent) || !errors.Is(err, context.Canceled) {
				t.Fatalf("smtpSend = %v, want both ErrMaybeSent and context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("smtpSend hung past context cancellation waiting for DATA reply")
		}
	})
}
