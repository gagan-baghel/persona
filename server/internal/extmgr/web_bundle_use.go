package extmgr

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

type webBundleUses struct {
	mu     sync.Mutex
	active map[*WebBundleLease]struct{}
	copies map[string]webBundleCopy
}

// WebBundleLease is the lifetime of a custom page instance and its pending
// confirmations. A runtime must bind its work to Context and check the lease
// when dispatching a privileged action or consuming a confirmation.
type WebBundleLease struct {
	manager *Manager
	use     extwire.WebBundleUse
	ctx     context.Context
	cancel  context.CancelFunc
}

func (h *Manager) OpenWebBundleUse(ctx context.Context, use extwire.WebBundleUse) (*WebBundleLease, error) {
	l, _, err := h.openWebBundleUse(ctx, use)
	if err != nil {
		return nil, err
	}
	if err := l.Check(); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (h *Manager) openWebBundleUse(ctx context.Context, use extwire.WebBundleUse) (*WebBundleLease, *extension.Extension, error) {
	if h.opts.Hub == nil || h.extensions == nil || use.Identity.Manager != h.webBundleManagerID() {
		return nil, nil, errBusOffline
	}
	ctx, cancel := context.WithCancel(ctx)
	l := &WebBundleLease{manager: h, use: use, ctx: ctx, cancel: cancel}
	s := &h.webBundleUses
	s.mu.Lock()
	if s.active == nil {
		s.active = make(map[*WebBundleLease]struct{})
	}
	s.active[l] = struct{}{}
	s.mu.Unlock()
	if h.opts.Connection != nil {
		if peer, ok := h.opts.Connection().(*rpc.Peer); ok {
			go l.watchConnection(peer.Done())
		}
	}
	// Register first so a concurrent revocation cancels this use or is seen
	// by the authoritative check before anything starts.
	var current *extension.Extension
	err := h.extensions.reg.WithWebBundleExtension(string(use.Identity.ExtensionID), func(ext *extension.Extension) error {
		if ext == nil {
			return webBundleStale()
		}
		l.use.SourceRevision = ext.Record.WebBundleLineage.Pages[string(use.Identity.PageID)].Revision
		current = ext
		return l.matches(ext)
	})
	if err != nil {
		l.Close()
		return nil, nil, err
	}
	return l, current, nil
}

func (l *WebBundleLease) watchConnection(disconnected <-chan struct{}) {
	select {
	case <-disconnected:
	case <-l.ctx.Done():
	}
	l.Close()
}

func (l *WebBundleLease) Context() context.Context { return l.ctx }

func (l *WebBundleLease) Check() error {
	return l.manager.extensions.reg.WithWebBundleExtension(string(l.use.Identity.ExtensionID), l.check)
}

func (l *WebBundleLease) check(ext *extension.Extension) error {
	if err := l.matches(ext); err != nil {
		return err
	}
	if !l.manager.verifiedProvenance(l.ctx, ext.Record).Valid() {
		return webBundleStale()
	}
	if _, err := buswire.Call(l.ctx, l.manager.opts.Hub, extwire.WebBundleUseMethod, l.use); err != nil {
		return err
	}
	return l.ctx.Err()
}

func (l *WebBundleLease) matches(ext *extension.Extension) error {
	if l.ctx.Err() != nil || !ext.MatchesWebBundle(l.use.Identity, l.use.Digest, l.use.SourceRevision) {
		return webBundleStale()
	}
	return nil
}

func (h *Manager) webBundleInstallationChanged(ctx context.Context, id string, prune bool) {
	s := &h.webBundleUses
	s.mu.Lock()
	active := len(s.active) != 0 || len(s.copies) != 0
	s.mu.Unlock()
	if !active && !prune {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := h.extensions.reg.WithWebBundleExtension(id, func(ext *extension.Extension) error {
		s.mu.Lock()
		for ref, entry := range s.copies {
			if string(entry.use.Identity.ExtensionID) == id {
				s.dropCopyLocked(ref)
			}
		}
		for l := range s.active {
			u := l.use
			if string(u.Identity.ExtensionID) == id && !ext.MatchesWebBundle(u.Identity, u.Digest, u.SourceRevision) {
				l.cancel()
				delete(s.active, l)
			}
		}
		s.mu.Unlock()
		if !prune || h.opts.Hub == nil {
			return nil
		}
		_, err := buswire.Call(ctx, h.opts.Hub, extwire.WebBundlePruneMethod, ext.WebBundleInstallation(id))
		return err
	})
	if err != nil {
		h.logf("plugin %s: retire replaced custom Web pages: %v", id, err)
	}
}

func (l *WebBundleLease) Close() {
	l.cancel()
	s := &l.manager.webBundleUses
	s.mu.Lock()
	delete(s.active, l)
	s.mu.Unlock()
}

func (s *webBundleUses) cancel(grant extwire.WebBundleGrantID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ref, entry := range s.copies {
		if grant == "" || entry.use.GrantID == grant {
			s.dropCopyLocked(ref)
		}
	}
	for l := range s.active {
		if grant == "" || grant == l.use.GrantID {
			l.cancel()
			delete(s.active, l)
		}
	}
}
