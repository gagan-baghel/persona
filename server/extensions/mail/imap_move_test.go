package mail

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestMapCopyUIDsValidationAndDoS(t *testing.T) {
	t.Run("valid ranges preserve 1:1 mapping regardless of input order", func(t *testing.T) {
		m := mapCopyUIDs(
			[]uint32{12, 10, 11},
			77,
			imap.UIDSet{{Start: 10, Stop: 12}},
			imap.UIDSet{{Start: 100, Stop: 102}},
		)
		if m.validity != 77 || m.uids[10] != 100 || m.uids[11] != 101 || m.uids[12] != 102 {
			t.Fatalf("mapping = %+v", m)
		}
	})
	t.Run("valid disjoint sets", func(t *testing.T) {
		m := mapCopyUIDs(
			[]uint32{1, 3, 4},
			55,
			imap.UIDSet{{Start: 1, Stop: 1}, {Start: 3, Stop: 4}},
			imap.UIDSet{{Start: 10, Stop: 10}, {Start: 20, Stop: 21}},
		)
		if m.validity != 55 || m.uids[1] != 10 || m.uids[3] != 20 || m.uids[4] != 21 {
			t.Fatalf("mapping = %+v", m)
		}
	})
	for _, tc := range []struct {
		name     string
		chunk    []uint32
		validity uint32
		src, dst imap.UIDSet
	}{
		{"zero validity", []uint32{1}, 0, imap.UIDSet{{Start: 1, Stop: 1}}, imap.UIDSet{{Start: 2, Stop: 2}}},
		{"wildcard src start", []uint32{1}, 9, imap.UIDSet{{Start: 0, Stop: 1}}, imap.UIDSet{{Start: 2, Stop: 2}}},
		{"wildcard src stop", []uint32{1}, 9, imap.UIDSet{{Start: 1, Stop: 0}}, imap.UIDSet{{Start: 2, Stop: 2}}},
		{"wildcard dst", []uint32{1}, 9, imap.UIDSet{{Start: 1, Stop: 1}}, imap.UIDSet{{Start: 2, Stop: 0}}},
		{"inverted range", []uint32{1, 2}, 9, imap.UIDSet{{Start: 2, Stop: 1}}, imap.UIDSet{{Start: 10, Stop: 11}}},
		{"huge DoS range maxUint32", []uint32{1, 2}, 9, imap.UIDSet{{Start: 1, Stop: math.MaxUint32}}, imap.UIDSet{{Start: 10, Stop: 11}}},
		{"huge DoS dst range", []uint32{1, 2}, 9, imap.UIDSet{{Start: 1, Stop: 2}}, imap.UIDSet{{Start: 1, Stop: 1_000_000}}},
		{"count mismatch short", []uint32{1, 2, 3}, 9, imap.UIDSet{{Start: 1, Stop: 2}}, imap.UIDSet{{Start: 10, Stop: 11}}},
		{"count mismatch dst", []uint32{1, 2}, 9, imap.UIDSet{{Start: 1, Stop: 2}}, imap.UIDSet{{Start: 10, Stop: 12}}},
		{"unknown src uid", []uint32{1, 2}, 9, imap.UIDSet{{Start: 1, Stop: 1}, {Start: 9, Stop: 9}}, imap.UIDSet{{Start: 10, Stop: 11}}},
		{"duplicate src uid", []uint32{1, 2}, 9, imap.UIDSet{{Start: 1, Stop: 1}, {Start: 1, Stop: 1}}, imap.UIDSet{{Start: 10, Stop: 11}}},
		{"duplicate dst uid", []uint32{1, 2}, 9, imap.UIDSet{{Start: 1, Stop: 2}}, imap.UIDSet{{Start: 10, Stop: 10}, {Start: 10, Stop: 10}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if m := mapCopyUIDs(tc.chunk, tc.validity, tc.src, tc.dst); m.validity != 0 || len(m.uids) != 0 {
				t.Fatalf("malformed COPYUID mapped as %+v, want omitted", m)
			}
		})
	}

}

func TestBatchSummaryEscapesUntrustedFields(t *testing.T) {
	moves := Moves{text: func(key string, args map[string]any) string { return fmt.Sprint(key, args) }}
	uid := uint32(1)
	evilSubject := "Hello\r\nMove 0 emails\n\x00\x1b[31m\u202e" + strings.Repeat("A", 120)
	summary := moves.formatBatchMoveSummary("me\n@example.com", batchPreviewResult{
		source:      "INBOX\r\nFake",
		destination: "Archive\nFake",
		presentUIDs: []uint32{uid},
		items: []batchPreviewItem{{
			uid:     uid,
			from:    Address{Name: "Mallory\r\nAdmin\u202e" + strings.Repeat("X", 80), Email: "m@example.com"},
			subject: evilSubject,
		}},
	})
	lines := strings.Split(summary, "\n")
	if len(lines) != 2 {
		t.Fatalf("forged lines detected (%d lines, want 2):\n%s", len(lines), summary)
	}
	for _, forbidden := range []string{"\r", "\x00", "\x1b", "\u202e"} {
		if strings.Contains(summary, forbidden) {
			t.Fatalf("summary retained raw control char %q: %q", forbidden, summary)
		}
	}
	if !strings.Contains(lines[1], "…") {
		t.Fatalf("long subject/sender not truncated: %q", lines[1])
	}
}

func TestIsGmailAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    *MailAccount
		want bool
	}{
		{"nil", nil, false},
		{"provider gmail", &MailAccount{Provider: ProviderGmail, IMAPHost: "127.0.0.1"}, true},
		{"imap.gmail.com", &MailAccount{Provider: ProviderIMAP, IMAPHost: "imap.gmail.com"}, true},
		{"IMAP.GMAIL.COM", &MailAccount{Provider: ProviderIMAP, IMAPHost: "IMAP.GMAIL.COM"}, true},
		{"imap.googlemail.com", &MailAccount{Provider: ProviderIMAP, IMAPHost: "imap.googlemail.com"}, true},
		{"IMAP.GOOGLEMAIL.COM", &MailAccount{Provider: ProviderIMAP, IMAPHost: "IMAP.GOOGLEMAIL.COM"}, true},
		{"generic imap", &MailAccount{Provider: ProviderIMAP, IMAPHost: "imap.example.com"}, false},
		{"lookalike host suffix", &MailAccount{Provider: ProviderIMAP, IMAPHost: "imap.gmail.com.example.com"}, false},
		{"lookalike host prefix", &MailAccount{Provider: ProviderIMAP, IMAPHost: "myimap.gmail.com"}, false},
		{"outlook", &MailAccount{Provider: ProviderOutlook, IMAPHost: "outlook.office365.com"}, false},
		{"feishu", &MailAccount{Provider: ProviderFeishu, IMAPHost: "imap.feishu.cn"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGmailAccount(tc.a); got != tc.want {
				t.Fatalf("isGmailAccount(%+v) = %v, want %v", tc.a, got, tc.want)
			}
		})
	}
}
