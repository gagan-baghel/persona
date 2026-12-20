package publicshare

import (
	"context"
)

// The store capability interfaces the moved handlers type-assert against use the
// same narrow ports Host exposes. Aliases keep the historical names so the
// moved call sites read exactly as they did in the root package.
type (
	shareRoutingStore         = ShareRoutingStore
	managerOwnerStore         = ManagerOwnerStore
	managerOwnerAutoBindStore = ManagerOwnerAutoBindStore
)

// managerShareHandleStore is the EnsureManagerShareHandle capability. It is a
// separate optional port the anonymous public-read handle lookup asserts
// against through the raw store.
type managerShareHandleStore interface {
	EnsureManagerShareHandle(context.Context, string) ([]byte, error)
}

func (h *Sharing) shareRoutingStore() ShareRoutingStore { return h.host.ShareRouting() }

func (h *Sharing) managerShareHandleStore() managerShareHandleStore {
	if st := h.host.Store(); st != nil {
		if s, ok := st.(managerShareHandleStore); ok {
			return s
		}
	}
	return nil
}

func (h *Sharing) managerOwnerStore() ManagerOwnerStore { return h.host.ManagerOwner() }

func (h *Sharing) retireShareMachine(ctx context.Context, id string) error {
	if s := h.host.ShareRouting(); s != nil {
		return s.RetireShareMachine(ctx, h.host.HubID(), id)
	}
	return nil
}
