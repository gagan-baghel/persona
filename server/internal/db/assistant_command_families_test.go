package db

import (
	"context"
	"testing"
)

// Global command-family grants are cross-conversation: one granted family answers every later card
// naming it, while an ungranted family or a partial multi-family card does not.
func TestAssistantCommandFamilies(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	if err := d.AllowCommandFamilies(ctx, "飞书", []string{"lark-cli:base", "lark-cli:docs"}); err != nil {
		t.Fatal(err)
	}
	if err := d.AllowCommandFamilies(ctx, "飞书", []string{"lark-cli:base"}); err != nil { // idempotent
		t.Fatal(err)
	}
	for _, c := range []struct {
		families []string
		want     bool
	}{
		{[]string{"lark-cli:base"}, true},
		{[]string{"lark-cli:docs", "lark-cli:base"}, true},
		{[]string{"lark-cli:calendar"}, false},
		{[]string{"lark-cli:base", "lark-cli:im"}, false}, // every family must be granted
		{nil, false},
		{[]string{}, false},
	} {
		got, err := d.CommandFamiliesAllowed(ctx, c.families)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("CommandFamiliesAllowed(%v) = %v, want %v", c.families, got, c.want)
		}
	}
	grants, err := d.CommandFamilyGrants(ctx)
	if err != nil || len(grants) != 2 {
		t.Fatalf("grants=%+v err=%v", grants, err)
	}
	if err := d.RevokeCommandFamily(ctx, "lark-cli:base"); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.CommandFamiliesAllowed(ctx, []string{"lark-cli:base"}); err != nil || ok {
		t.Fatalf("after revoke base: ok=%v err=%v", ok, err)
	}
	if ok, err := d.CommandFamiliesAllowed(ctx, []string{"lark-cli:docs"}); err != nil || !ok {
		t.Fatalf("revoke must not touch docs: ok=%v err=%v", ok, err)
	}
	if err := d.RevokeCommandFamily(ctx, "lark-cli:base"); err != nil { // idempotent
		t.Fatal(err)
	}
}
