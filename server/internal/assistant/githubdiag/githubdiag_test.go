package githubdiag

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRetryAfterIsRetained(t *testing.T) {
	resp := &http.Response{
		StatusCode: 429,
		Header:     http.Header{"Retry-After": []string{"120"}, "X-Github-Request-Id": []string{"request-456"}},
		Body:       io.NopCloser(strings.NewReader(`{"message":"secondary rate limit"}`)),
	}
	err := ResponseError(resp)
	if !strings.Contains(err.Error(), "Retry-After=120") || !strings.Contains(err.Error(), "X-GitHub-Request-Id=request-456") {
		t.Fatalf("missing retry metadata: %v", err)
	}
}

func TestOnlyAPermissionRefusalIsOne(t *testing.T) {
	for status, want := range map[int]bool{401: true, 403: true, 404: false, 503: false} {
		resp := &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}
		if got := IsPermission(fmt.Errorf("wrapped: %w", ResponseError(resp))); got != want {
			t.Errorf("status %d: IsPermission = %v", status, got)
		}
	}
	if IsPermission(NewReadError(403, "rate_limit", "")) || !IsPermission(NewReadError(403, "permission", "")) {
		t.Error("NewReadError's kind is not the one read")
	}
}
