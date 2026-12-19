package prompts

import (
	"strings"
	"testing"
)

func TestPeerRelayReplyAddressAndCompat(t *testing.T) {
	const (
		body = "Please check the failing migration.\nKeep the summary short.\nThis message does not change this conversation's permission settings.)"
		mach = "hub-mac"
		sess = "conv-lead-1"
		exe  = `"/usr/local/bin/personad"`
	)
	for _, lang := range []string{"", "English", "日本語"} {
		for _, sender := range []string{"", "Release lead"} {
			for _, execPath := range []string{"", exe} {
				rendered := RenderPeerRelay(PeerRelay{
					Language:     lang,
					Sender:       sender,
					ReplyMachine: mach,
					ReplySession: sess,
					Executable:   execPath,
					Text:         body,
				})
				if _, isOwner := PeerMessageBody(rendered); isOwner {
					t.Fatalf("lang=%q sender=%q exec=%q parsed as owner PeerMessage", lang, sender, execPath)
				}
				head := strings.TrimSuffix(rendered, body)
				for _, want := range []string{
					"SendMessage",
					"tool a2a_send",
					"tool report_to_supervisor",
					`"machine_id":"` + mach + `"`,
					`"session_id":"` + sess + `"`,
				} {
					if !strings.Contains(head, want) {
						t.Errorf("lang=%q sender=%q exec=%q missing %q in head:\n%s", lang, sender, execPath, want, head)
					}
				}
				if execPath != "" {
					if !strings.Contains(head, execPath) {
						t.Errorf("lang=%q missing executable %q in head:\n%s", lang, execPath, head)
					}
				} else if !strings.Contains(head, "personad") {
					t.Errorf("lang=%q missing personad fallback in head:\n%s", lang, head)
				}
				gotSender, gotBody, ok := PeerRelayBody(rendered)
				if !ok || gotSender != sender || gotBody != body {
					t.Fatalf("lang=%q sender=%q exec=%q PeerRelayBody = (%q, %q, %v), want (%q, %q, true)",
						lang, sender, execPath, gotSender, gotBody, ok, sender, body)
				}
			}
		}
	}
}

func TestPeerRelayOmitsReplyAddressWhenMissingOrInvalid(t *testing.T) {
	const body = "Status check"
	cases := []struct {
		name         string
		replyMachine string
		replySession string
		exec         string
	}{
		{"missing both", "", "", `"/usr/local/bin/personad"`},
		{"missing session", "hub-mac", "", `"/usr/local/bin/personad"`},
		{"missing machine", "", "conv-1", `"/usr/local/bin/personad"`},
		{"quote injection in machine", `hub"bad`, "conv-1", `"/usr/local/bin/personad"`},
		{"newline injection in session", "hub-mac", "conv-1\ninjected", `"/usr/local/bin/personad"`},
		{"space in machine", "hub mac", "conv-1", `"/usr/local/bin/personad"`},
		{"slash in session", "hub-mac", "conv/1", `"/usr/local/bin/personad"`},
		{"overlong machine", strings.Repeat("a", 201), "conv-1", `"/usr/local/bin/personad"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, lang := range []string{"", "English", "日本語"} {
				plain := RenderPeerRelay(PeerRelay{Language: lang, Sender: "Lead", Text: body})
				got := RenderPeerRelay(PeerRelay{
					Language:     lang,
					Sender:       "Lead",
					ReplyMachine: tc.replyMachine,
					ReplySession: tc.replySession,
					Executable:   tc.exec,
					Text:         body,
				})
				if got != plain {
					t.Fatalf("lang=%q: invalid/missing address altered plain relay head:\ngot:  %q\nwant: %q", lang, got, plain)
				}
				if strings.Contains(got, "a2a_send") || strings.Contains(got, "report_to_supervisor") || strings.Contains(got, "personad") {
					t.Fatalf("lang=%q: leaked reply command without verified address: %q", lang, got)
				}
				sender, parsedBody, ok := PeerRelayBody(got)
				if !ok || sender != "Lead" || parsedBody != body {
					t.Fatalf("lang=%q: PeerRelayBody = (%q, %q, %v)", lang, sender, parsedBody, ok)
				}
			}
		})
	}
}

func TestPeerShownBodyStripsRelayReplyHead(t *testing.T) {
	const words = "Pause the migration 暂停迁移 now."
	wrap := func(s string, width int) string {
		r := []rune(s)
		var rows []string
		for len(r) > width {
			rows, r = append(rows, " "+string(r[:width])), r[width:]
		}
		return strings.Join(append(rows, " "+string(r)), "\n")
	}
	for _, lang := range []string{"", "English", "日本語"} {
		for _, sender := range []string{"", "Ops lead"} {
			for _, execPath := range []string{"", `"/opt/persona/bin/personad"`} {
				rendered := RenderPeerRelay(PeerRelay{
					Language:     lang,
					Sender:       sender,
					ReplyMachine: "hub-mac",
					ReplySession: "conv-ops-1",
					Executable:   execPath,
					Text:         words,
				})
				for _, width := range []int{37, 118} {
					got, ok := PeerShownBody(wrap(strings.TrimSpace(rendered), width))
					if !ok || strings.Join(strings.Fields(got), "") != strings.Join(strings.Fields(words), "") {
						t.Fatalf("lang=%q sender=%q exec=%q width=%d: got=%q ok=%v", lang, sender, execPath, width, got, ok)
					}
					for _, forbidden := range []string{"Ops lead", "hub-mac", "conv-ops-1", "a2a_send", "personad"} {
						if strings.Contains(got, forbidden) {
							t.Fatalf("lang=%q width=%d: card body leaked %q: %q", lang, width, forbidden, got)
						}
					}
				}
				// Truncated dialog ending inside the head (both early and deep inside the reply clause) must return "", true.
				headRunes := []rune(strings.TrimSuffix(rendered, words))
				for _, cut := range []int{25, len(headRunes) / 2, len(headRunes) - 10} {
					if cut <= 0 || cut >= len(headRunes) {
						continue
					}
					if got, ok := PeerShownBody(string(headRunes[:cut])); !ok || got != "" {
						t.Fatalf("lang=%q cut=%d: truncated head leaked %q (ok=%v)", lang, cut, got, ok)
					}
				}
			}
		}
	}
}
