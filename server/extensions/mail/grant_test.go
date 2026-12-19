package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentRefreshIsScopedToTheOriginalConsent(t *testing.T) {
	for _, ms := range []bool{false, true} {
		t.Run(map[bool]string{false: "Google", true: "Microsoft"}[ms], func(t *testing.T) {
			var calls, rotations atomic.Int32
			start, release := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if n == 1 {
					close(start)
					<-release
				}
				if err := r.ParseForm(); err != nil || r.Form.Has("scope") || r.Form.Has("client_secret") || r.Form.Get("client_id") != "fixture" || r.Form.Get("grant_type") != "refresh_token" {
					t.Error("refresh altered the existing grant")
				}
				if n == 1 {
					if r.Form.Get("refresh_token") != "initial" {
						t.Error("wrong account")
					}
					w.Write([]byte(`{"access_token":"current","refresh_token":"next","expires_in":3600}`))
					return
				}
				if r.Form.Get("refresh_token") != "next" {
					t.Error("rotation lost")
				}
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":"invalid_grant","error_description":"current next"}`))
			}))
			defer srv.Close()
			now := time.Now()
			service := NewOAuth(nil, func() time.Time { return now }, func(microsoft bool) (*http.Client, string) {
				if ms != microsoft {
					t.Error("refresh sent to wrong issuer")
				}
				return srv.Client(), srv.URL
			})
			a := &MailAccount{ID: "one", Auth: AuthOAuth2, OAuth: &OAuthCreds{ClientID: "fixture", RefreshToken: "initial"}}
			if ms {
				a.OAuth.Provider = oauthMicrosoft
			}
			grant := NewGrant(a)
			refresh := func(ctx context.Context) (string, error) {
				return grant.Access(ctx, service, func(next string) error {
					if next != "next" {
						t.Error("wrong rotation")
					}
					grant.Rotated(next)
					rotations.Add(1)
					return nil
				})
			}
			const n = 20
			results := make(chan bool, n)
			for range n {
				go func() { token, err := refresh(t.Context()); results <- token == "current" && err == nil }()
			}
			<-start
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := refresh(ctx); !errors.Is(err, context.Canceled) {
				t.Error("waiting caller could not cancel")
			}
			close(release)
			for range n {
				if !<-results {
					t.Error("parallel caller lost its token")
				}
			}
			if calls.Load() != 1 || rotations.Load() != 1 {
				t.Fatal("more than one refresh or rotation")
			}
			now = now.Add(time.Hour)
			for range 2 {
				token, err := refresh(t.Context())
				if token != "" || !LoginRefused(err) || strings.Contains(err.Error(), "current next") {
					t.Fatal("revoked grant used or echoed")
				}
			}
			if calls.Load() != 2 {
				t.Error("revoked credential sent again")
			}
		})
	}
}

func TestProviderFailureAndRedirectDoNotExposeSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		case "/other":
			t.Error("credential form followed redirect")
		default:
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"reflected-code","error_description":"reflected-token","access_token":"reflected-token"}`))
		}
	}))
	defer srv.Close()
	if err := GmailAPI(t.Context(), srv.Client(), srv.URL, "bearer", http.MethodGet, "/redirect", nil, nil); err == nil {
		t.Error("Gmail API followed a redirect with a bearer token")
	}
	for _, path := range []string{"/redirect", "/failure"} {
		o := NewOAuth(nil, time.Now, func(bool) (*http.Client, string) { return srv.Client(), srv.URL + path })
		for _, ms := range []bool{true, false} {
			_, err := o.exchange(t.Context(), ms, url.Values{"code": {"reflected-code"}})
			if err == nil || strings.Contains(err.Error(), "reflected") {
				t.Error("provider response exposed credentials")
			}
		}
	}
}

func TestGrantRejectsMismatchedIssuer(t *testing.T) {
	a := &MailAccount{ID: "one", Auth: AuthOAuth2, Provider: ProviderGmail, OAuth: &OAuthCreds{Provider: oauthMicrosoft, RefreshToken: "fixture"}}
	if Matches(a, CloneAccount(a), nil) {
		t.Error("Microsoft refresh token accepted for Gmail")
	}
	a.Provider, a.OAuth.Provider = ProviderOutlook, ""
	if Matches(a, CloneAccount(a), nil) {
		t.Error("Google refresh token accepted for Outlook")
	}
}

func TestLegacyRowsKeepCiphertextOutOfMetadata(t *testing.T) {
	rows, err := LegacyRows([]byte(`{"accounts":[{"id":"a","email":"a@example.com","password_enc":"cipher-a"},{"id":"b","email":"b@example.com","auth":"oauth2","oauth_enc":"cipher-b","status":"error"}]}`))
	if err != nil || len(rows) != 2 || rows[0].PasswordEnc != "cipher-a" || rows[1].OAuthEnc != "cipher-b" {
		t.Fatal("legacy import lost ciphertext")
	}
	for _, r := range rows {
		if strings.Contains(string(r.Data), "cipher-") {
			t.Fatal("sealed fields in public metadata")
		}
		wrong := r
		wrong.ID = "other"
		if _, err := DecodeAccount(nil, wrong); err == nil {
			t.Fatal("row and account mismatch accepted")
		}
	}
	var metadata accountRecord
	if err := json.Unmarshal(rows[1].Data, &metadata); err != nil || metadata.Status != MailAccountStatusError || !metadata.Status.Valid() {
		t.Fatal("lost wire status")
	}
}

func TestPortableAccountChecksAndHealth(t *testing.T) {
	a, err := BuildAccount(AddAccountRequest{Email: " Me@Example.com ", Provider: ProviderGmail, Auth: AuthOAuth2})
	if err != nil || a.Email != "me@example.com" || a.IMAPHost != "imap.gmail.com" {
		t.Fatal("workspace address was not bound to Gmail")
	}
	a.OAuth = &OAuthCreds{RefreshToken: "private"}
	var probes []string
	check := func(name string, err error) Verify {
		return func(context.Context, *MailAccount) error { probes = append(probes, name); return err }
	}
	err = VerifyAccount(t.Context(), a, time.Minute, check("imap", nil), check("smtp", nil), check("gmail", ErrGoogleRevoked), nil)
	if !errors.Is(err, ErrGoogleRevoked) || strings.Join(probes, ",") != "imap,gmail" {
		t.Fatal("wrong verification path")
	}
	health := map[string]string{}
	id := a.ID.String()
	accounts := Accounts{id: a}
	RecordLogin(health, id, err)
	RecordLogin(health, id, context.DeadlineExceeded)
	if got := accounts.List(health)[0]; got.Status != MailAccountStatusError || got.OAuth != nil || strings.Contains(got.Error, "private") {
		t.Fatal("public health lost refusal or exposed a credential")
	}
	RecordLogin(health, id, nil)
	if got := accounts.List(health)[0]; got.Status != MailAccountStatusOK || got.Error != "" {
		t.Fatal("successful check did not clear health")
	}
}

func TestLoginErrorDoesNotEchoCredentials(t *testing.T) {
	for _, a := range []*MailAccount{
		{Auth: AuthPassword, Username: "user", Password: "fixture-password"},
		{Auth: AuthOAuth2, Username: "user", OAuth: &OAuthCreds{RefreshToken: "fixture-refresh"}},
	} {
		client, err := SMTPAuth(a, "fixture-bearer", func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		_, payload, err := client.Start()
		if err != nil {
			t.Fatal(err)
		}
		echoes := []string{base64.StdEncoding.EncodeToString(payload)}
		if a.OAuth != nil {
			echoes = append(echoes, "fixture-bearer", a.OAuth.RefreshToken)
		} else {
			echoes = append(echoes, a.Password)
		}
		for _, echo := range echoes {
			err := client.LoginError(errors.New("login refused: " + echo))
			if err == nil || strings.Contains(err.Error(), echo) {
				t.Error("authentication error disclosed credentials")
			}
		}
	}
}
