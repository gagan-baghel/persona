package github

import (
	"context"
	"net/url"
	"time"
)

// CLIClientID is the public OAuth application ID published by GitHub CLI.
// Device authorization requires no client secret.
const CLIClientID = "178c6fc778ccc68e1d6a"

// DeviceFlow uses the caller's web transport (including its proxy and error redaction).
type DeviceFlow func(context.Context, string, url.Values, any) error

// DeviceCode lives only until sign-in, cancellation or expiry. The user sees
// the user code, never the code used to exchange it for an access token.
type DeviceCode struct {
	code     string
	userCode string
	uri      string
	interval int
	expires  time.Time
}

func (p *DeviceCode) Prompt() (userCode, uri string, interval int) {
	return p.userCode, p.uri, p.interval
}

type CodeDenied struct{ reason string }

func (e CodeDenied) Error() string { return e.reason }

// Only protocol error names may reach a prompt. An upstream error or description
// can contain the submitted code or other credentials.
func refusal(reason string) string {
	switch reason {
	case "unauthorized_client", "incorrect_client_credentials", "incorrect_device_code", "unsupported_grant_type", "device_flow_disabled", "access_denied", "expired_token":
		return reason
	}
	return "unknown_error"
}

func (post DeviceFlow) Start(ctx context.Context) (*DeviceCode, error) {
	var r struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		Error           string `json:"error"`
	}
	if err := post(ctx, "/login/device/code", url.Values{"client_id": {CLIClientID}, "scope": {"repo"}}, &r); err != nil {
		return nil, err
	}
	if r.DeviceCode == "" {
		if r.Error == "" {
			return nil, CodeDenied{"no device code"}
		}
		return nil, CodeDenied{refusal(r.Error)}
	}
	return &DeviceCode{code: r.DeviceCode, userCode: r.UserCode, uri: r.VerificationURI, interval: max(r.Interval, 5), expires: time.Now().Add(time.Duration(r.ExpiresIn) * time.Second)}, nil
}

type DeviceResult struct {
	token    string
	restart  string
	slowDown bool
	interval int
}

func (r DeviceResult) Token() string   { return r.token }
func (r DeviceResult) Restart() string { return r.restart }

// Poll performs one exchange. It reads only immutable fields of a pending
// code, so multiple pollers can wait on the network without holding a lock.
func (post DeviceFlow) Poll(ctx context.Context, p *DeviceCode) (DeviceResult, error) {
	if !time.Now().Before(p.expires) {
		return DeviceResult{restart: "expired_token"}, nil
	}
	var r struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Interval    int    `json:"interval"`
	}
	err := post(ctx, "/login/oauth/access_token", url.Values{"client_id": {CLIClientID}, "device_code": {p.code}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}, &r)
	if err != nil {
		return DeviceResult{}, err
	}
	switch {
	case r.AccessToken != "":
		return DeviceResult{token: r.AccessToken}, nil
	case r.Error == "authorization_pending":
		return DeviceResult{}, nil
	case r.Error == "slow_down":
		return DeviceResult{slowDown: true, interval: r.Interval}, nil
	default:
		return DeviceResult{restart: refusal(r.Error)}, nil
	}
}

// Wait applies backoff under the owner's lock, only to the still-active code.
func (p *DeviceCode) Wait(result DeviceResult) {
	if result.slowDown {
		p.interval = max(result.interval, p.interval+5)
	}
}
