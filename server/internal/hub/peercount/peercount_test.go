package peercount

import (
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestIndexClassifiesFoldedAndDerivedMachines(t *testing.T) {
	idx := NewIndex()
	// Folded direct machine: non-derived, carries both direct and member-hub paths.
	idx.Record(false, []devicewire.PathInfo{
		{Via: "link", HubID: "hub-center", ID: "workstation", OK: true, Active: true},
		{Via: "hub", HubID: "hub-folded", ID: "workstation", OK: true},
		{Via: "hub", HubID: "hub-mixed", ID: "shared-box", OK: true},
	})
	// Derived relayed machines: derived=true, only member-hub path.
	idx.Record(true, []devicewire.PathInfo{
		{Via: "hub", HubID: "hub-mixed", ID: "relayed-box", OK: true, Active: true},
	})
	idx.Record(true, []devicewire.PathInfo{
		{Via: "hub", HubID: "hub-remote", ID: "only-relayed", OK: true, Active: true},
	})

	count := func(hub string, ids ...string) (int, int) {
		return idx.Count(hub, len(ids), func(i int) string { return ids[i] })
	}
	if r, d := count("hub-folded", "workstation"); r != 0 || d != 1 {
		t.Errorf("hub-folded = %d/%d, want 0/1", r, d)
	}
	if r, d := count("hub-mixed", "shared-box", "relayed-box"); r != 1 || d != 1 {
		t.Errorf("hub-mixed = %d/%d, want 1/1", r, d)
	}
	if r, d := count("hub-remote", "only-relayed"); r != 1 || d != 0 {
		t.Errorf("hub-remote = %d/%d, want 1/0", r, d)
	}
	if r, d := count("hub-center", "unmapped"); r != 0 || d != 0 {
		t.Errorf("unmapped = %d/%d, want 0/0", r, d)
	}
}

func TestFormatMachinesLocales(t *testing.T) {
	cases := []struct {
		lang                   i18n.Lang
		total, relayed, direct int
		want                   string
	}{
		{i18n.En, 1, 0, 0, "1 computer"},
		{i18n.En, 2, 0, 0, "2 computers"},
		{i18n.En, 1, 0, 1, "1 computer, reached directly here"},
		{i18n.En, 2, 0, 2, "2 computers, reached directly here"},
		{i18n.En, 1, 1, 0, "1 computer, relayed"},
		{i18n.En, 2, 1, 1, "2 computers (1 relayed, 1 reached directly here)"},
		{i18n.ZhHans, 1, 0, 1, "1 台电脑，本机已直连"},
		{i18n.ZhHans, 1, 1, 0, "1 台电脑，经此中转"},
		{i18n.ZhHans, 2, 1, 1, "2 台电脑（1 台经此中转，1 台本机已直连）"},
		{i18n.Ja, 1, 0, 1, "コンピューター1台（このハブから直接接続済み）"},
		{i18n.Ja, 1, 1, 0, "コンピューター1台（中継）"},
		{i18n.Ja, 2, 1, 1, "コンピューター2台（中継1台、直接接続済み1台）"},
	}
	for _, tc := range cases {
		if got := FormatMachines(tc.lang, tc.total, tc.relayed, tc.direct); got != tc.want {
			t.Errorf("FormatMachines(%s, %d, %d, %d) = %q, want %q", tc.lang, tc.total, tc.relayed, tc.direct, got, tc.want)
		}
	}
}
