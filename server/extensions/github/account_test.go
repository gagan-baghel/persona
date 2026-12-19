package github

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestAccountRotationAndRestore(t *testing.T) {
	var a Account
	if !a.Restore(&AccountRecord{Login: "one", Epoch: 3, Unsettled: true}) || a.Known() {
		t.Fatal("a restored identity is not proof of a login")
	}
	first := a.Replace("synthetic-first")
	if !a.Adopt(first, "ONE", "") || a.Epoch() != 3 {
		t.Fatal("legacy account changed")
	}
	rotated := a.Replace("synthetic-second")
	if a.Known() || a.Adopt(first, "other", "") || !a.Adopt(rotated, "one", "GitHub.Com") || a.Epoch() != 3 {
		t.Fatal("late response or rotation changed the identity")
	}
	if !a.Adopt(a.Replace("synthetic-third"), "two", "") || a.Epoch() != 4 {
		t.Fatal("a different account kept its predecessor's epoch")
	}
	var resumed Account
	r := a.Record(true)
	if !resumed.Restore(&r) || !r.Unsettled {
		t.Fatal("lost pending settlement")
	}
	if !resumed.Adopt(resumed.Replace("synthetic-fourth"), "two", "code.example.org") || resumed.Epoch() != 5 {
		t.Fatal("same name on a different host inherited the epoch")
	}
	scoped := AsEpoch(AsEpoch(t.Context(), 3), 5)
	if got, bound := BoundEpoch(scoped); !bound || got != 3 {
		t.Fatal("an old request was rebound")
	}
	for _, v := range []any{a, r, DefaultSource("box"), DeviceResult{token: "synthetic-secret"}, DeviceCode{code: "synthetic-code"}} {
		raw, err := json.Marshal(v)
		if err != nil || strings.Contains(string(raw), "synthetic-") {
			t.Fatal("sign-in material in a public projection", err)
		}
	}
}

func TestSourceAndHost(t *testing.T) {
	a := DefaultSource("one")
	if !AllowsMachine(a, "one", "GITHUB.COM", "") || AllowsMachine(a, "two", "", "") || AllowsMachine(a, "one", "", "other.example.org") || AllowsMachine(DefaultSource(""), "one", "", "") {
		t.Fatal("machine grant did not follow the selected source and host")
	}
	if !MatchesHost("", "") || !MatchesHost("github.com", "GITHUB.COM") || MatchesHost("code.example.org", "") {
		t.Fatal("device host binding")
	}
}

func TestResolveDropsStaleAnswers(t *testing.T) {
	var a Account
	a.Choose(DefaultSource("one"))
	a.Replace("synthetic-first")
	calls := 0
	current := func(context.Context) (Account, error) { return a, nil }
	verify := func(_ context.Context, c Account) (Account, error) {
		calls++
		if calls == 1 {
			a.Replace("synthetic-second")
		}
		if !a.Adopt(c.Generation(), "one", "") {
			return Account{}, ErrAccountChanged
		}
		return a, nil
	}
	got, err := Resolve(t.Context(), false, Known, current, verify)
	if err != nil || got.Token() != "synthetic-second" || !got.Known() || calls != 2 {
		t.Fatal("did not recheck the replacement credential", err)
	}
	calls = 0
	got, err = Resolve(t.Context(), false, Ask, current, func(_ context.Context, c Account) (Account, error) {
		calls++
		return c, ErrUnauthorized
	})
	if !errors.Is(err, ErrUnauthorized) || calls != 2 || got.Token() != "" {
		t.Fatal("refusal must refresh once and release no token")
	}
}
