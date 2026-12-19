package larkfamily

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

type fakeSession struct {
	allowed map[string]bool
	kept    []string
}

func (f *fakeSession) AlwaysAllowed(_ context.Context, _ string, keys []string) (bool, error) {
	for _, k := range keys {
		if !f.allowed[k] {
			return false, nil
		}
	}
	return true, nil
}

func (f *fakeSession) AllowAlways(_ context.Context, _ string, _ string, keys []string) error {
	f.kept = append(f.kept, keys...)
	return nil
}

type fakeFamily struct {
	granted map[string]bool
	kept    [][]string
	fail    bool
}

func (f *fakeFamily) CommandFamiliesAllowed(_ context.Context, families []string) (bool, error) {
	if f.fail {
		return false, errors.New("db down")
	}
	for _, k := range families {
		if !f.granted[k] {
			return false, nil
		}
	}
	return true, nil
}

func (f *fakeFamily) AllowCommandFamilies(_ context.Context, _ string, families []string) error {
	if f.fail {
		return errors.New("db down")
	}
	f.kept = append(f.kept, append([]string(nil), families...))
	return nil
}

func familyIx(families ...string) proto.Interaction {
	return proto.Interaction{
		Kind:       proto.IxPermission,
		SessionID:  "conv-a",
		ToolName:   "飞书",
		FamilyKeys: families,
	}
}

func TestResolveFamilyScopeEveryFamilyMustMatch(t *testing.T) {
	fam := &fakeFamily{granted: map[string]bool{"lark-cli:base": true, "lark-cli:docs": true}}
	ctx := context.Background()
	if scope, err := Resolve(ctx, nil, fam, familyIx("lark-cli:base", "lark-cli:docs"), false); err != nil || scope != ScopeFamily {
		t.Fatalf("all-granted = %q, %v; want family", scope, err)
	}
	if scope, _ := Resolve(ctx, nil, fam, familyIx("lark-cli:base", "lark-cli:im"), false); scope != "" {
		t.Fatalf("missing family must not answer, got scope %q", scope)
	}
	if scope, _ := Resolve(ctx, nil, fam, familyIx("lark-cli:calendar"), false); scope != "" {
		t.Fatalf("unrelated family must not answer, got %q", scope)
	}
}

func TestResolveSessionScopeAndSendBackstop(t *testing.T) {
	sess := &fakeSession{allowed: map[string]bool{"lark:CLI /base/+record-list": true}}
	ix := proto.Interaction{Kind: proto.IxPermission, SessionID: "c", AlwaysKeys: []string{"lark:CLI /base/+record-list"}}
	if scope, _ := Resolve(context.Background(), sess, nil, ix, true); scope != ScopeSession {
		t.Fatalf("session match scope=%q, want session", scope)
	}
	// A card carrying an outbound send key is never honoured from the session scope.
	send := ix
	send.AlwaysKeys = []string{"lark:CLI /im/+messages-send"}
	if scope, _ := Resolve(context.Background(), sess, nil, send, true); scope != "" {
		t.Fatalf("send key must be backstopped, got scope %q", scope)
	}
}

func TestResolveSendKeyBlocksFamilyEvenIfOtherKeysMatch(t *testing.T) {
	fam := &fakeFamily{granted: map[string]bool{"lark-cli:im": true}}
	ix := familyIx("lark-cli:im")
	ix.AlwaysKeys = []string{"lark:CLI /im/+messages-send"}
	if scope, _ := Resolve(context.Background(), nil, fam, ix, false); scope != "" {
		t.Fatalf("family card with a send AlwaysKey must not resolve, got %q", scope)
	}
}

func TestPersistKeepFiltersSendKeysAndStoresFamilies(t *testing.T) {
	sess := &fakeSession{}
	fam := &fakeFamily{}
	ix := proto.Interaction{
		Kind:       proto.IxPermission,
		SessionID:  "c",
		ToolName:   "飞书",
		AlwaysKeys: []string{"lark:CLI /base/+record-list", "lark:CLI /im/+messages-send"},
		FamilyKeys: []string{"lark-cli:base"},
	}
	if err := PersistKeep(context.Background(), sess, fam, ix, true); err != nil {
		t.Fatal(err)
	}
	if len(sess.kept) != 1 || sess.kept[0] != "lark:CLI /base/+record-list" {
		t.Fatalf("session kept = %v, want only the non-send key", sess.kept)
	}
	if len(fam.kept) != 1 || fam.kept[0][0] != "lark-cli:base" {
		t.Fatalf("family kept = %v", fam.kept)
	}
}

func TestPersistKeepJoinsErrors(t *testing.T) {
	sess := &fakeSession{}
	fam := &fakeFamily{fail: true}
	ix := familyIx("lark-cli:base")
	if err := PersistKeep(context.Background(), sess, fam, ix, false); err == nil {
		t.Fatal("expected family persist error to be joined")
	}
}

func TestFamilyCardConstraints(t *testing.T) {
	if !FamilyCard(familyIx("lark-cli:base")) {
		t.Fatal("plain family card must match")
	}
	if FamilyCard(proto.Interaction{Kind: proto.IxPermission, SessionID: "c"}) {
		t.Fatal("no family keys is not a family card")
	}
	big := make([]string, MaxCardKeys+1)
	for i := range big {
		big[i] = "lark-cli:x"
	}
	if FamilyCard(familyIx(big...)) {
		t.Fatal("oversized family card must not match")
	}
	if !Rememberable(familyIx("lark-cli:base"), false) {
		t.Fatal("family card is rememberable")
	}
	if Rememberable(proto.Interaction{}, true) != true {
		t.Fatal("a root always card is rememberable")
	}
}
