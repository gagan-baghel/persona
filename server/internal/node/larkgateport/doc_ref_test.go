package larkgateport

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestExtractGateMessageRef(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"data snake", `{"data":{"message_id":"om_1","messageId":"om_2"},"message_id":"om_3"}`, "om_1"},
		{"data camel", `{"data":{"messageId":"om_2"}}`, "om_2"},
		{"top snake", `{"message_id":"om_3"}`, "om_3"},
		{"top camel", `{"messageId":"om_4"}`, "om_4"},
		{"non-string ignored", `{"data":{"message_id":123},"message_id":"om_5"}`, "om_5"},
		{"data wrong type", `{"data":[],"message_id":"om_6"}`, "om_6"},
		{"invalid json", `{"message_id":"om_7"`, ""},
		{"empty", ``, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractGateMessageRef([]byte(tc.body)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractGateDocRef(t *testing.T) {
	overlongURL := "https://docs.example.com/docx/" + strings.Repeat("a", 520)
	overlongToken := strings.Repeat("x", 140)
	cases := []struct {
		name  string
		route string
		req   string
		resp  string
		want  string
	}{
		{
			name:  "resp data.document.document_id",
			route: "/open-apis/docx/v1/documents",
			resp:  `{"code":0,"data":{"document":{"document_id":"doxcnCreated01"}}}`,
			want:  "doxcnCreated01",
		},
		{
			name:  "resp data.doc_token",
			route: "/open-apis/docx/v1/documents",
			resp:  `{"data":{"doc_token":"doxcnTok02"}}`,
			want:  "doxcnTok02",
		},
		{
			name:  "resp url strips query fragment and userinfo",
			route: "/documents/edit/table",
			resp:  `{"url":"https://user:secret@team.example.com/docx/doxcnUrl03?token=abc&x=1#sec"}`,
			want:  "https://team.example.com/docx/doxcnUrl03",
		},
		{
			name:  "resp data.url wins over req",
			route: "/documents/edit",
			req:   `{"url":"https://team.example.com/docx/doxcnReq"}`,
			resp:  `{"data":{"url":"https://team.example.com/docx/doxcnResp?sig=1"}}`,
			want:  "https://team.example.com/docx/doxcnResp",
		},
		{
			name:  "resp priority document_id over url",
			route: "/open-apis/docx/v1/documents",
			resp:  `{"document_id":"doxcnTop04","url":"https://team.example.com/docx/doxcnOther"}`,
			want:  "doxcnTop04",
		},
		{
			name:  "req url fallback strips query",
			route: "/documents/edit/table",
			req:   `{"url":"https://team.feishu.cn/docx/doxcnEdit05?from=copy#top"}`,
			resp:  `{"ok":true}`,
			want:  "https://team.feishu.cn/docx/doxcnEdit05",
		},
		{
			name:  "req doc_token fallback",
			route: "/documents/edit",
			req:   `{"doc_token":"doxcnReqTok06"}`,
			want:  "doxcnReqTok06",
		},
		{
			name:  "req doc_url fallback",
			route: "/documents/edit",
			req:   `{"doc_url":"https://docs.example.com/d/doc07?k=v"}`,
			want:  "https://docs.example.com/d/doc07",
		},
		{
			name:  "req file_token with wiki file_type preserves canonical prefix",
			route: "/documents/edit",
			req:   `{"file_token":"wikcnFile08","file_type":"wiki"}`,
			want:  "feishu:wiki/wikcnFile08",
		},
		{
			name:  "req file_token with doc file_type uses feishu:docs/",
			route: "/documents/edit",
			req:   `{"file_token":"doccnFile08","file_type":"doc"}`,
			want:  "feishu:docs/doccnFile08",
		},
		{
			name:  "req file_token with docx file_type uses feishu:docx/",
			route: "/documents/edit",
			req:   `{"file_token":"doxcnFile08","file_type":"docx"}`,
			want:  "feishu:docx/doxcnFile08",
		},
		{
			name:  "req file_token already prefixed or URL preserved",
			route: "/documents/edit",
			req:   `{"file_token":"feishu:wiki/wikcnPref08","file_type":"doc"}`,
			want:  "feishu:wiki/wikcnPref08",
		},
		{
			name:  "req file_token with wiki/ prefix normalized",
			route: "/documents/edit",
			req:   `{"file_token":"wiki/wikcnSlash08","file_type":"doc"}`,
			want:  "feishu:wiki/wikcnSlash08",
		},
		{
			name:  "req file_token as URL strips query",
			route: "/documents/edit",
			req:   `{"file_token":"https://team.feishu.cn/wiki/wikcnUrl08?a=1","file_type":"wiki"}`,
			want:  "https://team.feishu.cn/wiki/wikcnUrl08",
		},
		{
			name:  "req file_token ignored for non-doc file_type",
			route: "/documents/edit",
			req:   `{"file_token":"imgFile09","file_type":"image"}`,
			want:  "",
		},
		{
			name:  "route path fallback open-apis docx",
			route: "/open-apis/docx/v1/documents/doxcnPath10/blocks/blk_1/children?document_revision_id=-1",
			want:  "doxcnPath10",
		},
		{
			name:  "route path fallback open-apis doc v2",
			route: "/open-apis/doc/v2/doccnPath11/batch_update",
			want:  "doccnPath11",
		},
		{
			name:  "route path fallback short docs",
			route: "/docs/doccnShort12",
			want:  "doccnShort12",
		},
		{
			name:  "route path reserved edit rejected without body ref",
			route: "/documents/edit/table",
			want:  "",
		},
		{
			name:  "route path reserved comments rejected without body ref",
			route: "/documents/comments/123/replies",
			want:  "",
		},
		{
			name:  "blocks convert utility route ignored",
			route: "/open-apis/docx/v1/documents/blocks/convert",
			req:   `{"document_id":"doxcnShouldIgnore"}`,
			want:  "",
		},
		{
			name:  "open-apis doc convert utility route ignored",
			route: "/open-apis/doc/v1/convert",
			req:   `{"document_id":"doxcnShouldIgnore"}`,
			want:  "",
		},
		{
			name:  "path traversal literal dotdot rejected",
			route: "/docs/../conversations/c1/messages",
			resp:  `{"document_id":"doxcnTrav1"}`,
			want:  "",
		},
		{
			name:  "path traversal encoded dotdot rejected",
			route: "/documents/edit/%2e%2e/%2e%2e/im",
			resp:  `{"document_id":"doxcnTrav2"}`,
			want:  "",
		},
		{
			name:  "path traversal encoded slash rejected",
			route: "/docs/%2e%2e%2fconversations/c1",
			resp:  `{"document_id":"doxcnTrav3"}`,
			want:  "",
		},
		{
			name:  "path fragment rejected before query strip",
			route: "/docs/doxcn1#frag?x=1",
			want:  "",
		},
		{
			name:  "path empty intermediate segment rejected",
			route: "/docs//doxcn1",
			want:  "",
		},
		{
			name:  "path backslash rejected",
			route: `/docs\doxcn1`,
			resp:  `{"document_id":"doxcnBack"}`,
			want:  "",
		},
		{
			name:  "path control char rejected",
			route: "/docs/doxcn1\n",
			resp:  `{"document_id":"doxcnCtrl"}`,
			want:  "",
		},
		{
			name:  "reserved export segment rejected",
			route: "/documents/export",
			want:  "",
		},
		{
			name:  "resp business error code does not fall back to req or path",
			route: "/open-apis/docx/v1/documents/doxcnPathFail",
			req:   `{"document_id":"doxcnReqFail"}`,
			resp:  `{"code":999,"data":{"document_id":"doxcnRespFail"}}`,
			want:  "",
		},
		{
			name:  "resp ok false does not fall back",
			route: "/documents/edit",
			req:   `{"doc_token":"doxcnReqFail"}`,
			resp:  `{"ok":false}`,
			want:  "",
		},
		{
			name:  "resp object error does not fall back",
			route: "/documents/edit",
			req:   `{"doc_token":"doxcnReqFail"}`,
			resp:  `{"error":{"code":403,"message":"denied"}}`,
			want:  "",
		},
		{
			name:  "IM route ignored even with doc url",
			route: "/open-apis/im/v1/messages",
			req:   `{"url":"https://team.feishu.cn/docx/doxcnIM"}`,
			resp:  `{"data":{"document_id":"doxcnIM"}}`,
			want:  "",
		},
		{
			name:  "conversations route ignored",
			route: "/conversations/c1/messages",
			resp:  `{"data":{"doc_token":"doxcnConv"}}`,
			want:  "",
		},
		{
			name:  "control char and newline rejected",
			route: "/documents/edit",
			resp:  `{"doc_token":"doxcnBad\ninject"}`,
			want:  "",
		},
		{
			name:  "raw body prose rejected in url and doc_token",
			route: "/documents/edit",
			req:   `{"url":"not a url just raw document prose","doc_token":"hello world body text"}`,
			want:  "",
		},
		{
			name:  "overlong url rejected",
			route: "/documents/edit",
			resp:  `{"url":"` + overlongURL + `"}`,
			want:  "",
		},
		{
			name:  "overlong token rejected",
			route: "/documents/edit",
			resp:  `{"doc_token":"` + overlongToken + `"}`,
			want:  "",
		},
		{
			name:  "non-http url scheme rejected",
			route: "/documents/edit",
			req:   `{"url":"file:///etc/passwd"}`,
			want:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractGateDocRef(tc.route, []byte(tc.req), []byte(tc.resp))
			if got != tc.want {
				t.Fatalf("ExtractGateDocRef(%q) = %q, want %q", tc.route, got, tc.want)
			}
			if len(got) > maxGateDocRefBytes {
				t.Fatalf("len(got) = %d exceeds cap %d", len(got), maxGateDocRefBytes)
			}
		})
	}
}

func TestObservePostToolDocWrite(t *testing.T) {
	t.Run("create extracts url from stdout JSON and strips query", func(t *testing.T) {
		in := `{"command":"lark-cli docs +create --title 'Quarterly Plan' --content @/definitely/does/not/exist/file.md"}`
		resp := `{"exit_code":0,"stdout":"{\"code\":0,\"data\":{\"url\":\"https://team.feishu.cn/docx/doxcnCli01?from=cli#h1\"}}"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(resp))
		if !ok {
			t.Fatal("expected observation")
		}
		if obs.Command() != "lark-cli" || obs.Method() != http.MethodPost || obs.Path() != "/docs/+create" ||
			obs.DocRef() != "https://team.feishu.cn/docx/doxcnCli01" {
			t.Fatalf("unexpected obs: cmd=%q method=%q path=%q ref=%q", obs.Command(), obs.Method(), obs.Path(), obs.DocRef())
		}
	})

	t.Run("update uses --doc flag with quotes and never reads @file", func(t *testing.T) {
		in := `{"command":"lark-cli docs +update --doc \"doxcnUpd02\" --content @/nonexistent/secret-plan.md"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(`{"stdout":"updated"}`))
		if !ok || obs.Path() != "/docs/+update" || obs.DocRef() != "doxcnUpd02" {
			t.Fatalf("got ok=%v path=%q ref=%q", ok, obs.Path(), obs.DocRef())
		}
	})

	t.Run("update uses --doc=url and strips query", func(t *testing.T) {
		in := `{"command":"/usr/local/bin/lark-cli --profile work docs +update --doc=https://team.larkoffice.com/wiki/wikcnCli03?tab=2"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), nil)
		if !ok || obs.DocRef() != "https://team.larkoffice.com/wiki/wikcnCli03" {
			t.Fatalf("got ok=%v ref=%q", ok, obs.DocRef())
		}
	})

	t.Run("create extracts document_id from nested stdout JSON", func(t *testing.T) {
		in := `{"command":"cd /tmp && lark-cli docs +create --title 'Spec'"}`
		resp := `{"stdout":"info: ok\n{\"code\":0,\"data\":{\"document_id\":\"doxcnCli04\"}}"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(resp))
		if !ok || obs.DocRef() != "doxcnCli04" {
			t.Fatalf("got ok=%v ref=%q", ok, obs.DocRef())
		}
	})

	t.Run("create extracts plain relative docx path", func(t *testing.T) {
		in := `{"command":"lark-cli docs +create --title 'Spec'"}`
		resp := `{"stdout":"Created /docx/doxcnRel05 successfully"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(resp))
		if !ok || obs.DocRef() != "feishu:docx/doxcnRel05" {
			t.Fatalf("got ok=%v ref=%q", ok, obs.DocRef())
		}
	})

	t.Run("PostToolDocWriteEvent emits observe-only LarkSent or flags missingRef", func(t *testing.T) {
		in := `{"command":"lark-cli docs +create --title 'Spec'"}`
		sent, ok, noRef := PostToolDocWriteEvent("Bash", []byte(in), []byte(`{"stdout":"{\"document_id\":\"doxcnEvt06\"}"}`), "sess-1")
		if !ok || noRef || sent.LetThrough.Kind != proto.LarkThroughObserve || sent.DocRef != "doxcnEvt06" || sent.SessionID != "sess-1" || sent.Text != "" {
			t.Fatalf("unexpected event: ok=%v noRef=%v sent=%+v", ok, noRef, sent)
		}
		_, ok, noRef = PostToolDocWriteEvent("Bash", []byte(in), []byte(`{"stdout":"done"}`), "sess-1")
		if ok || !noRef {
			t.Fatalf("expected missingRef=true when no doc ref, got ok=%v noRef=%v", ok, noRef)
		}
		// Local filesystem path must not be mistaken for a /docs/<token> ref.
		_, ok, noRef = PostToolDocWriteEvent("Bash", []byte(in), []byte(`{"stdout":"read /tmp/docs/localfile done"}`), "sess-1")
		if ok || !noRef {
			t.Fatalf("local path falsely treated as doc ref: ok=%v noRef=%v", ok, noRef)
		}
	})

	t.Run("failures, dry-run, non-bash, and unrelated commands ignored", func(t *testing.T) {
		cases := []struct {
			name string
			tool string
			in   string
			resp string
		}{
			{"non-bash", "Read", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{}`},
			{"echo string", "Bash", `{"command":"echo 'lark-cli docs +create --doc doxcn1'"}`, `{}`},
			{"im message mentioning docs", "Bash", `{"command":"lark-cli im +messages-send --text 'docs +create'"}`, `{"stdout":"https://team.feishu.cn/docx/doxcn1"}`},
			{"docs fetch read", "Bash", `{"command":"lark-cli docs +fetch --doc doxcn1"}`, `{}`},
			{"dry run", "Bash", `{"command":"lark-cli docs +update --dry-run --doc doxcn1"}`, `{}`},
			{"nonzero exit_code", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"exit_code":1}`},
			{"is_error true", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"is_error":true}`},
			{"interrupted", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"interrupted":true}`},
			{"nested api error code", "Bash", `{"command":"lark-cli docs +create"}`, `{"stdout":"{\"code\":999,\"data\":{\"document_id\":\"doxcnBad\"}}"}`},
			{"error text prefix", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `"Error: permission denied"`},
			{"exit status text", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"stdout":"Exit code 2"}`},
			{"doc flag is @file", "Bash", `{"command":"lark-cli docs +update --doc @/nonexistent/id"}`, `{}`},
			{"missing ref", "Bash", `{"command":"lark-cli docs +create"}`, `{"stdout":"ok"}`},
			{"error object in response", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"error":{"code":403,"message":"denied"}}`},
			{"error bool true in response", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"error":true}`},
			{"error numeric nonzero", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"error":403}`},
			{"error array nonempty", "Bash", `{"command":"lark-cli docs +update --doc doxcn1"}`, `{"error":["boom"]}`},
			{"ndjson info then error", "Bash", `{"command":"lark-cli docs +create"}`, `{"stdout":"{\"level\":\"info\",\"data\":{\"document_id\":\"doxcnBad\"}}\n{\"code\":999,\"ok\":false}"}`},
			{"ndjson success then error object", "Bash", `{"command":"lark-cli docs +create"}`, `{"stdout":"{\"code\":0,\"data\":{\"document_id\":\"doxcnBad\"}}\n{\"error\":{\"code\":500}}"}`},
			{"create ignores --url alias", "Bash", `{"command":"lark-cli docs +create --url https://team.feishu.cn/docx/doxcnTpl"}`, `{"stdout":"ok"}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if obs, ok := ObservePostToolDocWrite(tc.tool, []byte(tc.in), []byte(tc.resp)); ok {
					t.Fatalf("expected ignored, got %+v", obs)
				}
			})
		}
	})

	t.Run("falsy error fields are not treated as failure", func(t *testing.T) {
		in := `{"command":"lark-cli docs +update --doc doxcnOk"}`
		for _, resp := range []string{
			`{"error":null}`, `{"error":false}`, `{"error":""}`, `{"error":"   "}`, `{"error":0}`, `{"error":{}}`, `{"error":[]}`,
		} {
			if obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(resp)); !ok || obs.DocRef() != "doxcnOk" {
				t.Fatalf("resp %s falsely failed: ok=%v obs=%+v", resp, ok, obs)
			}
		}
	})

	t.Run("ndjson info then success extracts ref", func(t *testing.T) {
		in := `{"command":"lark-cli docs +create --title 'Spec'"}`
		resp := `{"stdout":"{\"level\":\"info\",\"msg\":\"starting\"}\n{not json}\n{\"code\":0,\"data\":{\"document_id\":\"doxcnNdjson1\"}}"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(resp))
		if !ok || obs.DocRef() != "doxcnNdjson1" {
			t.Fatalf("got ok=%v ref=%q", ok, obs.DocRef())
		}
	})

	t.Run("url scan stops at CJK punctuation", func(t *testing.T) {
		in := `{"command":"lark-cli docs +create --title 'Spec'"}`
		resp := `{"stdout":"已创建文档：https://team.feishu.cn/docx/doxcnCjk01?from=cli，请查看。"}`
		obs, ok := ObservePostToolDocWrite("Bash", []byte(in), []byte(resp))
		if !ok || obs.DocRef() != "https://team.feishu.cn/docx/doxcnCjk01" {
			t.Fatalf("got ok=%v ref=%q", ok, obs.DocRef())
		}
	})

	t.Run("cli flag aliases space and equals separated", func(t *testing.T) {
		for _, cmd := range []string{
			"lark-cli docs +update --doc-id doxcnAlias1",
			"lark-cli docs +update --doc-id=doxcnAlias1",
			"lark-cli docs +update --doc-token doxcnAlias1",
			"lark-cli docs +update --doc-token=doxcnAlias1",
			"lark-cli docs +update --document doxcnAlias1",
			"lark-cli docs +update --document=doxcnAlias1",
			"lark-cli docs +update --doc-url https://team.feishu.cn/docx/doxcnAlias1?x=1",
			"lark-cli docs +update --doc-url=https://team.feishu.cn/docx/doxcnAlias1",
			"lark-cli docs +update --url https://team.feishu.cn/docx/doxcnAlias1",
			"lark-cli docs +update --url=https://team.feishu.cn/docx/doxcnAlias1",
		} {
			obs, ok := ObservePostToolDocWrite("Bash", []byte(`{"command":"`+cmd+`"}`), nil)
			if !ok || !strings.Contains(obs.DocRef(), "doxcnAlias1") {
				t.Fatalf("cmd %q failed: ok=%v ref=%q", cmd, ok, obs.DocRef())
			}
		}
	})

	t.Run("multi-command emits deduped events and avoids ambiguous response borrowing", func(t *testing.T) {
		in := `{"command":"lark-cli docs +update --doc doxcnA && lark-cli docs +update --doc doxcnB && lark-cli docs +update --doc doxcnA"}`
		events, noRef := PostToolDocWriteEvents("Bash", []byte(in), []byte(`{"stdout":"ok"}`), "sess-m")
		if noRef || len(events) != 2 || events[0].DocRef != "doxcnA" || events[1].DocRef != "doxcnB" {
			t.Fatalf("got events=%+v noRef=%v", events, noRef)
		}

		// When one of two commands lacks a flag, do not borrow the single response ref into it.
		inMixed := `{"command":"lark-cli docs +create --title 'A' && lark-cli docs +update --doc doxcnB"}`
		events, noRef = PostToolDocWriteEvents("Bash", []byte(inMixed), []byte(`{"stdout":"{\"document_id\":\"doxcnAmbig\"}"}`), "sess-m")
		if !noRef || len(events) != 1 || events[0].DocRef != "doxcnB" {
			t.Fatalf("ambiguous multi-cmd got events=%+v noRef=%v", events, noRef)
		}
	})
}
