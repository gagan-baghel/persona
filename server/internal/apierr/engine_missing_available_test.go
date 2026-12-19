package apierr

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// An engine_missing refusal that lists the other engines the computer has (#31300) is worded in the reader's language
// with those engines, listed in it, and where to switch: live and when a stored receipt is replayed.
func TestEngineMissingNamesTheOtherEnginesInTheReadersLanguage(t *testing.T) {
	where := map[i18n.Lang]string{
		i18n.En:     "Settings › Computers › this computer › Engine",
		i18n.ZhHans: "设置 › 电脑 › 这台电脑 › 引擎",             // i18n-ignore: the zh-Hans words under test
		i18n.Ja:     "設定 › コンピューター › このコンピューター › エンジン", // i18n-ignore: the ja words under test
	}
	for _, tc := range []struct {
		data, key, available string
		sep                  bool // more than one engine: listed with the language's separator
	}{
		{`{"delivered":"none","engine":"herdr","reason":"unavailable","available":["t3code"]}`, "engine_unavailable_switch", "T3 Code", false},
		{`{"delivered":"none","engine":"herdr","reason":"start_failed","detail":"herdr: no socket","available":["t3code"]}`, "engine_start_failed_switch", "T3 Code", false},
		// The refused engine and engines this hub does not know are left out.
		{`{"delivered":"none","engine":"herdr","reason":"unavailable","available":["herdr","orca","later-engine","t3code"]}`, "engine_unavailable_switch", "Orca|T3 Code", true},
	} {
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			available := strings.ReplaceAll(tc.available, "|", i18n.T(lang, "rpc-errors.engine_list_separator"))
			want := i18n.T(lang, "rpc-errors."+tc.key, i18n.Args{"engine": "herdr", "available": available})
			if strings.ContainsAny(want, "{}") || !strings.Contains(want, "T3 Code") || !strings.Contains(want, where[lang]) {
				t.Fatalf("%s %s: catalog words %q", lang, tc.key, want)
			}
			rec := httptest.NewRecorder()
			body := call(t, langWriter{rec, lang}, rec, &rpc.Error{Code: "engine_missing", Message: "node words", Data: json.RawMessage(tc.data)})
			if body["error"] != want {
				t.Errorf("%s %s: error %q, want %q", lang, tc.data, body["error"], want)
			}
			if _, ok := body["available"].([]any); !ok {
				t.Errorf("%s %s: available not passed through: %v", lang, tc.data, body)
			}
			stored, _ := json.Marshal(map[string]any{"code": "engine_missing", "error": "x"})
			var m map[string]any
			_ = json.Unmarshal(stored, &m)
			_ = json.Unmarshal([]byte(tc.data), &m)
			stored, _ = json.Marshal(m)
			var replayed map[string]any
			if err := json.Unmarshal(LocalizeErrorJSON(lang, stored), &replayed); err != nil || replayed["error"] != want {
				t.Errorf("%s %s: replayed %v, want %q", lang, tc.data, replayed["error"], want)
			}
		}
	}
}

// With no other engine it knows, the hub keeps the plain words: install the missing engine.
func TestEngineMissingWithoutOtherEnginesKeepsItsWords(t *testing.T) {
	for _, data := range []string{
		`{"delivered":"none","engine":"herdr","reason":"unavailable"}`,
		`{"delivered":"none","engine":"herdr","reason":"unavailable","available":[]}`,
		`{"delivered":"none","engine":"herdr","reason":"unavailable","available":["herdr","later-engine"]}`,
	} {
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			rec := httptest.NewRecorder()
			body := call(t, langWriter{rec, lang}, rec, &rpc.Error{Code: "engine_missing", Message: "node words", Data: json.RawMessage(data)})
			if want := i18n.T(lang, "rpc-errors.engine_unavailable", i18n.Args{"engine": "herdr"}); body["error"] != want {
				t.Errorf("%s %s: error %q, want %q", lang, data, body["error"], want)
			}
		}
	}
}
