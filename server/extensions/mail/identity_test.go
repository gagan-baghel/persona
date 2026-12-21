package mail

import "testing"

func TestPersistedMailKeys(t *testing.T) {
	if got := FormatAccountID([6]byte{0, 0x11, 0x22, 0xaa, 0xbb, 0xcc}); got != "acc_001122aabbcc" {
		t.Fatalf("account ID = %q", got)
	}
	if got := StripSubjectPrefix("[list] Re:  PLAN\t Q4"); got != "PLAN\t Q4" {
		t.Fatalf("unprefixed subject = %q", got)
	}
	for _, tc := range []struct{ subject, from, want string }{
		{"[list] Re:  PLAN\t Q4", "other@example.com", "9a23ef644ef8"},
		{"答复： AW: Fwd: plan q4", "", "9a23ef644ef8"}, // i18n-ignore
		{"[list] Re:", " Me@Example.com ", "5f820deaf6b5"},
		{"", "", "da39a3ee5e6b"},
	} {
		if got := ThreadKey(tc.subject, tc.from); got != tc.want {
			t.Errorf("thread %q = %q, want %q", tc.subject, got, tc.want)
		}
	}
	for mailbox, want := range map[string]string{
		"": "acc_1", "inBoX": "acc_1",
		"Work:#/2026": "acc_1:m:V29yazojLzIwMjY",
		"work:#/2026": "acc_1:m:d29yazojLzIwMjY",
		"票据":          "acc_1:m:56Wo5o2u", // i18n-ignore
	} {
		if got := FolderKey("acc_1", mailbox); got != want {
			t.Errorf("mailbox %q = %q, want %q", mailbox, got, want)
		}
	}
}
