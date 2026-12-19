package modelretry

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestTemporary(t *testing.T) {
	for _, text := range []string{
		"408 request timeout", "429 too many requests", "500 internal server error", "502 bad gateway", "503 unavailable",
		"504 gateway timeout", "522 Connection Timed Out", "529 overloaded", "connection lost", "ECONNRESET", "deadline exceeded",
		"stream disconnected before completion", "Request timed out", "connection refused", "no route to host", "i/o timeout",
		"upstream request failed", "upstream unavailable",
	} {
		if !Temporary(text) {
			t.Errorf("temporary failure rejected: %s", text)
		}
	}
	for _, text := range []string{"401 upstream 503", "403 timeout", "missing api key", "OAuth token has expired", "permission_error: overloaded", "501 not implemented", "model_not_found", "usage limit", "interrupted by user: 503", "repeated tool loop: timeout", "user decision required", "unknown error", "resolving message[261] media: mediaresolve: request inline media budget exceeded: request media exceeds limit 25165824"} {
		if Temporary(text) {
			t.Errorf("permanent failure retried: %s", text)
		}
	}
	const mediaBudget = "resolving message[261] media: mediaresolve: request inline media budget exceeded: request media exceeds limit 25165824"
	if !Permanent(mediaBudget) {
		t.Fatalf("Permanent(%q) = false, want true", mediaBudget)
	}
}

func TestAccountExhausted(t *testing.T) {
	for _, text := range []string{
		"API Error: 503 no other eligible account",
		"API Error: 503 no eligible upstream account is currently available",
		"API Error: 503 the upstream request failed and no other eligible upstream account",
		"the upstream request failed and no other eligible upstream account",
		"API Error: 503 NO ELIGIBLE UPSTREAM",
		"unexpected status 503: upstream attempt budget is exhausted",
		"503 upstream attempt budget exhausted",
	} {
		if !AccountExhausted(text) {
			t.Errorf("account exhaustion not recognized: %s", text)
		}
		if !Temporary(text) {
			t.Errorf("account exhaustion must retain its transient classification: %s", text)
		}
	}
	for _, text := range []string{
		"API Error: 503 Service Unavailable",
		"API Error: 529 overloaded",
		"API Error: 429 Too Many Requests",
		"API Error: Connection lost mid-response",
		"API Error: upstream request timeout",
		"API Error: 503 account quota is exhausted",
	} {
		if AccountExhausted(text) {
			t.Errorf("ordinary transient failure misclassified as account exhaustion: %s", text)
		}
	}
}

func TestRateLimited(t *testing.T) {
	for text, want := range map[string]bool{
		"API Error: 429 Too Many Requests":    true,
		"API Error: rate_limit_error":         true,
		"API Error: Rate limit reached":       true,
		"API Error: 503 no eligible upstream": false,
		"API Error: Connection error.":        false,
		"API Error: timed out after 4290ms":   false,
	} {
		if got := RateLimited(text); got != want {
			t.Errorf("RateLimited(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestLocalNetworkFailure(t *testing.T) {
	for _, text := range []string{
		`Post "https://api.example.com/v1": dial tcp: lookup api.example.com: no such host`,
		"API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)",
		"API Error: Can't reach the API server — check your internet or DNS (FailedToOpenSocket)",
		"getaddrinfo EAI_NONAME api.example.com",
		"getaddrinfo EAI_NODATA api.example.com",
		"getaddrinfo EAI_FAIL api.example.com",
		"dns error: failed to lookup address information: nodename nor servname provided, or not known",
		"dial tcp: lookup api.example.com: Temporary failure: Name or service not known",
		"curl: (6) Could not resolve host: api.example.com",
		"DNS lookup failed for api.example.com",
		"DNS resolution failed",
		"NXDOMAIN for api.example.com",
		"stream disconnected before completion: custom provider connection failed: DNS 解析失败",
		"stream disconnected before completion: 域名解析失败",
		"dial tcp: connect: network is unreachable",
		"connect ENETUNREACH 203.0.113.1:443",
		"dial tcp: connect: network is down",
		"dial tcp 203.0.113.1:443: connect: no route to host",
		"connect EHOSTUNREACH 203.0.113.1:443",
		"dial tcp: connect: host is down",
		"API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)",
		"API Error: Unable to connect to API (ECONNREFUSED)",
		"dial tcp 127.0.0.1:443: connect: connection refused",
		`Post "https://api.example.com": proxyconnect tcp: dial tcp 127.0.0.1:7890: i/o timeout`,
		"unable to connect to proxy 127.0.0.1:7890",
		"failed to connect to proxy",
	} {
		if !LocalNetworkFailure(text) {
			t.Errorf("local network failure not recognized: %q", text)
		}
		if !Temporary(text) {
			t.Errorf("local network failure must retain transient classification for manual retry: %q", text)
		}
	}
	for _, text := range []string{
		"",
		"API Error: 500 Internal Server Error",
		"API Error: 502 Bad Gateway: upstream connect error: connection refused",
		"API Error: 503 Service Unavailable",
		"API Error: 504 Gateway Timeout",
		"API Error: 529 overloaded",
		"API Error: 429 Too Many Requests",
		"API Error: 401 Unauthorized (connection refused)",
		"API Error: 403 Forbidden: no route to host",
		"API Error: Unable to connect to API: SSL certificate verification failed",
		"API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)",
		"API Error: Connection lost mid-response",
		"API Error: Connection error.",
		"API Error: read ECONNRESET",
		"socket hang up",
		"stream disconnected before completion",
		"Request timed out",
		"upstream connect error: connection refused",
	} {
		if LocalNetworkFailure(text) {
			t.Errorf("non-local-network error misclassified as LocalNetworkFailure: %q", text)
		}
	}
	const sample = "API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)"
	if allocs := testing.AllocsPerRun(100, func() { _ = LocalNetworkFailure(sample) }); allocs != 0 {
		t.Fatalf("LocalNetworkFailure allocated %v per call, want 0", allocs)
	}
}

func TestDelay(t *testing.T) {
	for _, base := range []time.Duration{0, 15 * time.Second, time.Duration(1<<63 - 1)} {
		for _, attempt := range []int{-1, 0, 1, 8, 1000000} {
			for _, limited := range []bool{false, true} {
				ceiling := Ceiling(base, attempt, limited)
				values := map[time.Duration]bool{}
				for i := 0; i < 20; i++ {
					d := Delay(base, attempt, limited)
					if d < ceiling/2 || d > ceiling || d > MaxDelay || d <= 0 {
						t.Fatalf("delay %v outside ceiling %v", d, ceiling)
					}
					values[d] = true
				}
				if len(values) < 2 {
					t.Fatal("jitter did not vary")
				}
			}
		}
	}
	if Ceiling(15*time.Second, 1, false) != 30*time.Second || Ceiling(15*time.Second, 0, true) != time.Minute {
		t.Fatal("exponential or rate-limit multiplier changed")
	}
}

func TestUpstreamServerError(t *testing.T) {
	for _, text := range []string{
		"API Error: 500 Internal Server Error",
		"API Error: 502 Bad Gateway",
		"API Error: 503 Service Unavailable",
		"API Error: 504 Gateway Timeout",
		"API Error: 529 Overloaded",
		"API Error: 503 no eligible upstream account is currently available",
		"API Error: 503 no eligible upstream account for model claude-sonnet-4-5 (model not found on pool)",
		"API Error: 503 model claude-x not available, service unavailable",
		"unexpected status 503 Service Unavailable",
		"server_error: upstream connect error or disconnect/reset before headers",
	} {
		if !UpstreamServerError(text) {
			t.Errorf("upstream server error rejected: %s", text)
		}
	}
	for _, text := range []string{
		"API Error: 400 invalid_request_error",
		`API Error: 400 {"error":{"message":"no account match for model speech_o50"}}`,
		"API Error: 401 invalid x-api-key",
		"Not logged in · Please run /login",
		"API Error: 429 rate limit exceeded",
		"API Error: Request rejected (429) · upstream account capacity is temporarily unavailable",
		"You've hit your session limit · resets 4:20pm (UTC)",
		"API Error: Connection error.",
		"request timed out",
		"501 Not Implemented",
		"Verification Required",
	} {
		if UpstreamServerError(text) {
			t.Errorf("non-upstream-5xx error misclassified: %s", text)
		}
	}
	if !Permanent("Verification Required") || Temporary("Verification Required") {
		t.Fatal("Verification Required must be permanent and non-retryable")
	}
	const sample = "API Error: 503 no eligible upstream account is currently available"
	if allocs := testing.AllocsPerRun(100, func() { _ = AccountExhausted(sample) }); allocs != 0 {
		t.Fatalf("AccountExhausted allocated %v per call, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = UpstreamServerError("API Error: 503 Service Unavailable") }); allocs != 0 {
		t.Fatalf("UpstreamServerError allocated %v per call, want 0", allocs)
	}
}

func TestGatewayOrUpstreamFailure(t *testing.T) {
	for _, text := range []string{
		"Request timed out", "API Error: Connection error.", "dial tcp: connection refused",
		"dial tcp: no route to host", "read tcp: i/o timeout", "upstream request failed", "HTTP 502", "HTTP 521",
	} {
		if !GatewayOrUpstreamFailure(text) || !Temporary(text) {
			t.Errorf("gateway failure not recognized: %q", text)
		}
	}
	for _, text := range []string{
		"401 upstream request failed", "403 connection refused", "429 while upstream request timed out",
		"rate_limit_error: upstream unavailable", "usage limit reached", "unable to connect to API: SSL certificate verification failed",
		"connection lost mid-response", "stream error",
	} {
		if GatewayOrUpstreamFailure(text) {
			t.Errorf("unrelated failure classified as a gateway failure: %q", text)
		}
	}
}

func TestCapacityUnavailable(t *testing.T) {
	for _, text := range []string{
		"API error (attempt 1): transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high",
		"UNAVAILABLE (code 503): No capacity available for model gemini-4-carbon",
		"Selected model is at capacity. Please try a different model.",
		"No capacity available right now",
	} {
		if !CapacityUnavailable(text) {
			t.Errorf("capacity shortage not recognized: %s", text)
		}
		if !Temporary(text) {
			t.Errorf("capacity shortage must be Temporary: %s", text)
		}
		if !UpstreamServerError(text) {
			t.Errorf("capacity shortage must be UpstreamServerError: %s", text)
		}
	}
	for _, text := range []string{
		"API Error: 503 Service Unavailable",
		"API Error: 429 Too Many Requests: no capacity",
		"API Error: Request rejected (429) · upstream account capacity is temporarily unavailable",
		"API Error: 400 Bad Request: no capacity option",
		"Individual quota reached. quota_exhausted: no capacity",
		"Verification Required: no capacity",
	} {
		if CapacityUnavailable(text) {
			t.Errorf("non-capacity error misclassified as CapacityUnavailable: %s", text)
		}
	}
	const sample = "API error (attempt 1): transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high"
	if allocs := testing.AllocsPerRun(100, func() { _ = CapacityUnavailable(sample) }); allocs != 0 {
		t.Fatalf("CapacityUnavailable allocated %v per call, want 0", allocs)
	}
}

func TestDelayWithHint(t *testing.T) {
	zeroRand := func(int64) int64 { return 0 }
	maxRand := func(n int64) int64 { return n - 1 }

	// Without jitter: deterministic exponential growth and Retry-After clamping.
	if got := DelayWithHint(10*time.Second, 0, time.Minute, 0, 0, false); got != 10*time.Second {
		t.Fatalf("attempt 0 no jitter = %v, want 10s", got)
	}
	if got := DelayWithHint(10*time.Second, 0, time.Minute, 2, 0, false); got != 40*time.Second {
		t.Fatalf("attempt 2 no jitter = %v, want 40s", got)
	}
	if got := DelayWithHint(10*time.Second, 0, time.Minute, 10, 0, false); got != time.Minute {
		t.Fatalf("attempt 10 capped = %v, want 1m", got)
	}
	if got := DelayWithHint(10*time.Second, 0, time.Minute, 0, 25*time.Second, false); got != 25*time.Second {
		t.Fatalf("retryAfter above base = %v, want 25s", got)
	}
	if got := DelayWithHint(10*time.Second, 0, time.Minute, 0, 3*time.Second, false); got != 10*time.Second {
		t.Fatalf("retryAfter below base = %v, want 10s", got)
	}
	if got := DelayWithHint(10*time.Second, 0, time.Minute, 0, 24*time.Hour, false); got != time.Minute {
		t.Fatalf("huge retryAfter clamped = %v, want 1m", got)
	}

	// With jitter and no hint: equal jitter in [ceiling/2, ceiling].
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 0, true, zeroRand); got != 30*time.Second {
		t.Fatalf("equal jitter min = %v, want 30s", got)
	}
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 0, true, maxRand); got != 60*time.Second {
		t.Fatalf("equal jitter max = %v, want 60s", got)
	}

	// Floor-preserving jitter (minDelay >= ceiling): [ceiling, min(ceiling+ceiling/4, maxDelay)].
	if got := DelayWithHintRand(20*time.Second, 20*time.Second, time.Minute, 0, 0, true, zeroRand); got != 20*time.Second {
		t.Fatalf("floor jitter min = %v, want 20s", got)
	}
	if got := DelayWithHintRand(20*time.Second, 20*time.Second, time.Minute, 0, 0, true, maxRand); got != 25*time.Second {
		t.Fatalf("floor jitter max = %v, want 25s", got)
	}

	// With Retry-After hint: never earlier than hint (clamped to [floor, maxDelay]), bounded +25% positive jitter.
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 90*time.Second, true, zeroRand); got != 90*time.Second {
		t.Fatalf("hint jitter min = %v, want 90s", got)
	}
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 90*time.Second, true, maxRand); got != 90*time.Second+22500*time.Millisecond {
		t.Fatalf("hint jitter max = %v, want 1m52.5s", got)
	}
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 45*time.Second, true, zeroRand); got != 45*time.Second {
		t.Fatalf("mid-window hint min = %v, want 45s", got)
	}
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 45*time.Second, true, maxRand); got != 60*time.Second {
		t.Fatalf("mid-window hint max = %v, want 60s", got)
	}
	if got := DelayWithHintRand(60*time.Second, 0, MaxDelay, 0, 5*time.Second, true, zeroRand); got != 30*time.Second {
		t.Fatalf("small hint respects computed floor = %v, want 30s", got)
	}
	if got := DelayWithHintRand(60*time.Second, 0, 2*time.Minute, 0, 48*time.Hour, true, maxRand); got != 2*time.Minute {
		t.Fatalf("huge hint clamped to maxDelay = %v, want 2m", got)
	}

	// Real RNG produces variation within bounds.
	seen := map[time.Duration]bool{}
	for range 25 {
		d := DelayWithHint(15*time.Second, 0, 5*time.Minute, 0, 40*time.Second, true)
		if d < 40*time.Second || d > 50*time.Second {
			t.Fatalf("real jitter delay %v outside [40s, 50s]", d)
		}
		seen[d] = true
	}
	if len(seen) < 2 {
		t.Fatal("DelayWithHint real jitter did not vary")
	}
}

func TestStartRetryDelay(t *testing.T) {
	if got := StartRetryDelay(0, time.Minute, 0); got != 0 {
		t.Fatalf("zero base and hint = %v, want 0", got)
	}
	for range 20 {
		d := StartRetryDelay(15*time.Second, 5*time.Minute, 0)
		if d < 15*time.Second || d > 15*time.Second+15*time.Second/4 {
			t.Fatalf("start delay %v outside [15s, 18.75s]", d)
		}
	}
	for range 20 {
		d := StartRetryDelay(15*time.Second, 5*time.Minute, 60*time.Second)
		if d < 60*time.Second || d > 75*time.Second {
			t.Fatalf("hinted start delay %v outside [60s, 75s]", d)
		}
	}
	if d := StartRetryDelay(15*time.Second, 5*time.Minute, 24*time.Hour); d != 5*time.Minute {
		t.Fatalf("clamped start delay = %v, want 5m", d)
	}
}

func TestWaitAndWaitRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan bool, 1)
		go func() {
			done <- Wait(ctx, 10*time.Minute)
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if ok := <-done; ok {
			t.Fatal("Wait returned true after ctx cancellation")
		}
	})

	synctest.Test(t, func(t *testing.T) {
		// WaitRetry must ignore per-attempt DeadlineExceeded on callCtx while honoring runCtx cancel.
		callCtx, callCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer callCancel()
		runCtx, runCancel := context.WithCancel(context.Background())
		defer runCancel()

		start := time.Now()
		ok := WaitRetry(callCtx, runCtx, 10*time.Second)
		if !ok {
			t.Fatal("WaitRetry aborted on per-attempt DeadlineExceeded")
		}
		if elapsed := time.Since(start); elapsed != 10*time.Second {
			t.Fatalf("elapsed = %v, want 10s", elapsed)
		}

		// Explicit context.Canceled on callCtx aborts immediately.
		explicitCtx, explicitCancel := context.WithCancel(context.Background())
		res := make(chan bool, 1)
		go func() {
			res <- WaitRetry(explicitCtx, runCtx, 5*time.Minute)
		}()
		synctest.Wait()
		explicitCancel()
		synctest.Wait()
		if <-res {
			t.Fatal("WaitRetry returned true after explicit callCtx cancel")
		}

		// Hub runCtx cancellation aborts even when callCtx already timed out.
		expiredCtx, expiredCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer expiredCancel()
		go func() {
			res <- WaitRetry(expiredCtx, runCtx, 5*time.Minute)
		}()
		synctest.Wait()
		runCancel()
		synctest.Wait()
		if <-res {
			t.Fatal("WaitRetry returned true after runCtx cancel")
		}
	})
}
