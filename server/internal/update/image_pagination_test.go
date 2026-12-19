package update

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLatestVersionRefusesCrossOriginLink(t *testing.T) {
	im, err := ParseImage("registry.example:5000/owner/persona:latest")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		link string
	}{
		{
			name: "absolute_cross_origin",
			link: `<https://evil.example/v2/owner/persona/tags/list?last=0.9.0>; rel="next"`,
		},
		{
			name: "scheme_relative_cross_origin",
			link: `<//evil.example/v2/owner/persona/tags/list?last=0.9.0>; rel="next"`,
		},
		{
			name: "scheme_downgrade",
			link: `<http://registry.example:5000/v2/owner/persona/tags/list?last=0.9.0>; rel="next"`,
		},
		{
			name: "different_port",
			link: `<https://registry.example:5001/v2/owner/persona/tags/list?last=0.9.0>; rel="next"`,
		},
		{
			name: "userinfo_injected",
			link: `<https://user:pass@registry.example:5000/v2/owner/persona/tags/list?last=0.9.0>; rel="next"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var leakedRequests []string
			client := &http.Client{Transport: imageRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/token" && r.URL.Host == "registry.example:5000" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(`{"token":"secret-pull-token"}`)),
					}, nil
				}
				if r.URL.Scheme != "https" || r.URL.Host != "registry.example:5000" || r.URL.User != nil {
					leakedRequests = append(leakedRequests, r.URL.String()+" auth="+r.Header.Get("Authorization"))
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(`{"tags":["9.9.9"]}`)),
					}, nil
				}
				if r.Header.Get("Authorization") != "Bearer secret-pull-token" {
					hdr := http.Header{}
					hdr.Set("Www-Authenticate", `Bearer realm="https://registry.example:5000/token",service="fake",scope="repository:owner/persona:pull"`)
					return &http.Response{
						StatusCode: http.StatusUnauthorized,
						Header:     hdr,
						Body:       io.NopCloser(strings.NewReader("")),
					}, nil
				}
				hdr := http.Header{}
				hdr.Set("Link", tc.link)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(`{"tags":["0.9.0"]}`)),
				}, nil
			})}

			got, err := LatestVersion(context.Background(), client, im, "private-pat")
			if len(leakedRequests) > 0 {
				t.Fatalf("bearer token leaked off-origin: %v", leakedRequests)
			}
			if err == nil {
				t.Fatalf("LatestVersion succeeded with %q on cross-origin Link %s, want error", got, tc.link)
			}
		})
	}
}

func TestLatestVersionParsesRFC8288MultiLinkHeaders(t *testing.T) {
	im, err := ParseImage("registry.example/owner/persona:latest")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name        string
		links       []string
		wantVersion string
		wantPages   int
	}{
		{
			name:        "prev_before_next_single_header",
			links:       []string{`</v2/owner/persona/tags/list?last=0.1.0&n=1000>; rel="prev", </v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel="next"`},
			wantVersion: "0.10.0",
			wantPages:   2,
		},
		{
			name:        "quoted_comma_in_prev_param",
			links:       []string{`</v2/owner/persona/tags/list?last=0.1.0&n=1000>; title="a, b"; rel="prev", </v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel="next"`},
			wantVersion: "0.10.0",
			wantPages:   2,
		},
		{
			name:        "unquoted_rel_next",
			links:       []string{`</v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel=next`},
			wantVersion: "0.10.0",
			wantPages:   2,
		},
		{
			name:        "space_separated_rel_types",
			links:       []string{`</v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel="collection next"`},
			wantVersion: "0.10.0",
			wantPages:   2,
		},
		{
			name: "multiple_link_headers",
			links: []string{
				`</v2/owner/persona/tags/list?last=0.1.0&n=1000>; rel="prev"`,
				`</v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel="next"`,
			},
			wantVersion: "0.10.0",
			wantPages:   2,
		},
		{
			name:        "explicit_default_port_same_origin",
			links:       []string{`<https://registry.example:443/v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel="next"`},
			wantVersion: "0.10.0",
			wantPages:   2,
		},
		{
			name:        "unrelated_rel_prefix_ignored",
			links:       []string{`</v2/owner/persona/tags/list?last=0.9.0&n=1000>; rel="next-archive"`},
			wantVersion: "0.9.0",
			wantPages:   1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pages := 0
			client := &http.Client{Transport: imageRoundTripper(func(r *http.Request) (*http.Response, error) {
				pages++
				switch r.URL.Query().Get("last") {
				case "":
					hdr := http.Header{}
					for _, l := range tc.links {
						hdr.Add("Link", l)
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     hdr,
						Body:       io.NopCloser(strings.NewReader(`{"tags":["0.9.0"]}`)),
					}, nil
				case "0.9.0":
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(`{"tags":["0.10.0"]}`)),
					}, nil
				default:
					t.Errorf("followed wrong pagination link: %s", r.URL)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(`{"tags":["0.1.0"]}`)),
					}, nil
				}
			})}

			got, err := LatestVersion(context.Background(), client, im, "")
			if err != nil {
				t.Fatalf("LatestVersion: %v", err)
			}
			if got != tc.wantVersion {
				t.Errorf("version = %q, want %q", got, tc.wantVersion)
			}
			if pages != tc.wantPages {
				t.Errorf("pages fetched = %d, want %d", pages, tc.wantPages)
			}
		})
	}
}
