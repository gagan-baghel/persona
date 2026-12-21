package artifactrules

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	httpsOrigin = "https://pages.example.com"
	httpOrigin  = "http://127.0.0.1:8080"
)

func validSID() string {
	return base64.RawURLEncoding.EncodeToString(make([]byte, 32))
}

func TestOwnerCookieName(t *testing.T) {
	if got := OwnerCookieName(httpsOrigin); got != OwnerCookie {
		t.Errorf("https name = %q, want %q", got, OwnerCookie)
	}
	if got := OwnerCookieName("https://pages.example.com:8443"); got != OwnerCookie {
		t.Errorf("https with port name = %q, want %q", got, OwnerCookie)
	}
	if got := OwnerCookieName(httpOrigin); got != DevOwnerCookie {
		t.Errorf("http name = %q, want %q", got, DevOwnerCookie)
	}
}

func TestOnlyOwnerCookie(t *testing.T) {
	sid := validSID()
	hdr := http.Header{"Cookie": {"a=1; " + OwnerCookie + "=" + sid + "; b=2", "c=3"}}
	OnlyOwnerCookie(hdr, httpsOrigin)
	got := hdr.Values("Cookie")
	if len(got) != 1 || got[0] != OwnerCookie+"="+sid {
		t.Fatalf("kept cookies = %v, want only the owner cookie", got)
	}

	// The dev cookie name is used on plain HTTP origins.
	hdr = http.Header{"Cookie": {"a=1; " + DevOwnerCookie + "=" + sid}}
	OnlyOwnerCookie(hdr, httpOrigin)
	if got := hdr.Values("Cookie"); len(got) != 1 || !strings.Contains(got[0], DevOwnerCookie+"="+sid) {
		t.Fatalf("dev cookie filter = %v", got)
	}

	// No owner cookie leaves no Cookie header.
	hdr = http.Header{"Cookie": {"theme=dark; session=x"}}
	OnlyOwnerCookie(hdr, httpsOrigin)
	if len(hdr.Values("Cookie")) != 0 {
		t.Fatalf("expected no Cookie header, got %v", hdr.Values("Cookie"))
	}
}

func TestOwnerSID(t *testing.T) {
	sid := validSID()
	newReq := func(cookie string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/s/tok/__state/_session", nil)
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		return r
	}
	if got := OwnerSID(newReq(OwnerCookie+"="+sid), httpsOrigin); got != sid {
		t.Errorf("single well-formed SID = %q", got)
	}
	if got := OwnerSID(newReq("other=1; "+OwnerCookie+"="+sid), httpsOrigin); got != sid {
		t.Errorf("SID among other cookies = %q", got)
	}
	// Two owner cookies fail closed.
	two := OwnerCookie + "=" + sid + "; " + OwnerCookie + "=" + strings.Repeat("B", 43)
	if got := OwnerSID(newReq(two), httpsOrigin); got != "" {
		t.Errorf("duplicate owner cookies = %q, want empty", got)
	}
	// A malformed SID fails closed.
	if got := OwnerSID(newReq(OwnerCookie+"=bad"), httpsOrigin); got != "" {
		t.Errorf("malformed SID = %q, want empty", got)
	}
	// The plain-HTTP name is not accepted on HTTPS.
	if got := OwnerSID(newReq(DevOwnerCookie+"="+sid), httpsOrigin); got != "" {
		t.Errorf("dev cookie on https = %q, want empty", got)
	}
}

func TestSetOwnerCookieAttributes(t *testing.T) {
	sid := validSID()
	w := httptest.NewRecorder()
	SetOwnerCookie(w, httpsOrigin, sid, 30*24*time.Hour)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != OwnerCookie || c.Value != sid || c.Path != "/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("owner cookie attributes wrong: %+v", c)
	}
	if c.MaxAge != int((30*24*time.Hour)/time.Second) {
		t.Fatalf("MaxAge = %d", c.MaxAge)
	}
	if c.Expires.IsZero() {
		t.Fatal("expected Expires for a positive maxAge")
	}

	// Plain HTTP origins get a non-secure cookie with the dev name.
	w = httptest.NewRecorder()
	SetOwnerCookie(w, httpOrigin, sid, time.Hour)
	c = w.Result().Cookies()[0]
	if c.Name != DevOwnerCookie || c.Secure {
		t.Fatalf("dev cookie = %+v", c)
	}

	// A non-positive maxAge deletes the cookie.
	w = httptest.NewRecorder()
	SetOwnerCookie(w, httpsOrigin, "", 0)
	c = w.Result().Cookies()[0]
	if c.MaxAge != -1 || c.Value != "" {
		t.Fatalf("delete cookie = %+v", c)
	}
}
