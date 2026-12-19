package larkfamily

import (
	"context"
	"errors"
	"testing"
)

func TestFamilyStoreOfOptionalCapability(t *testing.T) {
	for _, store := range []any{nil, struct{}{}, struct{ SessionStore }{}} {
		family := FamilyStoreOf(store)
		if family != nil {
			t.Fatalf("FamilyStoreOf(%T) = %T, want nil", store, family)
		}
		ix := familyIx("lark-cli:base")
		if scope, err := Resolve(context.Background(), nil, family, ix, false); scope != "" || err != nil {
			t.Fatalf("absent family scope = %q, %v", scope, err)
		}
		if err := PersistKeep(context.Background(), nil, family, ix, false); err != nil {
			t.Fatalf("absent family persist = %v", err)
		}
	}
}

func TestFamilyStoreOfKeepsResults(t *testing.T) {
	ctx := context.Background()
	ix := familyIx("lark-cli:base")
	store := &fakeFamily{granted: map[string]bool{"lark-cli:base": true}}
	family := FamilyStoreOf(store)
	if scope, err := Resolve(ctx, nil, family, ix, false); scope != ScopeFamily || err != nil {
		t.Fatalf("family scope = %q, %v", scope, err)
	}
	if err := PersistKeep(ctx, nil, family, ix, false); err != nil || len(store.kept) != 1 {
		t.Fatalf("family persist = %v, kept = %v", err, store.kept)
	}
	store.fail = true
	if scope, err := Resolve(ctx, nil, family, ix, false); scope != "" || err == nil || err.Error() != "db down" {
		t.Fatalf("unavailable family scope = %q, %v", scope, err)
	}
	if err := PersistKeep(ctx, nil, family, ix, false); err == nil || err.Error() != "db down" {
		t.Fatalf("unavailable family persist = %v", err)
	}
}

type panickingFamily struct{ failure error }

func (s panickingFamily) CommandFamiliesAllowed(context.Context, []string) (bool, error) {
	panic(s.failure)
}

func (s panickingFamily) AllowCommandFamilies(context.Context, string, []string) error {
	panic(s.failure)
}

func TestFamilyStoreOfDoesNotHideDefects(t *testing.T) {
	failure := errors.New("store defect")
	family := FamilyStoreOf(panickingFamily{failure: failure})
	ctx := context.Background()
	ix := familyIx("lark-cli:base")
	for _, operation := range []string{"resolve", "persist"} {
		t.Run(operation, func(t *testing.T) {
			defer func() {
				if got := recover(); got != failure {
					t.Fatalf("panic = %v, want original defect %v", got, failure)
				}
			}()
			if operation == "resolve" {
				_, _ = Resolve(ctx, nil, family, ix, false)
			} else {
				_ = PersistKeep(ctx, nil, family, ix, false)
			}
		})
	}
}
