package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

func TestBetaFeedIsIndependentAndPinsImmutableTag(t *testing.T) {
	const stable = "https://github.com/nwverse/persona/releases/latest/download"
	feed, err := BetaFeed(stable)
	if err != nil || feed != "https://github.com/nwverse/persona/releases/download/beta-channel" {
		t.Fatalf("feed %q, %v", feed, err)
	}
	m := &Manifest{Version: "0.7.0-beta.1", Build: 202611171300, Channel: ChannelBeta}
	if got := BetaReleaseBase(feed, m); got != "https://github.com/nwverse/persona/releases/download/v0.7.0-beta.1" {
		t.Fatalf("pinned source %q", got)
	}
	if got := BetaReleaseBase(feed, &Manifest{Version: "0.7.0", Channel: ChannelStable}); got != "" {
		t.Fatal("stable manifest was accepted as beta")
	}
	for _, base := range []string{"file:///private/feed", "https://mirror.example.com/dl", "https://github.com/nwverse/persona/releases/download/v0.6.2"} {
		if _, err := BetaFeed(base); err == nil {
			t.Fatalf("replaced custom source %q", base)
		}
	}
}

func TestBetaAndroidReleaseBase(t *testing.T) {
	const betaFeed = "https://github.com/nwverse/persona/releases/download/beta-channel"
	for _, tc := range []struct {
		name string
		feed string
		rel  *AndroidRelease
		want string
	}{
		{"valid beta", betaFeed, &AndroidRelease{Version: "0.18.0-beta.4"}, "https://github.com/nwverse/persona/releases/download/v0.18.0-beta.4"},
		{"trailing slash", betaFeed + "/", &AndroidRelease{Version: "0.18.0-beta.4"}, "https://github.com/nwverse/persona/releases/download/v0.18.0-beta.4"},
		{"nil release", betaFeed, nil, ""},
		{"empty version", betaFeed, &AndroidRelease{Version: ""}, ""},
		{"stable version", betaFeed, &AndroidRelease{Version: "0.18.0"}, ""},
		{"rc version", betaFeed, &AndroidRelease{Version: "0.18.0-rc.1"}, ""},
		{"missing beta prefix", betaFeed, &AndroidRelease{Version: "-beta.1"}, ""},
		{"missing beta suffix", betaFeed, &AndroidRelease{Version: "0.18.0-beta."}, ""},
		{"parent traversal", betaFeed, &AndroidRelease{Version: "../0.18.0-beta.4"}, ""},
		{"mid traversal", betaFeed, &AndroidRelease{Version: "0.18.0-beta.4/../v0.18.0"}, ""},
		{"double dot", betaFeed, &AndroidRelease{Version: "0.18.0-beta..4"}, ""},
		{"slash in version", betaFeed, &AndroidRelease{Version: "0.18.0-beta.4/extra"}, ""},
		{"query in version", betaFeed, &AndroidRelease{Version: "0.18.0-beta.4?x=1"}, ""},
		{"stable feed", "https://github.com/nwverse/persona/releases/latest/download", &AndroidRelease{Version: "0.18.0-beta.4"}, ""},
		{"custom mirror", "https://mirror.example.com/nwverse/persona/releases/download/beta-channel", &AndroidRelease{Version: "0.18.0-beta.4"}, ""},
		{"file mirror", "file:///private/releases/download/beta-channel", &AndroidRelease{Version: "0.18.0-beta.4"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := BetaAndroidReleaseBase(tc.feed, tc.rel); got != tc.want {
				t.Fatalf("BetaAndroidReleaseBase(%q, %+v) = %q, want %q", tc.feed, tc.rel, got, tc.want)
			}
		})
	}
}

func TestCheckChannelRejectsStableAndBetaMixups(t *testing.T) {
	stableFile := `{"name":"personad-darwin-arm64.gz","size":1,"sha256":"` + strings.Repeat("0", 64) + `","binary_sha256":"` + strings.Repeat("0", 64) + `"}`
	for _, test := range []struct {
		name, base, channel, manifest string
		valid                         bool
	}{
		{"old stable", "/dl", ChannelStable, `{"version":"0.7.0","build":1,"files":{"darwin-arm64":` + stableFile + `}}`, true},
		{"stable marked", "/dl", ChannelStable, `{"version":"0.7.0","build":1,"channel":"release","files":{"darwin-arm64":` + stableFile + `}}`, true},
		{"beta pointer", "/releases/download/beta-channel", ChannelBeta, `{"version":"0.7.0-beta.1","build":2,"channel":"beta","files":{"darwin-arm64":` + stableFile + `}}`, true},
		{"beta stable confusion", "/releases/download/beta-channel", ChannelBeta, `{"version":"0.7.0","build":2,"files":{"darwin-arm64":` + stableFile + `}}`, false},
		{"stable beta confusion", "/releases/latest/download", ChannelStable, `{"version":"0.7.0-beta.1","build":2,"channel":"beta","files":{"darwin-arm64":` + stableFile + `}}`, false},
		{"beta from stable pointer", "/releases/latest/download", ChannelBeta, `{"version":"0.7.0-beta.1","build":2,"channel":"beta","files":{"darwin-arm64":` + stableFile + `}}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.base+"/latest.json" {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write([]byte(test.manifest))
			}))
			defer srv.Close()
			_, err := CheckChannel(context.Background(), srv.Client(), srv.URL+test.base, test.channel, nodeproto.EditionFull)
			if (err == nil) != test.valid {
				t.Fatalf("channel validation %v", err)
			}
		})
	}
}

func TestCheckChannelReadsTheCoreFeed(t *testing.T) {
	stableFile := `{"name":"personad-darwin-arm64.gz","size":1,"sha256":"` + strings.Repeat("0", 64) + `","binary_sha256":"` + strings.Repeat("0", 64) + `"}`
	manifest := `{"version":"0.7.0","build":1,"channel":"release","edition":"core","files":{"darwin-arm64":` + stableFile + `}}`
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		if asked != "/dl/core-latest.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(manifest))
	}))
	defer srv.Close()
	if _, err := CheckChannel(context.Background(), srv.Client(), srv.URL+"/dl", ChannelStable, nodeproto.EditionCore); err != nil {
		t.Fatal(err)
	}
	if asked != "/dl/core-latest.json" {
		t.Fatalf("core channel check asked for %s", asked)
	}
}
