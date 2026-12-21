package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestWebBundleProtectedCopyValidation(t *testing.T) {
	var uses webBundleUses
	lease := &WebBundleLease{ctx: t.Context()}
	for _, raw := range []string{`null`, `{}`, `{"value":""}`, `{"value":"x","clear_after_seconds":0}`,
		`{"value":"x","clear_after_seconds":4}`, `{"value":"x","clear_after_seconds":301}`, `{"value":"x","clear_after_seconds":null}`,
		`{"value":"` + strings.Repeat("é", 2049) + `"}`, `{"value":"code","label":"the code"}`, `{"value":"code","toast":"code"}`} {
		if uses.storeCopy(lease, []byte(raw)) != nil {
			t.Fatal("accepted invalid clipboard content")
		}
	}
	for _, raw := range []string{`{"value":"` + strings.Repeat("é", 2048) + `","clear_after_seconds":5}`, `{"value":"x","clear_after_seconds":300}`} {
		ref := uses.storeCopy(lease, []byte(raw))
		if ref == nil || ref.ClearAfterSeconds != 5 && ref.ClearAfterSeconds != 300 {
			t.Fatal("valid clipboard boundary refused")
		}
	}
	uses.cancel("")
	var manager Manager
	result, raw, err := manager.decodeUIActionResult(nil, extension.UIParams{}, json.RawMessage(`{"protected_copy":{"value":"test"}}`))
	if err == nil || raw != nil || result.ProtectedCopy != nil {
		t.Fatal("protected copy escaped through a declarative action")
	}
}

func TestWebBundleCopyBindingAndConcurrentConsumption(t *testing.T) {
	var uses webBundleUses
	lease := &WebBundleLease{ctx: t.Context()}
	ref := uses.storeCopy(lease, []byte(`{"value":"fixture"}`))
	for _, change := range []func(*extwire.WebBundleUse){
		func(use *extwire.WebBundleUse) { use.Identity.Owner = "other" },
		func(use *extwire.WebBundleUse) { use.Identity.Manager = "other" },
		func(use *extwire.WebBundleUse) { use.Identity.ExtensionID = "other" },
		func(use *extwire.WebBundleUse) { use.Identity.PageID = "other" },
		func(use *extwire.WebBundleUse) { use.Identity.InstallID = "other" },
		func(use *extwire.WebBundleUse) { use.GrantID = "other" },
		func(use *extwire.WebBundleUse) { use.Digest = "other" },
		func(use *extwire.WebBundleUse) { use.ActivationID = "other" },
		func(use *extwire.WebBundleUse) { use.PageRevision = "other" },
		func(use *extwire.WebBundleUse) { use.BackendArtifactDigest = "other" },
	} {
		other := *lease
		change(&other.use)
		if _, ok := uses.takeCopy(&other, ref.Ref); ok {
			t.Fatal("copy crossed an instance boundary")
		}
	}
	buffer := uses.copies[ref.Ref].value
	var group sync.WaitGroup
	var success atomic.Int32
	for range 32 {
		group.Go(func() {
			if result, ok := uses.takeCopy(lease, ref.Ref); ok && result.Text == "fixture" && result.Sensitive {
				success.Add(1)
			}
		})
	}
	group.Wait()
	if success.Load() != 1 || len(uses.copies) != 0 || !bytes.Equal(buffer, make([]byte, len(buffer))) {
		t.Fatal("expected one successful read and a wiped buffer")
	}
}

func TestWebBundleCopyExpiryAndRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager := Manager{extensions: &extensions{reg: &extension.Registry{}}}
		uses := &manager.webBundleUses
		lease := &WebBundleLease{ctx: t.Context()}
		lease.use.Identity.ExtensionID = "fixture"
		lease.use.GrantID = "first"
		raw := []byte(`{"value":"example"}`)
		ref := uses.storeCopy(lease, raw)
		buffer := uses.copies[ref.Ref].value
		for range webBundleCopyLimit - 1 {
			if uses.storeCopy(lease, raw) == nil {
				t.Fatal("premature capacity limit")
			}
		}
		if uses.storeCopy(lease, raw) != nil || time.Until(ref.ExpiresAt) != 30*time.Second {
			t.Fatal("capacity or expiry limit not enforced")
		}
		<-time.After(webBundleCopyTTL)
		synctest.Wait()
		if len(uses.copies) != 0 || !bytes.Equal(buffer, make([]byte, len(buffer))) {
			t.Fatal("expired copies were retained without a read")
		}
		first := uses.storeCopy(lease, raw)
		buffer = uses.copies[first.Ref].value
		lease.use.GrantID = "second"
		second := uses.storeCopy(lease, raw)
		uses.cancel("first")
		if len(uses.copies) != 1 || !bytes.Equal(buffer, make([]byte, len(buffer))) {
			t.Fatal("revocation did not erase only the affected grant")
		}
		buffer = uses.copies[second.Ref].value
		manager.webBundleInstallationChanged(t.Context(), "fixture", false)
		if len(uses.copies) != 0 || !bytes.Equal(buffer, make([]byte, len(buffer))) {
			t.Fatal("installation change left a readable copy")
		}
		lease.ctx, lease.cancel = context.WithCancel(t.Context())
		uses.active = map[*WebBundleLease]struct{}{lease: {}}
		uses.cancel(lease.use.GrantID)
		if uses.storeCopy(lease, raw) != nil {
			t.Fatal("late reply after revocation created a reference")
		}
	})
}
