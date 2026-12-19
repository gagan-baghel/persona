package github

import (
	"context"
	"encoding/json"
	"net/url"
	"testing"
	"time"
)

func TestDeviceFlow(t *testing.T) {
	ctx := t.Context()
	response := `{"device_code":"private-code","user_code":"PUBLIC","verification_uri":"https://github.com/login/device","expires_in":900,"interval":1}`
	post := DeviceFlow(func(_ context.Context, path string, form url.Values, out any) error {
		if form.Get("client_id") != CLIClientID || form.Has("client_secret") {
			t.Fatal("unexpected OAuth application")
		}
		switch path {
		case "/login/device/code":
			if form.Get("scope") != "repo" {
				t.Fatal("unexpected scope")
			}
		case "/login/oauth/access_token":
			if form.Get("device_code") != "private-code" || form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
				t.Fatal("incorrect exchange")
			}
		default:
			t.Fatal("unexpected endpoint")
		}
		return json.Unmarshal([]byte(response), out)
	})
	p, err := post.Start(ctx)
	if err != nil || p.userCode != "PUBLIC" || p.interval != 5 {
		t.Fatal("code request failed", err)
	}
	for _, tc := range []struct {
		reply, token, restart string
		wait                  int
	}{
		{`{"error":"authorization_pending"}`, "", "", 5},
		{`{"error":"slow_down","interval":2}`, "", "", 10},
		{`{"error":"slow_down","interval":20}`, "", "", 20},
		{`{"error":"expired_token"}`, "", "expired_token", 20},
		{`{"error":"access_denied"}`, "", "access_denied", 20},
		{`{"error":"private-code"}`, "", "unknown_error", 20},
		{`{"access_token":"synthetic-token"}`, "synthetic-token", "", 20},
	} {
		response = tc.reply
		r, err := post.Poll(ctx, p)
		p.Wait(r)
		if err != nil || r.Token() != tc.token || r.Restart() != tc.restart || p.interval != tc.wait {
			t.Fatal("incorrect device poll transition", err)
		}
	}
	p.expires = time.Time{}
	if r, err := post.Poll(ctx, p); err != nil || r.Restart() != "expired_token" || r.Token() != "" {
		t.Fatal("exchanged an expired code")
	}
	response = `{"error":"private-code"}`
	if _, err = post.Start(ctx); err != (CodeDenied{"unknown_error"}) {
		t.Fatal("unexpected error exposed server text")
	}
}
