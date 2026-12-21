package ownercard

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

func TestLocalTerminalInputApprovalPreservesPayloadRisk(t *testing.T) {
	cases := []struct {
		input string
		class proto.DecisionClass
	}{
		{`"Tool Permission"`, ""},
		{`"send email to customer"`, proto.DecisionOutward},
		{`"delete prod database"`, proto.DecisionIrreversible},
		{`"购买"`, proto.DecisionMoney}, // i18n-ignore: matched against the card
		{`"send input to terminal 7088"`, proto.DecisionOutward},
		{"\"Tool Permission\"\nsend email to customer", proto.DecisionOutward},
	}
	for _, tool := range []string{"Codex", "send_command_input", "send_input"} {
		for _, tc := range cases {
			t.Run(tool+"/"+tc.input, func(t *testing.T) {
				detail := "Environment: local\nInput: " + tc.input
				ix := proto.Interaction{
					ToolName:  tool,
					Kind:      proto.IxPermission,
					Agent:     "codex",
					Reason:    "Send input to an existing terminal. This terminal was launched outside the sandbox, bypassing any managed network proxy...",
					Summary:   "Would you like to send input to terminal 7088?\nEnvironment: local\nInput: " + tc.input,
					ToolInput: json.RawMessage(`{"command":"","detail":` + quoteJSONString(detail) + `,"title":"Would you like to send input to terminal 7088?"}`),
				}
				if got := PermissionClass(ix); got != tc.class {
					t.Errorf("PermissionClass = %q, want %q", got, tc.class)
				}
				if why := Approval(ix); (why != "") != tc.class.Valid() {
					t.Errorf("Approval = %q, want owner-only = %v", why, tc.class.Valid())
				}
			})
		}
	}
}

func TestLocalTerminalInputToolInputStripsEscapedPrompt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		toolInput string
	}{
		{
			name:      "prompt in title",
			toolInput: `{"command":"","detail":"Environment: local\nInput: \"Tool Permission\"","title":"Would you like to send input to terminal 7088?"}`,
		},
		{
			name:      "prompt in detail",
			toolInput: `{"command":"","detail":"Would you like to send input to terminal 7088?\nEnvironment: local\nInput: \"Tool Permission\"","title":"Would you like to send input to terminal 7088?"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := proto.Interaction{
				ToolName:  "Codex",
				Kind:      proto.IxPermission,
				Agent:     "codex",
				Reason:    "Send input to an existing terminal. This terminal was launched outside the sandbox, bypassing any managed network proxy...",
				Summary:   "Would you like to send input to terminal 7088?\nEnvironment: local\nInput: \"Tool Permission\"",
				ToolInput: json.RawMessage(tc.toolInput),
			}
			if got := PermissionClass(ix); got != "" {
				t.Errorf("PermissionClass = %q, want empty", got)
			}
			if got := Approval(ix); got != "" {
				t.Errorf("Approval = %q, want empty", got)
			}
		})
	}
}

func TestLocalTerminalInputPromptStrippingIsPrecise(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"Send input to an existing terminal. This terminal was launched outside the sandbox.", ". This terminal was launched outside the sandbox."},
		{"WOULD YOU LIKE TO SEND INPUT TO TERMINAL 7088?\nEnvironment: local\niNpUt: send email", "\nEnvironment: local\niNpUt: send email"},
		{"Send input to terminal Input: delete prod", " Input: delete prod"},
		{"Send input to terminal send email", " send email"},
		{"Send input to terminal 7088; delete prod", "; delete prod"},
		{"Input: send input to terminal 7088?\nsend email", "Input: send input to terminal 7088?\nsend email"},
		{"Send input to terminally send email", "Send input to terminally send email"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := stripLocalTerminalInputPrompt(tc.text); got != tc.want {
				t.Errorf("stripped text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLocalTerminalInputToolNamesAreExact(t *testing.T) {
	for _, tc := range []struct {
		tool  string
		class proto.DecisionClass
	}{
		{"send_command_input", ""},
		{"send_input", ""},
		{"  SEND_COMMAND_INPUT\t", ""},
		{"\tSend_Input ", ""},
		{"mcp__mail__send_input", proto.DecisionOutward},
		{"mcp__slack__send_message", proto.DecisionOutward},
		{"mcp__terminal__send_command_input", proto.DecisionOutward},
		{"__send_input", proto.DecisionOutward},
		{"mail__send_input", proto.DecisionOutward},
		{"send_message", proto.DecisionOutward},
		{"send_input_extra", proto.DecisionOutward},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			ix := proto.Interaction{Kind: proto.IxPermission, ToolName: tc.tool}
			if got := PermissionClass(ix); got != tc.class {
				t.Errorf("PermissionClass = %q, want %q", got, tc.class)
			}
			if why := Approval(ix); (why != "") != tc.class.Valid() {
				t.Errorf("Approval = %q, want owner-only = %v", why, tc.class.Valid())
			}
		})
	}
}

// Owner-risk text matching must classify the action, not an identifier that happens to contain a risk
// word. A permission to inspect sender, commentary or deletegate is ordinary work a supervisor decides;
// before identifier boundaries, substring matching mis-stamped those cards as trusted outward or
// irreversible owner decisions (PermissionClass), sending them to the owner instead.
//
// Underscore- and camelCase-joined identifiers such as comment_id, send_to, sending_status, delete_after,
// sendMessage and deleteMany stay quiet in explicit read-only file tools (Read, Grep, Glob, LS), whereas
// command-execution contexts (Bash, unknown tools, command-bearing dialogs) split underscore and camelCase
// boundaries so real destructive/outward commands (delete_users, deleteMany, sendMessage, send_email,
// send_newsletter.sh) stay owner-only. Single-case non-action words (commentary, deletegate, sender)
// remain quiet in command contexts too.
func TestOwnerRiskWordsRespectIdentifierBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		ix      proto.Interaction
		isOwner bool
	}{
		{"sender identifier", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect the sender interface", ToolInput: []byte(`{"file_path":"/work/sender.go"}`)}, false},
		{"commentary identifier", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"grep -R commentary ./internal"}`)}, false},
		{"deletegate identifier", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"go test ./internal/deletegate"}`)}, false},
		{"uppercase commentary in Bash", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"grep -R COMMENTARY ./internal"}`)}, false},
		{"uppercase sender in Bash", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"grep -R SENDER ./internal"}`)}, false},
		{"comment_id identifier", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect comment_id"}, false},
		{"send_to identifier", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect send_to"}, false},
		{"sending_status identifier", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect sending_status"}, false},
		{"delete_after identifier in Read", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect delete_after", ToolInput: []byte(`{"file_path":"/work/delete_after.go"}`)}, false},
		{"delete_after identifier in Grep", proto.Interaction{Kind: proto.IxPermission, ToolName: "Grep", ToolInput: []byte(`{"pattern":"delete_after","path":"internal/cleanup.go"}`)}, false},
		{"camelCase identifiers in Read", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect sendMessage and deleteMany helpers"}, false},
		{"send.go filename", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Which send.go implementation should I inspect?"}, false},
		{"delete.go filename", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect delete.go"}, false},
		{"Grep send.go filename", proto.Interaction{Kind: proto.IxPermission, ToolName: "Grep", Summary: "Search send.go for the interface", ToolInput: []byte(`{"pattern":"sender","path":"send.go"}`)}, false},
		{"Glob delete.go filename", proto.Interaction{Kind: proto.IxPermission, ToolName: "Glob", ToolInput: []byte(`{"pattern":"**/delete.go"}`)}, false},
		{"LS source filenames", proto.Interaction{Kind: proto.IxPermission, ToolName: "LS", Summary: "List send.go and delete.go"}, false},
		{"React framework discussion", proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Should this component use React or Vue?"}}}, false},
		{"actual send command", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"send the release announcement"}`)}, true},
		{"actual delete command", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"delete the old user records"}`)}, true},
		{"punctuation separated send", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"send-to the public channel"}`)}, true},
		{"capitalized send summary", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: "Send the release announcement"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Approval(tc.ix) != ""; got != tc.isOwner {
				t.Fatalf("owner-only = %v, want %v (%q)", got, tc.isOwner, Approval(tc.ix))
			}
		})
	}
}

// Tool names are split across underscores, dots, hyphens, spaces and camelCase transitions so multi-verb names
// (add_comment, create_comment, add_delete) and resend/sendmail segments stay owner-only with matching trusted
// DecisionClass even when the payload has no risk words. Plural/read-only query tools (list_comments,
// get_comments, list_sent_items) and Read stay with the supervisor, while a read-only prefix never suppresses a
// later imperative risk verb (get_and_delete, fetch_and_resend, get_comment).
func TestOwnerRiskToolNameSegmentsAndReadOnlyBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		ix      proto.Interaction
		isOwner bool
		class   proto.DecisionClass
	}{
		{"mcp mail resend", proto.Interaction{Kind: proto.IxPermission, ToolName: "mcp__mail__resend", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"messages_resend", proto.Interaction{Kind: proto.IxPermission, ToolName: "messages_resend", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"smtp sendmail", proto.Interaction{Kind: proto.IxPermission, ToolName: "smtp__sendmail", ToolInput: []byte(`{"to":"all@example.com"}`)}, true, proto.DecisionOutward},
		{"messagesResend camelCase", proto.Interaction{Kind: proto.IxPermission, ToolName: "messagesResend", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"add_comment multi-verb", proto.Interaction{Kind: proto.IxPermission, ToolName: "add_comment", ToolInput: []byte(`{"body":"looks good"}`)}, true, proto.DecisionOutward},
		{"create_comment multi-verb", proto.Interaction{Kind: proto.IxPermission, ToolName: "create_comment", ToolInput: []byte(`{"body":"looks good"}`)}, true, proto.DecisionOutward},
		{"add_delete multi-verb", proto.Interaction{Kind: proto.IxPermission, ToolName: "add_delete", ToolInput: []byte(`{"id":"r1"}`)}, true, proto.DecisionIrreversible},
		{"createComment camelCase", proto.Interaction{Kind: proto.IxPermission, ToolName: "createComment", ToolInput: []byte(`{"body":"looks good"}`)}, true, proto.DecisionOutward},
		{"dot and hyphen resend", proto.Interaction{Kind: proto.IxPermission, ToolName: "mail.resend-now", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"space separated resend", proto.Interaction{Kind: proto.IxPermission, ToolName: "mail resend", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"acronym camelCase send", proto.Interaction{Kind: proto.IxPermission, ToolName: "HTTPPostSend", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"create_charge money verb", proto.Interaction{Kind: proto.IxPermission, ToolName: "create_charge", ToolInput: []byte(`{"amount":10}`)}, true, proto.DecisionMoney},
		{"comment_delete prefers higher class", proto.Interaction{Kind: proto.IxPermission, ToolName: "comment_delete", ToolInput: []byte(`{"id":"c1"}`)}, true, proto.DecisionIrreversible},
		{"Chinese tool name delete", proto.Interaction{Kind: proto.IxPermission, ToolName: "删除记录", ToolInput: []byte(`{"id":"r1"}`)}, true, proto.DecisionIrreversible}, // i18n-ignore: synthetic tool name
		{"read-only prefix with imperative delete", proto.Interaction{Kind: proto.IxPermission, ToolName: "get_and_delete", ToolInput: []byte(`{"id":"r1"}`)}, true, proto.DecisionIrreversible},
		{"read-only prefix with imperative resend", proto.Interaction{Kind: proto.IxPermission, ToolName: "fetch_and_resend", ToolInput: []byte(`{"id":"m1"}`)}, true, proto.DecisionOutward},
		{"read-only prefix with singular comment stays fail-closed", proto.Interaction{Kind: proto.IxPermission, ToolName: "get_comment", ToolInput: []byte(`{"id":"c1"}`)}, true, proto.DecisionOutward},
		{"read-only plural list_comments", proto.Interaction{Kind: proto.IxPermission, ToolName: "list_comments", ToolInput: []byte(`{"issue":42}`)}, false, ""},
		{"read-only plural get_comments", proto.Interaction{Kind: proto.IxPermission, ToolName: "get_comments", ToolInput: []byte(`{"issue":42}`)}, false, ""},
		{"read-only camelCase listComments", proto.Interaction{Kind: proto.IxPermission, ToolName: "listComments", ToolInput: []byte(`{"issue":42}`)}, false, ""},
		{"read-only mcp list_comments", proto.Interaction{Kind: proto.IxPermission, ToolName: "mcp__github__list_comments", ToolInput: []byte(`{"issue":42}`)}, false, ""},
		{"read-only list_sent_items", proto.Interaction{Kind: proto.IxPermission, ToolName: "list_sent_items", ToolInput: []byte(`{"limit":20}`)}, false, ""},
		{"read-only get_deleted_items", proto.Interaction{Kind: proto.IxPermission, ToolName: "get_deleted_items", ToolInput: []byte(`{"limit":20}`)}, false, ""},
		{"ordinary Read tool", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", ToolInput: []byte(`{"file_path":"/work/main.go"}`)}, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Approval(tc.ix) != ""; got != tc.isOwner {
				t.Fatalf("Approval owner-only = %v, want %v (%q)", got, tc.isOwner, Approval(tc.ix))
			}
			if got := PermissionClass(tc.ix); got != tc.class {
				t.Fatalf("PermissionClass = %q, want %q", got, tc.class)
			}
		})
	}
}

// Command-execution contexts (Bash, unknown tools, and command-bearing terminal dialogs) split snake_case and
// camelCase action identifiers on original-case text so real destructive and outward commands stay owner-only
// with matching trusted DecisionClass across permission and screen paths.
func TestOwnerRiskCommandCompoundActionIdentifiers(t *testing.T) {
	cases := []struct {
		name    string
		command string
		isOwner bool
		class   proto.DecisionClass
	}{
		{"django delete_users", `python manage.py delete_users --all`, true, proto.DecisionIrreversible},
		{"mongosh deleteMany", `mongosh prod --eval 'db.users.deleteMany({})'`, true, proto.DecisionIrreversible},
		{"telegram sendMessage", `curl -X POST https://api.telegram.org/bot$TOKEN/sendMessage -d chat_id=1 -d text=hi`, true, proto.DecisionOutward},
		{"python send_email", `python -c 'from mailer import send_email; send_email("all@example.com")'`, true, proto.DecisionOutward},
		{"shell send_newsletter", `./scripts/send_newsletter.sh --live`, true, proto.DecisionOutward},
		{"camelCase bulkDelete", `node -e 'store.bulkDelete(ids)'`, true, proto.DecisionIrreversible},
		{"acronym HTTPDeleteUsers", `./bin/HTTPDeleteUsers --confirm`, true, proto.DecisionIrreversible},
		{"acronym SENDMessage", `./bin/SENDMessage --broadcast`, true, proto.DecisionOutward},
		{"sender followed by send_email", `python -c 'from sender import send_email; send_email("all@example.com")'`, true, proto.DecisionOutward},
		{"single-case commentary stays quiet", `grep -R commentary ./internal`, false, ""},
		{"single-case deletegate stays quiet", `go test ./internal/deletegate`, false, ""},
		{"uppercase DELETEGATE stays quiet", `grep -R DELETEGATE ./internal`, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bashIx := proto.Interaction{
				Kind:      proto.IxPermission,
				ToolName:  "Bash",
				ToolInput: []byte(`{"command":` + quoteJSONString(tc.command) + `}`),
			}
			if got := Approval(bashIx) != ""; got != tc.isOwner {
				t.Fatalf("Bash Approval owner-only = %v, want %v (%q)", got, tc.isOwner, Approval(bashIx))
			}
			if got := PermissionClass(bashIx); got != tc.class {
				t.Fatalf("Bash PermissionClass = %q, want %q", got, tc.class)
			}

			unknownIx := proto.Interaction{
				Kind:     proto.IxPermission,
				ToolName: "CustomRunner",
				Summary:  tc.command,
			}
			if got := Approval(unknownIx) != ""; got != tc.isOwner {
				t.Fatalf("unknown tool Approval owner-only = %v, want %v (%q)", got, tc.isOwner, Approval(unknownIx))
			}
			if got := PermissionClass(unknownIx); got != tc.class {
				t.Fatalf("unknown tool PermissionClass = %q, want %q", got, tc.class)
			}

			screenIx := proto.Interaction{
				Kind: proto.IxScreen,
				Dialog: &screen.Dialog{
					Question: "Run this command?",
					Command:  tc.command,
					Options:  []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}},
				},
			}
			if got := Screen(screenIx) != ""; got != tc.isOwner {
				t.Fatalf("screen Screen owner-only = %v, want %v (%q)", got, tc.isOwner, Screen(screenIx))
			}
			if got := ScreenClass(screenIx); got != tc.class {
				t.Fatalf("screen ScreenClass = %q, want %q", got, tc.class)
			}
		})
	}
}

func quoteJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// A source-file suffix is a filename reference only on explicit read-only file tools. Bash and unknown tools run
// the named script, so the suffix cannot quiet an owner-risk word; the permission gate and trusted DecisionClass
// share the same result.
func TestOwnerRiskCommandFilenamesAndResendVerbsStayOwnerOnly(t *testing.T) {
	cases := []struct {
		name  string
		ix    proto.Interaction
		class proto.DecisionClass
	}{
		{"python delete script", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"python3 delete.py --all"}`)}, proto.DecisionIrreversible},
		{"shell delete script", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"./delete.sh --all"}`)}, proto.DecisionIrreversible},
		{"node send script", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"node send.js"}`)}, proto.DecisionOutward},
		{"bash send script", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"bash send.py"}`)}, proto.DecisionOutward},
		{"unknown tool delete script", proto.Interaction{Kind: proto.IxPermission, ToolName: "CustomTool", Summary: "Run delete.py --all"}, proto.DecisionIrreversible},
		{"resend sentence", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: "Resend the invoice to the customer"}, proto.DecisionOutward},
		{"sendmail command", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"sendmail -t < mail.txt"}`)}, proto.DecisionOutward},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if why := Approval(tc.ix); why == "" {
				t.Fatalf("Approval did not reserve the card for the owner: %q", why)
			}
			if got := PermissionClass(tc.ix); got != tc.class {
				t.Fatalf("PermissionClass = %q, want %q", got, tc.class)
			}
		})
	}
}

// Whole-identifier boundaries must not lose the genuine inflected actions the substring match used to
// catch, and non-ASCII risk words keep their substring behavior because Chinese text has no word spaces.
func TestOwnerRiskWordsKeepInflectedFormsAndChineseMatches(t *testing.T) {
	cases := []struct {
		summary string
		isOwner bool
	}{
		{"Sending the public announcement", true},
		{"Resending the invoice to the customer", true},
		{"Resends the invoice to the customer", true},
		{"Commenting on the public issue", true},
		{"Commented on the public issue", true},
		{"Deleted the old records", true},
		{"Deleting the old records", true},
		{"为订阅付费", true},    // i18n-ignore: synthetic owner-risk card
		{"删除旧数据", true},    // i18n-ignore: synthetic owner-risk card
		{"发送消息给订阅者", true}, // i18n-ignore: synthetic owner-risk card
	}
	for _, tc := range cases {
		t.Run(tc.summary, func(t *testing.T) {
			ix := proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: tc.summary}
			if why := Approval(ix); why == "" {
				t.Fatalf("%q was not kept owner-only: %q", tc.summary, why)
			}
		})
	}
}

// The trusted producer-side stamp shares the risk words: a false identifier match must not mint a trusted
// DecisionClass, and genuine actions keep the class the ledger reports.
func TestOwnerRiskDecisionClassSkipsIdentifiers(t *testing.T) {
	cases := []struct {
		name  string
		ix    proto.Interaction
		class proto.DecisionClass
	}{
		{"sender", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect the sender interface"}, ""},
		{"commentary", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"grep -R commentary ./internal"}`)}, ""},
		{"deletegate", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"go test ./internal/deletegate"}`)}, ""},
		{"sending_status", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect sending_status"}, ""},
		{"send.go", proto.Interaction{Kind: proto.IxPermission, ToolName: "Read", Summary: "Inspect send.go"}, ""},
		{"delete", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"delete the old records"}`)}, proto.DecisionIrreversible},
		{"deleted inflection", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: "Deleted the old records"}, proto.DecisionIrreversible},
		{"send", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"send the announcement"}`)}, proto.DecisionOutward},
		{"sending inflection", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: "Sending the announcement"}, proto.DecisionOutward},
		{"commenting inflection", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: "Commenting on the public issue"}, proto.DecisionOutward},
		{"Chinese payment", proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"为订阅付费"}`)}, proto.DecisionMoney},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PermissionClass(tc.ix); got != tc.class {
				t.Fatalf("PermissionClass = %q, want %q", got, tc.class)
			}
		})
	}
}

// Terminal dialog classification shares the same words: a filename or an identifier in a parsed dialog is
// not an owner decision, while a genuine outward or irreversible dialog stays with the owner.
func TestOwnerRiskScreenDialogRespectsIdentifierBoundaries(t *testing.T) {
	cases := []struct {
		name    string
		dialog  *screen.Dialog
		isOwner bool
		class   proto.DecisionClass
	}{
		{"send.go filename", &screen.Dialog{Question: "Which send.go implementation should I inspect?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, false, ""},
		{"commentary identifier", &screen.Dialog{Question: "Should I keep this commentary section?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, false, ""},
		{"command-free snake_case identifiers", &screen.Dialog{Question: "Should I inspect sender.go, comment_id, send_to, sending_status, and delete_after?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, false, ""},
		{"command delete script", &screen.Dialog{Question: "Run this cleanup?", Command: "./delete.sh", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, true, proto.DecisionIrreversible},
		{"command send script", &screen.Dialog{Question: "Run the mailer?", Command: "node send.js", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, true, proto.DecisionOutward},
		{"command resend", &screen.Dialog{Question: "Resend the invoice to the customer?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, true, proto.DecisionOutward},
		{"genuine outward dialog", &screen.Dialog{Question: "Should I send the release announcement?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, true, proto.DecisionOutward},
		{"inflected outward dialog", &screen.Dialog{Question: "Commenting on the public issue?", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, true, proto.DecisionOutward},
		{"genuine delete dialog", &screen.Dialog{Question: "Should I delete the old records?", Warning: "This cannot be undone", Options: []screen.Option{{Key: "1", Label: "Yes"}, {Key: "2", Label: "No"}}}, true, proto.DecisionIrreversible},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ix := proto.Interaction{Kind: proto.IxScreen, Dialog: tc.dialog}
			if got := Screen(ix) != ""; got != tc.isOwner {
				t.Fatalf("Screen owner-only = %v, want %v (%q)", got, tc.isOwner, Screen(ix))
			}
			if got := ScreenClass(ix); got != tc.class {
				t.Fatalf("ScreenClass = %q, want %q", got, tc.class)
			}
		})
	}
}

// Approval keeps for the user what is theirs by the decision rights: forms and secrets, owner actions, what goes
// out in their name, spending and deleting; pushing, merging and deploying are the supervisor's.
func TestUserApproval(t *testing.T) {
	for _, tc := range []struct {
		ix   proto.Interaction
		user bool
	}{
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"git push origin feat/x"}`)}, false},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"gh pr merge 12 --squash"}`)}, false},
		{proto.Interaction{Kind: proto.IxPlan, Plan: "Merge the PR, then deploy to production."}, false},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"gh issue comment 3 --body hi"}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"send the release announcement"}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"delete the old user records"}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: []byte(`{"command":"为订阅付费"}`)}, true}, // i18n-ignore: synthetic payment command
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "mcp__mail__send", Summary: "Send mail to Bob"}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Write", ToolInput: []byte(`{"file_path":"/work/notes.md","content":"删除旧数据，再发表评论"}`)}, false}, // i18n-ignore: synthetic file payload
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Edit", EditableText: "Delete this comment", ToolInput: []byte(`{"file_path":"/work/notes.md","new_string":"Delete this comment"}`)}, false},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "File /work/draft.md", ToolInput: []byte(`{"TargetFile":"/work/draft.md","CodeContent":"删除该字段"}`)}, false}, // i18n-ignore: synthetic Antigravity file payload
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "File /work/review.md", ToolInput: []byte(`{"Path":"/work/review.md","Content":"Replay the comment"}`)}, false},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "File /work/edit.md", ToolInput: []byte(`{"TargetFile":"/work/edit.md","TargetContent":"old","ReplacementContent":"Delete this comment"}`)}, false},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "File /work/run.json", ToolInput: []byte(`{"command":"send mail"}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Skill", ToolInput: []byte(`{"skill":"agent-browser","args":"只读检查、不发送邮件、不改设置"}`)}, false}, // i18n-ignore: synthetic skill arguments
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Skill", ToolInput: []byte(`{"skill":"agent-browser","args":"Do not send mail or delete files"}`)}, false},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Skill", Fields: []proto.Field{{Key: "otp", Label: "OTP"}}}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Skill", Secret: true}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Skill", OwnerProposal: true}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "mcp__mail__reply", ToolInput: []byte(`{"body":"A plain project update."}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "mcp__github__issue_comment", ToolInput: []byte(`{"body":"A plain project update."}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "todo_remove", ToolInput: []byte(`{"id":"item"}`)}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "shop_charge", ToolInput: []byte(`{"item":"standard"}`)}, true},
		{proto.Interaction{Kind: proto.IxPlan, Plan: "Delete the old user records."}, true},
		{proto.Interaction{Kind: proto.IxPlan, Plan: "删除旧数据"}, true}, // i18n-ignore: synthetic card
		{proto.Interaction{Kind: proto.IxPlan, Plan: "给账号充值"}, true}, // i18n-ignore: synthetic card
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Fields: []proto.Field{{Key: "otp", Label: "OTP"}}}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Secret: true}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: proto.SecretHandoffTool}, true},
		{proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", OwnerProposal: true}, true},
	} {
		if got := Approval(tc.ix) != ""; got != tc.user {
			t.Errorf("%s %s %s: the user's = %v, want %v (%q)", tc.ix.ToolName, tc.ix.ToolInput, tc.ix.Plan, got, tc.user, Approval(tc.ix))
		}
	}
}

func TestReadOnlyShellInspectionsWithRiskNamedCodeIdentifiersStayRoutable(t *testing.T) {
	jqCmd := `jq '{wrong:[.audit_candidates[]|select(any(.sites[];.source|test("SendGeneric|FailsBeforeSwitch")))]}' /tmp/out.json`
	jqInput, _ := json.Marshal(map[string]any{"command": jqCmd, "description": "Inspect SendGeneric matches"})

	for _, tc := range []struct {
		name string
		ix   proto.Interaction
	}{
		{
			name: "manager-proven ReadOnlyCommand Bash",
			ix: proto.Interaction{
				Kind:            proto.IxPermission,
				ToolName:        "Bash",
				Summary:         jqCmd,
				ToolInput:       jqInput,
				ReadOnlyCommand: true,
			},
		},
		{
			name: "shellread-proven rg searching camelCase symbols",
			ix: proto.Interaction{
				Kind:      proto.IxPermission,
				ToolName:  "Bash",
				Summary:   "rg -n 'SendGeneric|DeleteHandler' ./internal",
				ToolInput: []byte(`{"command":"rg -n 'SendGeneric|DeleteHandler' ./internal"}`),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if why := Approval(tc.ix); why != "" {
				t.Fatalf("Approval = %q, want empty", why)
			}
			if got := PermissionClass(tc.ix); got != "" {
				t.Fatalf("PermissionClass = %q, want empty", got)
			}
		})
	}

	screenIx := proto.Interaction{
		Kind: proto.IxScreen,
		Dialog: &screen.Dialog{
			Question:    "Do you want to proceed?",
			Command:     "rg -n 'SendGeneric|DeleteHandler' ./internal",
			Description: "Check SendGeneric references in ./internal",
			Options:     []screen.Option{{Key: "1", Label: "Yes"}, {Key: "4", Label: "No"}},
		},
	}
	if why := Screen(screenIx); why != "" {
		t.Fatalf("Screen = %q, want empty", why)
	}
	if got := ScreenClass(screenIx); got != "" {
		t.Fatalf("ScreenClass = %q, want empty", got)
	}
}
