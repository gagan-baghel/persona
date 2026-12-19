package historyconsent_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/kb/historyconsent"
)

// personalRead builds a personal (mine + mentions) Read with the given mine and mention context widths.
func personalRead(t *testing.T, mineCtx, mentionCtx int) historyconsent.Read {
	t.Helper()
	present := mustOK(t, historyconsent.ParseFlag(true))
	off := mustOK(t, historyconsent.ParseFlag(false))
	on := mustOK(t, historyconsent.ParseFlag(true))
	mc := mustOK(t, historyconsent.ParseCount(mineCtx))
	nc := mustOK(t, historyconsent.ParseCount(mentionCtx))
	days := mustOK(t, historyconsent.ParseDays(365))
	out := historyconsent.NewReadBuilder().
		Present(present).Whole(off).Personal(on).Mine(on).Mentions(on).
		Context(mc).MentionContext(nc).Days(days).Build()
	return mustOK(t, out)
}

// Widening the mention context takes an approval back exactly like widening the mine context; the zero value of the
// new field (old records) compares as no mention window.
func TestReadWiderMentionContext(t *testing.T) {
	oldApproval := personalRead(t, 50, 0) // an old approval: mentions alone, no context
	wideApproval := personalRead(t, 50, 50)
	cases := []struct {
		name string
		p, q historyconsent.Read
		want bool
	}{
		{"mention context added over old record", personalRead(t, 50, 50), oldApproval, true},
		{"mention context grows", personalRead(t, 50, 9), personalRead(t, 50, 0), true},
		{"mention context equal to old", personalRead(t, 50, 0), oldApproval, false},
		{"mention context equal", personalRead(t, 50, 9), personalRead(t, 50, 9), false},
		{"mention context shrinks", personalRead(t, 50, 1), wideApproval, false},
		{"mine context grows", personalRead(t, 60, 0), oldApproval, true},
		{"unchanged", personalRead(t, 50, 0), oldApproval, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.Wider(tc.q); got != tc.want {
				t.Fatalf("Wider(%+v, %+v) = %v, want %v", tc.p, tc.q, got, tc.want)
			}
		})
	}
}
