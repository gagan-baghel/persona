package link

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestPairSavesIssuedCredentialOnCancellation(t *testing.T) {
	hub := newSSHTestHub(t, "")
	path := newConfigPath(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The transport returns the connection to its pool after reading the complete response body.
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{PutIdleConn: func(error) { cancel() }})
	got, err := Pair(ctx, hub.pairingLink(hub.pin), "", "", path)
	requireNoError(t, err)
	requireEqual(t, ctx.Err(), context.Canceled)
	saved, err := Load(path)
	requireNoError(t, err)
	requireEqual(t, got.Token, "jd_ssh")
	requireEqual(t, saved.Token, got.Token)
}

// A pair link the hub refuses with a localized 5xx says why: the cause is in detail, the summary only says to look
// there (#5728).
func TestPairSaysWhyTheHubRefused(t *testing.T) {
	const cause = "database: connection refused"
	hub := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"error":"the request did not complete; see the details","code":"internal","detail":%q}`, cause)
	}))
	defer hub.Close()
	u, _ := netip.ParseAddrPort(strings.TrimPrefix(hub.URL, "https://"))
	link := fmt.Sprintf("persona://link?url=http%%3A%%2F%%2F127.0.0.1%%3A1&tls=%d&token=jp_x&hub=h1&fp=%s&machine=laptop", u.Port(), pinOf(hub))
	_, err := Pair(context.Background(), link, "", "", newConfigPath(t))
	requireThat(t, err != nil && strings.Contains(err.Error(), cause), "%v, want the cause %q", err, cause)
}

func TestPersonaPairLinksKeepSecurityInputs(t *testing.T) {
	values := url.Values{"url": {"http://hub.example.com:18660"}, "tls": {"18662"}, "fp": {"fixture-pin"},
		"token": {"jp_fixture"}, "hub": {"fixture-hub"}, "machine": {"fixture-machine"}}
	for _, host := range []string{"pair", "link"} {
		token, parsed, err := parsePairLink("persona://" + host + "?" + values.Encode())
		requireNoError(t, err)
		trimmedToken, trimmed, err := parsePairLink(" persona://" + host + "?" + values.Encode() + "\n")
		requireThat(t, err == nil && token == trimmedToken && reflect.DeepEqual(parsed, trimmed), "whitespace changed credentials: %+v %v", trimmed, err)
		for _, key := range []string{"token", "fp", "tls", "url"} {
			incomplete := url.Values{}
			for name, entries := range values {
				incomplete[name] = append([]string(nil), entries...)
			}
			incomplete.Del(key)
			_, _, err := parsePairLink("persona://" + host + "?" + incomplete.Encode())
			checkThat(t, err != nil, "missing %s was accepted", key)
		}
	}
	for _, raw := range []string{"other://pair?" + values.Encode(), "persona://open?" + values.Encode(), "persona://link?%zz"} {
		_, _, err := parsePairLink(raw)
		checkThat(t, err != nil, "invalid link accepted: %s", raw)
	}
}

func TestPersonaConnectorLinksRoundTrip(t *testing.T) {
	addresses := []string{"[2001:db8::1]:18663", "hub.example.com:18663"}
	invite := ConnectorLink(addresses, "fixture-pin", "fixture-code")
	requireThat(t, strings.HasPrefix(invite, "persona://connector?"), "wrong output scheme: %s", invite)
	for _, raw := range []string{invite, " \n" + invite + "\n"} {
		got, fp, code, err := ParseConnectorLink(raw)
		requireThat(t, err == nil && reflect.DeepEqual(got, addresses) && fp == "fixture-pin" && code == "fixture-code", "invite round trip: %v %v", got, err)
	}
	for _, raw := range []string{"other://connector?addr=hub.example.com:1&fp=x&code=y", "persona://pair?addr=hub.example.com:1&fp=x&code=y",
		"persona://connector?fp=x&code=y", "persona://connector?addr=hub.example.com:1&code=y", "persona://connector?addr=hub.example.com:1&fp=x"} {
		_, _, _, err := ParseConnectorLink(raw)
		checkThat(t, err != nil, "invalid invite accepted: %s", raw)
	}
}
