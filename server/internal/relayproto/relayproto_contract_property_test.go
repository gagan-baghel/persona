package relayproto_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	randv2 "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apns"
	"github.com/nwverse/persona/server/internal/relay"
	"github.com/nwverse/persona/server/internal/relayproto"
)

type pushCase struct {
	kind                           string
	voip, oldRegistration, oldPush bool
	env, priority, collapse        string
	ttl                            int
}

type recordingSender struct {
	*apns.Client
	env string
}

func (s *recordingSender) Send(ctx context.Context, r apns.Request) (apns.Result, error) {
	s.env = r.Env
	return s.Client.Send(ctx, r)
}

type providerPush struct {
	header     http.Header
	path, body string
}

func TestRelayProtoContract(t *testing.T) {
	// CONTRACT-RELAYPROTO, 7d56755b8a added VoIP to the three original push types.
	const seed = 0xdc3a20a0ada8f069
	rng := randv2.New(randv2.NewPCG(seed, 1))
	observed := make(chan providerPush, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		select {
		case observed <- providerPush{r.Header.Clone(), r.URL.Path, string(b)}:
		default: // Two observations already prove duplicate delivery.
		}
	}))
	defer provider.Close()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	client := apns.NewWithKey(apns.Config{}, key)
	client.Base = provider.URL

	for _, kind := range []string{"alert", "background", "liveactivity", "voip", ""} {
		for mask := range 8 {
			for _, trial := range rng.Perm(4) {
				c := pushCase{kind: kind, voip: mask&1 != 0, oldRegistration: mask&2 != 0, oldPush: mask&4 != 0,
					env: []string{"sandbox", "production"}[rng.IntN(2)], priority: []string{"", "5", "10"}[rng.IntN(3)],
					collapse: []string{"", "ab12"}[rng.IntN(2)], ttl: []int{0, 1, 59, 80}[trial]}
				if field, detail := checkPush(t, client, observed, c); field != "" {
					// Keep the differing field while simplifying each independent input in fixed order.
					for _, simplify := range []func(*pushCase){
						func(c *pushCase) { c.priority = "" }, func(c *pushCase) { c.collapse = "" },
						func(c *pushCase) { c.ttl = 0 }, func(c *pushCase) { c.env = "sandbox" },
						func(c *pushCase) { c.voip = false }, func(c *pushCase) { c.oldRegistration = false },
						func(c *pushCase) { c.oldPush = false }, func(c *pushCase) { c.kind = "alert" },
					} {
						smaller := c
						simplify(&smaller)
						if f, d := checkPush(t, client, observed, smaller); f == field {
							c, detail = smaller, d
						}
					}
					t.Fatalf("seed %#x case %+v field %s: %s", uint64(seed), c, field, detail)
				}
			}
		}
	}
}

func relayCall(t *testing.T, h http.Handler, route, grant string, body any) (int, map[string]any) {
	t.Helper()
	p, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/relay/v1/"+route, bytes.NewReader(p))
	if grant != "" {
		r.Header.Set("Authorization", "Bearer "+grant)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var reply map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	return w.Code, reply
}

func checkPush(t *testing.T, client *apns.Client, observed <-chan providerPush, c pushCase) (string, string) {
	t.Helper()
	const bundle = "example.app"
	topic := bundle
	if c.voip {
		topic += ".voip"
	}
	sender := &recordingSender{Client: client}
	server, err := relay.New(relay.Config{Topics: []string{bundle}}, sender, make([]byte, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := server.Handler()
	device, activity := strings.Repeat("AB", 32), strings.Repeat("CD", 32)
	var reg any = relayproto.RegisterRequest{APNSToken: device, Env: c.env, Topic: topic}
	if c.oldRegistration {
		reg = map[string]string{"apns_token": device, "env": c.env, "topic": topic}
	}
	status, response := relayCall(t, h, "register", "", reg)
	grant, ok := response["grant"].(string)
	if status != 200 || !ok || grant == "" {
		return "register.grant", fmt.Sprintf("status %d", status)
	}

	sealed := base64.StdEncoding.EncodeToString(make([]byte, 96))
	aps := map[string]any{"event": "update", "content-state": map[string]any{"value": "fixture"}}
	req := relayproto.PushRequest{Type: c.kind, Priority: c.priority, CollapseID: c.collapse, Sealed: sealed, TTL: c.ttl}
	// The pre-VoIP encoder has no TTL field. Keep its keys independent of the current struct tags.
	legacy := map[string]any{}
	if c.kind != "" {
		legacy["type"] = c.kind
	}
	if c.kind == "liveactivity" {
		req.Sealed, req.Token, req.APS = "", activity, aps
		legacy["token"], legacy["aps"] = activity, aps
	} else {
		legacy["sealed"] = sealed
	}
	if c.priority != "" {
		legacy["priority"] = c.priority
	}
	if c.collapse != "" {
		legacy["collapse_id"] = c.collapse
	}
	var payload any = req
	if c.oldPush {
		payload = legacy
	}
	start := time.Now().Unix()
	status, _ = relayCall(t, h, "push", grant, payload)
	var got providerPush
	count := len(observed)
	for range count {
		got = <-observed
	}
	if count > 1 {
		return "provider.count", "multiple pushes"
	}
	if c.kind == "" || c.voip != (c.kind == "voip") {
		if status != 400 || got.path != "" {
			return "push.rejection", fmt.Sprintf("status %d, sent %t", status, got.path != "")
		}
		return "", ""
	}
	if status != 200 {
		return "push.status", strconv.Itoa(status)
	}
	wantBody := map[string]any{"e": sealed}
	wantPriority, wantToken := "10", device
	if c.priority == "5" {
		wantPriority = "5"
	}
	switch c.kind {
	case "alert":
		wantBody["aps"] = map[string]any{"alert": map[string]any{"title": "Persona", "body": "有新消息"}, "mutable-content": 1.0, "sound": "default"} // i18n-ignore: historical APNs fallback
	case "background":
		wantPriority = "5"
		wantBody["aps"] = map[string]any{"content-available": 1.0}
	case "liveactivity":
		wantBody, wantToken = map[string]any{"aps": aps}, activity
		topic += ".push-type.liveactivity"
	case "voip":
		wantPriority = "10"
	}
	for _, f := range []struct{ name, got, want string }{
		{"env", sender.env, c.env}, {"token", got.path, "/3/device/" + strings.ToLower(wantToken)}, {"apns-topic", got.header.Get("apns-topic"), topic},
		{"apns-push-type", got.header.Get("apns-push-type"), c.kind}, {"apns-priority", got.header.Get("apns-priority"), wantPriority},
		{"apns-collapse-id", got.header.Get("apns-collapse-id"), c.collapse},
	} {
		if f.got != f.want {
			return f.name, fmt.Sprintf("got %q, want %q", f.got, f.want)
		}
	}
	exp := got.header.Get("apns-expiration")
	if c.kind == "voip" {
		ttl := min(c.ttl, 60)
		if ttl == 0 || c.oldPush {
			ttl = 30
		}
		stamp, err := strconv.ParseInt(exp, 10, 64)
		if err != nil || stamp < start+int64(ttl) || stamp > time.Now().Unix()+int64(ttl) {
			return "apns-expiration", exp
		}
	} else if exp != "" {
		return "apns-expiration", exp
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		return "body", err.Error()
	}
	if field := envelopeDifference("body", body, wantBody); field != "" {
		return field, fmt.Sprintf("got %s, want %v", got.body, wantBody)
	}
	return "", ""
}

// Report a single JSON path in lexical order, independent of map iteration and wire key order.
func envelopeDifference(path string, got, want map[string]any) string {
	for _, k := range slices.Sorted(maps.Keys(want)) {
		field := path + "." + k
		g, present := got[k]
		if !present {
			return field
		}
		if child, ok := want[k].(map[string]any); ok {
			m, ok := g.(map[string]any)
			if !ok {
				return field
			}
			if diff := envelopeDifference(field, m, child); diff != "" {
				return diff
			}
		} else if !reflect.DeepEqual(g, want[k]) {
			return field
		}
	}
	for _, k := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[k]; !ok {
			return path + "." + k
		}
	}
	return ""
}
