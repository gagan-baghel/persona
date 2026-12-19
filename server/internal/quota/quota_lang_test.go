package quota

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The refusals read in the client's language, and with none said (logs, a plugin's RPC answer) exactly as the hub's
// Chinese text read before it moved into the quota catalog.
func TestRefusalsReadInTheRequestLanguage(t *testing.T) {
	big := strings.Repeat("x", ResponseBodyMost+1)
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write([]byte(big)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, "http://elsewhere.example/steal", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/big":
			_, _ = w.Write([]byte(big))
		case "/zipped":
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(zipped.Bytes())
		}
	}))
	defer gw.Close()
	origin := strings.TrimPrefix(gw.URL, "http://")
	do := func(client *http.Client, r Request) error {
		_, err := Do(context.Background(), client, gw.URL+"/v1", "k", r)
		return err
	}
	_, badRoot := Root("ftp://gw.example")
	_, otherOrigin := Target(gw.URL, "http://elsewhere.example/usage")
	raw := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	for _, c := range []struct {
		name   string
		err    error
		zh     string // the whole text, or its end after the client's "Get <url>: " when flattened
		en, ja string // "" when Do flattens the text (it may carry the key) and it reads in the default language only
	}{
		{"unsupported", ErrUnsupported, "这个网关没有能查的额度：没有装能读它的额度扩展",
			"This gateway has no quota to read: no installed quota extension can read it",
			"このゲートウェイには確認できる利用枠がありません：読み取れる利用枠の拡張機能がインストールされていません"},
		{"bad gateway", badRoot, `网关地址 "ftp://gw.example" 不对`,
			`Gateway address "ftp://gw.example" is not valid`, `ゲートウェイのアドレス "ftp://gw.example" が正しくありません`},
		{"other origin", otherOrigin, "只能向这个启动器自己的网关（http://" + origin + "）发请求",
			"Requests can only go to this launcher's own gateway (http://" + origin + ")",
			"このランチャー自身のゲートウェイ（http://" + origin + "）にしかリクエストを送れません"},
		{"bad method", do(nil, Request{Method: "patch", URL: "/x"}), "不支持的方法 patch",
			"Unsupported method patch", "サポートされていないメソッド patch"},
		{"request too large", do(nil, Request{Method: http.MethodPost, URL: "/x", Body: strings.Repeat("x", RequestBodyMost+1)}), "请求体太大",
			"The request body is too large", "リクエスト本文が大きすぎます"},
		{"response too large", do(nil, Request{URL: "/big"}), "网关的回答太大",
			"The gateway's response is too large", "ゲートウェイの応答が大きすぎます"},
		{"gzipped response too large", do(raw, Request{URL: "/zipped"}), "网关的回答太大",
			"The gateway's response is too large", "ゲートウェイの応答が大きすぎます"},
		{"redirect elsewhere", do(nil, Request{URL: "/away"}), ": 网关把请求转到了别的地址，没有跟过去", "", ""},
		{"too many redirects", do(nil, Request{URL: "/loop"}), ": 重定向太多", "", ""},
	} {
		if c.err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if c.en == "" {
			if !strings.HasSuffix(c.err.Error(), c.zh) {
				t.Errorf("%s: %q, want it to end %q", c.name, c.err.Error(), c.zh)
			}
			continue
		}
		for l, want := range map[i18n.Lang]string{"": c.zh, i18n.ZhHans: c.zh, i18n.En: c.en, i18n.Ja: c.ja} {
			if got := i18n.Localize(c.err, l); got != want {
				t.Errorf("%s in %q: %q, want %q", c.name, l, got, want)
			}
		}
	}
}
