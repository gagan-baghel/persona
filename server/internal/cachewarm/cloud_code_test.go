package cachewarm

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const cloudBody = `{ "model":"gemini-flash", "requestId":"original", "request": { "sessionId":"main", "contents" : [ {"role":"user", "parts":[{"text":"example prompt"}]} ], "systemInstruction": { "parts": [{"text":"example system"}] }, "tools": [ { "functionDeclarations": [] } ], "generationConfig": { "maxOutputTokens":8192, "thinkingConfig": { "thinkingLevel" : "HIGH" } } } }`

type cloudUpstream struct {
	mu                     sync.Mutex
	prompt, cached, status int
	bodies                 [][]byte
	paths, auth            []string
	started                chan struct{}
	canceled               chan struct{}
}

func (u *cloudUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	prompt, cached, status := u.prompt, u.cached, u.status
	if strings.HasSuffix(r.URL.Path, ":generateContent") {
		u.bodies = append(u.bodies, body)
		u.paths = append(u.paths, r.URL.RequestURI())
		u.auth = append(u.auth, r.Header.Get("Authorization"))
		started, canceled := u.started, u.canceled
		u.mu.Unlock()
		if started != nil {
			close(started)
			<-r.Context().Done()
			close(canceled)
			return
		}
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"response":{"usageMetadata":{"promptTokenCount":%d,"cachedContentTokenCount":%d}}}`, prompt, cached)
		return
	}
	u.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"response\":{\"usageMetadata\":{\"promptTokenCount\":%d,\"cachedContentTokenCount\":%d}}}\n\n", prompt, cached)
}

func cloudFixture(t *testing.T) (*Proxy, *cloudUpstream, *assistantwire.CacheKeepalive) {
	t.Helper()
	u := &cloudUpstream{prompt: 60000, cached: 54000, status: 200}
	s := httptest.NewServer(u)
	t.Cleanup(s.Close)
	p, err := NewWithProxy("example", s.URL, nil, nil, CloudCodeAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	policy := &assistantwire.CacheKeepalive{Enabled: true, IntervalMinutes: 55, MaxRequests: 24, CloudCode: assistantwire.CloudCodeKeepalive{Enabled: true}}
	return p, u, policy
}

func cloudForward(t *testing.T, p *Proxy, path, body, auth string) {
	t.Helper()
	r, err := http.NewRequest(http.MethodPost, p.BaseURL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", auth)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("forward status %d", resp.StatusCode)
	}
}

func cloudCount(u *cloudUpstream) int { u.mu.Lock(); defer u.mu.Unlock(); return len(u.bodies) }

func TestCloudCodeReplayPreservesEveryOtherByte(t *testing.T) {
	a := CloudCodeAdapter{}
	out, target, err := a.replay([]byte(cloudBody), "https://example.com/base/v1internal:streamGenerateContent?alt=sse&key=example")
	if err != nil {
		t.Fatal(err)
	}
	if target != "https://example.com/base/v1internal:generateContent?key=example" {
		t.Fatal(target)
	}
	fields, _ := objectFields(out)
	id := fields["requestId"].value
	if string(id) == `"original"` {
		t.Fatal("request id reused")
	}
	expected := strings.Replace(cloudBody, `"original"`, string(id), 1)
	expected = strings.Replace(expected, `"maxOutputTokens":8192`, `"maxOutputTokens":1`, 1)
	if string(out) != expected {
		t.Fatal("prefix bytes changed")
	}
	again, _, _ := a.replay([]byte(cloudBody), "https://example.com/v1internal:streamGenerateContent")
	if bytes.Equal(out, again) {
		t.Fatal("request id was not refreshed")
	}
	for _, body := range []string{`null`, `{"request":null}`, `{"request":{},"request":{}}`, `{"request":{"generationConfig":[]}}`, cloudBody + `{}`} {
		if _, _, err := a.replay([]byte(body), "https://example.com/v1internal:streamGenerateContent"); err == nil {
			t.Fatalf("accepted malformed request %s", body)
		}
	}
}

func TestCloudCodeCaptureTierFloorAndChildSelection(t *testing.T) {
	p, u, policy := cloudFixture(t)
	cloudForward(t, p, "/v1internal:streamGenerateContent?alt=sse", cloudBody, "Bearer example-initial")
	at := lastAt(p)
	p.Tick(t.Context(), at.Add(3*time.Minute-time.Nanosecond), policy, true)
	if cloudCount(u) != 0 {
		t.Fatal("early ping")
	}
	u.mu.Lock()
	u.prompt = 1000
	u.mu.Unlock()
	cloudForward(t, p, "/v1internal:streamGenerateContent", strings.Replace(cloudBody, `"sessionId":"main"`, `"sessionId":"child"`, 1), "Bearer example-current")
	p.mu.Lock()
	snapshot := p.last
	p.mu.Unlock()
	if snapshot == nil || snapshot.sessionID != "main" || snapshot.promptTokens != 60000 {
		t.Fatal("child replaced main snapshot")
	}
	u.mu.Lock()
	u.prompt = 60000
	u.mu.Unlock()
	p.Tick(t.Context(), at.Add(3*time.Minute), policy, true)
	if cloudCount(u) != 1 {
		t.Fatal("flash ping not sent")
	}
	u.mu.Lock()
	if u.auth[0] != "Bearer example-current" || u.paths[0] != "/v1internal:generateContent" {
		t.Fatal("replay routing or passive auth incorrect")
	}
	u.mu.Unlock()
	p.Input()
	u.mu.Lock()
	u.prompt = 49999
	u.mu.Unlock()
	cloudForward(t, p, "/v1internal:streamGenerateContent", cloudBody, "Bearer example-current")
	p.Tick(t.Context(), lastAt(p).Add(4*time.Minute), policy, true)
	if cloudCount(u) != 1 {
		t.Fatal("small context warmed")
	}
	p.Input()
	u.mu.Lock()
	u.prompt = 60000
	u.mu.Unlock()
	cloudForward(t, p, "/v1internal:streamGenerateContent", strings.Replace(cloudBody, "gemini-flash", "gemini-neon", 1), "Bearer example-current")
	at = lastAt(p)
	p.Tick(t.Context(), at.Add(44*time.Minute), policy, true)
	if cloudCount(u) != 1 {
		t.Fatal("high tier warmed early")
	}
	p.Tick(t.Context(), at.Add(45*time.Minute), policy, true)
	if cloudCount(u) != 2 {
		t.Fatal("high tier not warmed")
	}
	policy.CloudCode.IntervalMinutes = 2
	p.Tick(t.Context(), at.Add(47*time.Minute), policy, true)
	if cloudCount(u) != 3 {
		t.Fatal("policy override ignored")
	}
}

func TestCloudCodeTwoLowHitsAndFailClosed(t *testing.T) {
	for _, status := range []int{200, 401, 403, 429, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p, u, policy := cloudFixture(t)
			cloudForward(t, p, "/v1internal:streamGenerateContent", cloudBody, "Bearer example-initial")
			cloudForward(t, p, "/v1internal:loadCodeAssist", `{}`, "Bearer example-refreshed")
			at := lastAt(p)
			u.mu.Lock()
			u.status = status
			u.cached = 1000
			u.mu.Unlock()
			p.Tick(t.Context(), at.Add(3*time.Minute), policy, true)
			if status == 200 {
				p.mu.Lock()
				retained := p.last != nil
				p.mu.Unlock()
				if !retained {
					t.Fatal("first miss stopped the window")
				}
				p.Tick(t.Context(), at.Add(6*time.Minute), policy, true)
			}
			p.mu.Lock()
			cleared := p.last == nil && p.authorization == "" && p.blocked
			p.mu.Unlock()
			if !cleared {
				t.Fatal("secrets or snapshot survived failure")
			}
			before := cloudCount(u)
			p.Tick(t.Context(), at.Add(9*time.Minute), policy, true)
			if cloudCount(u) != before {
				t.Fatal("retried a closed idle window")
			}
			u.mu.Lock()
			if u.auth[0] != "Bearer example-refreshed" {
				t.Fatal("control-plane refresh ignored")
			}
			u.mu.Unlock()
		})
	}
}

func TestCloudCodeHitResetsConsecutiveMissesAndInputCancels(t *testing.T) {
	p, u, policy := cloudFixture(t)
	cloudForward(t, p, "/v1internal:streamGenerateContent", cloudBody, "Bearer example")
	at := lastAt(p)
	for i, cached := range []int{0, 54000, 0} {
		u.mu.Lock()
		u.cached = cached
		u.mu.Unlock()
		p.Tick(t.Context(), at.Add(time.Duration(i+1)*3*time.Minute), policy, true)
	}
	p.mu.Lock()
	retained := p.last != nil
	p.mu.Unlock()
	if !retained {
		t.Fatal("nonconsecutive misses tripped")
	}
	started, canceled := make(chan struct{}), make(chan struct{})
	u.mu.Lock()
	u.started, u.canceled = started, canceled
	u.mu.Unlock()
	done := make(chan struct{})
	go func() { p.Tick(context.Background(), at.Add(12*time.Minute), policy, true); close(done) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("ping did not start")
	}
	p.Input()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Input did not cancel replay")
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream was not canceled")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last != nil || p.authorization != "" {
		t.Fatal("canceled ping resurrected secrets")
	}
}

func TestCloudCodeUsageAfterLargeStreamAndBodyCap(t *testing.T) {
	p, u, policy := cloudFixture(t)
	cloudForward(t, p, "/v1internal:streamGenerateContent", cloudBody, "Bearer example")
	p.mu.Lock()
	c := *p.last
	p.last = nil
	p.mu.Unlock()
	tap := &cloudResponseTap{p: p, c: &c, valid: true, stream: true}
	for i := 0; i < 10000; i++ {
		_, _ = tap.Write([]byte("data: {\"response\":{\"candidates\":[]}}\n\n"))
	}
	_, _ = tap.Write([]byte("data: {\"usageMetadata\":{\"promptTokenCount\":60000,\"cachedContentTokenCount\":0}}\n\n"))
	if lastAt(p).IsZero() {
		t.Fatal("stream tail usage missed")
	}
	p.Input()
	cloudForward(t, p, "/v1internal:streamGenerateContent", strings.Repeat(" ", bodyMost)+cloudBody, "Bearer example")
	p.Tick(t.Context(), time.Now().Add(3*time.Minute), policy, true)
	if cloudCount(u) != 0 {
		t.Fatal("oversized request captured")
	}
}
