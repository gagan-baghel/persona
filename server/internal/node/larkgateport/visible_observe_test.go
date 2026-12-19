package larkgateport

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestObserveLarkCLIWritePoliciesAndExtraction(t *testing.T) {
	cases := []struct {
		name        string
		method      string
		path        string
		args        []string
		body        string
		wantChecked bool
		wantCodes   []proto.VoiceLintObservationCode
		forbidInLog []string
	}{
		{
			name:        "docs +create via markdown and title flags",
			method:      "CLI",
			path:        "/docs/+create",
			args:        []string{"docs", "+create", "--title", "Status for task 305132802", "--markdown", "Review !258"},
			wantChecked: true,
			wantCodes: []proto.VoiceLintObservationCode{
				proto.VoiceLintObservationCodeBARELABELEDENTITYID,
				proto.VoiceLintObservationCodeBAREMRREF,
			},
			forbidInLog: []string{"305132802", "!258", "Status for"},
		},
		{
			name:        "docs +update markdown",
			method:      "CLI",
			path:        "/docs/+update",
			args:        []string{"docs", "+update", "--doc=d1", "--markdown=Cluster 501410382 recovered."},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"501410382", "recovered"},
		},
		{
			name:        "docs +update with --xml picks block_replace XML fragment",
			method:      "CLI",
			path:        "/docs/+update",
			args:        []string{"docs", "+update", "--doc", "d1", "--xml", "<table><tr><td>集群<b>501</b>410382</td></tr></table>"},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"501410382"},
		},
		{
			name:        "docs +update with --mode replace_range and --markdown unwraps XML table cells",
			method:      "CLI",
			path:        "/docs/+update",
			args:        []string{"docs", "+update", "--doc", "d1", "--mode", "replace_range", "--markdown", "<table><tr><td>Task <b>305</b>132802</td></tr></table>"},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"305132802"},
		},
		{
			name:        "docs +block-replace shortcut",
			method:      "CLI",
			path:        "/docs/+block-replace",
			args:        []string{"docs", "+block-replace", "--content", "<p>Check ou_a1b2c3d4e5</p>"},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeRAWINTERNALHANDLE},
			forbidInLog: []string{"ou_a1b2c3d4e5"},
		},
		{
			name:        "OpenAPI docx blocks PATCH via body",
			method:      "PATCH",
			path:        "/open-apis/docx/v1/documents/d1/blocks/b1",
			args:        []string{"api", "PATCH", "/open-apis/docx/v1/documents/d1/blocks/b1"},
			body:        `{"children":[{"text":{"elements":[{"text_run":{"content":"Deploy 15528421 done"}}]}}]}`,
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"15528421"},
		},
		{
			name:        "sheets shortcut write via --values",
			method:      "CLI",
			path:        "/sheets/+write",
			args:        []string{"sheets", "+write", "--values", `[["Cluster 501410382","OK"]]`},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"501410382"},
		},
		{
			name:        "OpenAPI sheets PUT via valueRange",
			method:      "PUT",
			path:        "/open-apis/sheets/v2/spreadsheets/sh1/values",
			args:        []string{"api", "PUT", "/open-apis/sheets/v2/spreadsheets/sh1/values"},
			body:        `{"valueRange":{"range":"A1:B1","values":[["MR !258","done"]]}}`,
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBAREMRREF},
			forbidInLog: []string{"!258"},
		},
		{
			name:        "bitable/base shortcut with --fields",
			method:      "CLI",
			path:        "/base/+record-create",
			args:        []string{"base", "+record-create", "--fields", `{"Status":"Waiting on oc_a1b2c3d4e5"}`},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeRAWINTERNALHANDLE},
			forbidInLog: []string{"oc_a1b2c3d4e5"},
		},
		{
			name:        "OpenAPI bitable POST with records",
			method:      "POST",
			path:        "/open-apis/bitable/v1/apps/a1/tables/t1/records",
			args:        []string{"api", "POST", "/open-apis/bitable/v1/apps/a1/tables/t1/records"},
			body:        `{"fields":{"Notes":"Task 305132802"}}`,
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"305132802"},
		},
		{
			name:        "im +messages-send checks text and ignores non-visible --chat-id",
			method:      "CLI",
			path:        "/im/+messages-send",
			args:        []string{"im", "+messages-send", "--chat-id", "oc_target1234", "--text", "Looking into om_9f8e7d6c now."},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeRAWINTERNALHANDLE},
			forbidInLog: []string{"oc_target1234", "om_9f8e7d6c", "Looking into"},
		},
		{
			name:        "im +messages-send clean text ignores --chat-id handle",
			method:      "CLI",
			path:        "/im/+messages-send",
			args:        []string{"im", "+messages-send", "--chat-id", "oc_target1234", "--text", "Sounds good, will follow up shortly."},
			wantChecked: true,
			wantCodes:   nil,
		},
		{
			name:        "im +messages-reply detects bare entity ID",
			method:      "CLI",
			path:        "/im/+messages-reply",
			args:        []string{"im", "+messages-reply", "--message-id=om_parent123", "--text=Deploy 15528421 complete."},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"om_parent123", "15528421"},
		},
		{
			name:        "OpenAPI im reply unwraps JSON content envelope",
			method:      "POST",
			path:        "/open-apis/im/v1/messages/om_parent123/reply",
			args:        []string{"api", "POST", "/open-apis/im/v1/messages/om_parent123/reply"},
			body:        `{"msg_type":"text","content":"{\"text\":\"Check ou_a1b2c3d4e5\"}"}`,
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeRAWINTERNALHANDLE},
			forbidInLog: []string{"ou_a1b2c3d4e5"},
		},
		{
			name:        "read-only GET ignored",
			method:      "GET",
			path:        "/open-apis/docx/v1/documents/d1",
			args:        []string{"api", "GET", "/open-apis/docx/v1/documents/d1"},
			wantChecked: false,
		},
		{
			name:        "read-only HEAD ignored",
			method:      "HEAD",
			path:        "/open-apis/im/v1/messages",
			wantChecked: false,
		},
		{
			name:        "read-only docs +fetch ignored",
			method:      "CLI",
			path:        "/docs/+fetch",
			args:        []string{"docs", "+fetch", "--doc", "d1"},
			wantChecked: false,
		},
		{
			name:        "read-only im +chat-messages-list ignored",
			method:      "CLI",
			path:        "/im/+chat-messages-list",
			args:        []string{"im", "+chat-messages-list", "--chat-id", "oc_1"},
			wantChecked: false,
		},
		{
			name:        "dry-run flag skips observation",
			method:      "CLI",
			path:        "/docs/+create",
			args:        []string{"docs", "+create", "--dry-run", "--markdown", "Cluster 501410382"},
			wantChecked: false,
		},
		{
			name:        "dry-run last-wins false restores observation",
			method:      "CLI",
			path:        "/docs/+create",
			args:        []string{"docs", "+create", "--dry-run", "--dry-run=false", "--markdown", "Cluster 501410382"},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"501410382"},
		},
		{
			name:        "global --json boolean flag does not swallow --text",
			method:      "CLI",
			path:        "/im/+messages-send",
			args:        []string{"im", "+messages-send", "--json", "--text", "Check task 305132802 and oc_a1b2c3d4e5"},
			wantChecked: true,
			wantCodes: []proto.VoiceLintObservationCode{
				proto.VoiceLintObservationCodeBARELABELEDENTITYID,
				proto.VoiceLintObservationCodeRAWINTERNALHANDLE,
			},
			forbidInLog: []string{"305132802", "oc_a1b2c3d4e5"},
		},
		{
			name:        "global --json boolean flag does not swallow --xml and still selects block_replace",
			method:      "CLI",
			path:        "/docs/+update",
			args:        []string{"docs", "+update", "--doc", "d1", "--json", "--xml", "<table><tr><td>集群<b>501</b>410382</td></tr></table>"},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"501410382"},
		},
		{
			name:        "global --json boolean flag does not swallow --title",
			method:      "CLI",
			path:        "/docs/+create",
			args:        []string{"docs", "+create", "--json", "--title", "Deploy 15528421"},
			wantChecked: true,
			wantCodes:   []proto.VoiceLintObservationCode{proto.VoiceLintObservationCodeBARELABELEDENTITYID},
			forbidInLog: []string{"15528421"},
		},
		{
			name:        "bitable --fields captures lowercase summary/text/content keys",
			method:      "CLI",
			path:        "/base/+record-create",
			args:        []string{"base", "+record-create", "--fields", `{"summary":"Cluster 501410382","text":"MR !258","content":"Check ou_a1b2c3d4e5"}`},
			wantChecked: true,
			wantCodes: []proto.VoiceLintObservationCode{
				proto.VoiceLintObservationCodeBARELABELEDENTITYID,
				proto.VoiceLintObservationCodeBAREMRREF,
				proto.VoiceLintObservationCodeRAWINTERNALHANDLE,
			},
			forbidInLog: []string{"501410382", "!258", "ou_a1b2c3d4e5"},
		},
		{
			name:        "bitable OpenAPI top-level uppercase Summary/Text/Content columns are captured",
			method:      "POST",
			path:        "/open-apis/bitable/v1/apps/a1/tables/t1/records",
			args:        []string{"api", "POST", "/open-apis/bitable/v1/apps/a1/tables/t1/records"},
			body:        `{"fields":{"Summary":"Cluster 501410382","Text":"MR !258","Content":"Check oc_a1b2c3d4e5"}}`,
			wantChecked: true,
			wantCodes: []proto.VoiceLintObservationCode{
				proto.VoiceLintObservationCodeBARELABELEDENTITYID,
				proto.VoiceLintObservationCodeBAREMRREF,
				proto.VoiceLintObservationCodeRAWINTERNALHANDLE,
			},
			forbidInLog: []string{"501410382", "!258", "oc_a1b2c3d4e5"},
		},
		{
			name:        "bitable OpenAPI batch records[].fields captures lowercase summary/text/content keys",
			method:      "POST",
			path:        "/open-apis/bitable/v1/apps/a1/tables/t1/records/batch_create",
			args:        []string{"api", "POST", "/open-apis/bitable/v1/apps/a1/tables/t1/records/batch_create"},
			body:        `{"records":[{"fields":{"summary":"Task 305132802"}},{"fields":{"text":"MR !258"}}]}`,
			wantChecked: true,
			wantCodes: []proto.VoiceLintObservationCode{
				proto.VoiceLintObservationCodeBARELABELEDENTITYID,
				proto.VoiceLintObservationCodeBAREMRREF,
			},
			forbidInLog: []string{"305132802", "!258"},
		},
		{
			name:        "OpenAPI im post rich-text envelope extracts both title and nested content text",
			method:      "POST",
			path:        "/open-apis/im/v1/messages",
			args:        []string{"api", "POST", "/open-apis/im/v1/messages"},
			body:        `{"msg_type":"post","content":"{\"title\":\"Weekly Sync\",\"content\":[[{\"tag\":\"text\",\"text\":\"Cluster 501410382 recovered\"},{\"tag\":\"a\",\"text\":\"MR !258\",\"href\":\"https://example.com\"}]]}"}`,
			wantChecked: true,
			wantCodes: []proto.VoiceLintObservationCode{
				proto.VoiceLintObservationCodeBARELABELEDENTITYID,
				proto.VoiceLintObservationCodeBAREMRREF,
			},
			forbidInLog: []string{"501410382", "!258", "Weekly Sync"},
		},
		{
			name:        "at-file reference is never read from disk",
			method:      "CLI",
			path:        "/docs/+create",
			args:        []string{"docs", "+create", "--data", "@/etc/passwd"},
			wantChecked: true,
			wantCodes:   nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs []string
			logf := func(format string, args ...any) {
				logs = append(logs, fmt.Sprintf(format, args...))
			}
			res := ObserveLarkCLIWrite(tc.method, tc.path, tc.args, tc.body, logf)
			if res.Checked() != tc.wantChecked {
				t.Fatalf("Checked() = %v, want %v (obs=%+v)", res.Checked(), tc.wantChecked, res.Observations())
			}
			obs := res.Observations()
			if len(obs) != len(tc.wantCodes) {
				t.Fatalf("Observations = %+v, want codes %v", obs, tc.wantCodes)
			}
			for i, want := range tc.wantCodes {
				if obs[i].Code != want {
					t.Fatalf("obs[%d].Code = %q, want %q", i, obs[i].Code, want)
				}
			}
			if len(tc.wantCodes) == 0 {
				if len(logs) != 0 {
					t.Fatalf("expected 0 logs when clean/skipped, got %v", logs)
				}
				return
			}
			if len(logs) != 1 {
				t.Fatalf("expected 1 anonymous log, got %d: %v", len(logs), logs)
			}
			for _, forbidden := range tc.forbidInLog {
				if strings.Contains(logs[0], forbidden) {
					t.Fatalf("log leaked raw prose or ID %q: %s", forbidden, logs[0])
				}
			}
		})
	}
}

func TestShellJoinCLIAndNamedRead(t *testing.T) {
	joined := ShellJoinCLI([]string{"docs", "+create", "--title", "hello world"}, func(s string) string {
		if strings.Contains(s, " ") {
			return "'" + s + "'"
		}
		return s
	})
	if joined != "docs +create --title 'hello world'" {
		t.Fatalf("ShellJoinCLI = %q", joined)
	}
	if !NamedRead([]string{"docs", "+fetch"}) || !NamedRead([]string{"im", "chats", "get"}) {
		t.Fatal("NamedRead missed valid read commands")
	}
	if NamedRead([]string{"docs", "+create"}) || NamedRead([]string{"im", "+messages-send"}) {
		t.Fatal("NamedRead misclassified write command as read")
	}
}

func TestLarkCLINamedRead(t *testing.T) {
	for _, tc := range []struct {
		words string
		read  bool
	}{
		{"calendar +agenda", true}, {"docs +fetch", true}, {"docs +search", true}, {"drive +search", true},
		{"im +chat-messages-list", true}, {"im +messages-mget", true}, {"im +chat-search", true},
		{"task +get-my-tasks", true}, {"calendar events list", true}, {"im chats get", true},
		{"contact users batch_get", true}, {"im messages search", true},

		{"im +messages-send", false}, {"im +messages-reply", false}, {"im +reactions-create", false},
		{"docs +create", false}, {"docs +update", false}, {"calendar +create", false}, {"calendar +freebusy", false},
		{"drive +download", false}, {"drive +upload", false}, {"im messages create", false},
		{"calendar events delete", false}, {"im chats patch", false}, {"im +search-replace", false},
		{"+agenda", false}, {"calendar", false}, {"calendar +", false}, {"im +messages-get extra", false},
		{"calendar +agenda list", false}, {"im list", false},
	} {
		t.Run(tc.words, func(t *testing.T) {
			if got := NamedRead(strings.Fields(tc.words)); got != tc.read {
				t.Fatalf("NamedRead(%q) = %v, want %v", tc.words, got, tc.read)
			}
		})
	}
}
