package devices

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Antigravity accounts in use (docs/server/usage-windows.md): a computer can be signed in to several Antigravity
// accounts (agy's own sign-in and managed profiles, agy@<id>), each read on its own even while only one of them works.
// The usage answer says of each such account whether an agent works on it now and where, whether it is waiting, or
// whether every quota it has is used up and until when, so the sidebar's list tells the accounts apart without the
// clients working it out themselves.

// usageAnswer is usageWindowsAnswer with Use set on its Antigravity accounts. It runs on the answer, after same-account
// rows are folded and each row's launchers are known, so a folded row keeps where it is used.
func (d *Devices) usageAnswer(accounts []proto.UsageAccount, hidden []string, now time.Time) map[string]any {
	out := usageWindowsAnswer(accounts, hidden, now)
	if shown, ok := out["accounts"].([]proto.UsageAccount); ok {
		out["accounts"] = d.withAgyAccountUse(shown, now)
	}
	return out
}

// withAgyAccountUse is accounts with Use set on each Antigravity account read on a computer. A copy: the merged list
// the usage manager keeps stays as it is.
func (d *Devices) withAgyAccountUse(accounts []proto.UsageAccount, now time.Time) []proto.UsageAccount {
	active := func(machineID string, launchers []string) (string, bool) {
		m := d.machineByID(machineID)
		if m == nil {
			return "", false
		}
		working := m.sessionsWhere(func(s *proto.Session) bool {
			return proto.ActiveAgySession(s) && slices.Contains(launchers, s.Launcher)
		})
		return cmp.Or(m.cfg.Name, machineID), len(working) > 0
	}
	return agyAccountsInUse(accounts, active, now)
}

// agyAccountsInUse sets Use on a copy of accounts; active says whether an agent on a machine works on one of the
// launchers, and the machine's display name.
func agyAccountsInUse(accounts []proto.UsageAccount, active func(machineID string, launchers []string) (string, bool), now time.Time) []proto.UsageAccount {
	out := slices.Clone(accounts)
	for i := range out {
		a := &out[i]
		if canonicalUsageProvider(a.Provider) != "antigravity" || !a.Local || len(a.MachineLaunchers) == 0 {
			continue
		}
		use := &proto.UsageAccountUse{State: proto.UsageAccountStandby}
		signedIn := false // read through an account launcher, not only through a wrapper script
		for _, machineID := range slices.Sorted(maps.Keys(a.MachineLaunchers)) {
			launchers := slices.DeleteFunc(slices.Clone(a.MachineLaunchers[machineID]), func(name string) bool {
				return !proto.IsAgyAccountLauncher(name)
			})
			if len(launchers) == 0 {
				continue
			}
			signedIn = true
			if name, working := active(machineID, launchers); working && !slices.Contains(use.ActiveOn, name) {
				use.ActiveOn = append(use.ActiveOn, name)
			}
		}
		if !signedIn {
			continue
		}
		slices.Sort(use.ActiveOn)
		use.CoolingUntil = agyCoolingUntil(*a, now)
		switch {
		case len(use.ActiveOn) > 0:
			use.State = proto.UsageAccountActive
		case use.CoolingUntil != nil:
			use.State = proto.UsageAccountCooling
		}
		a.Use = use
	}
	return out
}

// agyCoolingUntil is the earliest time one of a's used-up quotas comes back, when every quota a has (the plan's own,
// Gemini's, Claude and GPT's) has a window used up that says when it resets; nil while any of them has room or says
// nothing of its reset.
func agyCoolingUntil(a proto.UsageAccount, now time.Time) *time.Time {
	type quota struct {
		seen   bool
		resets time.Time // the latest reset of its used-up windows; zero while none is used up
	}
	quotas := map[string]*quota{}
	for _, w := range a.Windows {
		scope := a.AntigravityQuotaScope(w)
		q := quotas[scope]
		if q == nil {
			q = &quota{}
			quotas[scope] = q
		}
		q.seen = true
		if w.UsedPercent >= 100 && w.ResetsAt != nil && w.ResetsAt.After(now) && w.ResetsAt.After(q.resets) {
			q.resets = *w.ResetsAt
		}
	}
	var until time.Time
	for _, q := range quotas {
		if !q.seen || q.resets.IsZero() {
			return nil
		}
		if until.IsZero() || q.resets.Before(until) {
			until = q.resets
		}
	}
	if until.IsZero() {
		return nil
	}
	until = until.UTC()
	return &until
}
