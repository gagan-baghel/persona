package nodegraph

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/nodegraphwire"
)

func cloneNode(n nodegraphwire.Node) nodegraphwire.Node {
	cp := n
	if n.Labels != nil {
		cp.Labels = maps.Clone(n.Labels)
	}
	if n.Meta != nil {
		cp.Meta = append(nodegraphwire.OpaqueJSON(nil), n.Meta...)
	}
	return cp
}

func cloneConn(c nodegraphwire.Connection) nodegraphwire.Connection {
	cp := c
	if c.Perms != nil {
		cp.Perms = slices.Clone(c.Perms)
	}
	if c.Meta != nil {
		cp.Meta = append(nodegraphwire.OpaqueJSON(nil), c.Meta...)
	}
	return cp
}

func cloneAuthority(a Authority) Authority {
	cp := a
	if a.Chain != nil {
		cp.Chain = slices.Clone(a.Chain)
	}
	if a.Perms != nil {
		cp.Perms = slices.Clone(a.Perms)
	}
	return cp
}

// Verify checks that auth's ordered delegation chain is live, matches each hop's
// expected Epoch, never escalates permissions, and authorizes auth.Action.
func (g *MemGraph) Verify(ctx context.Context, auth Authority) (Decision, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	return verifyGrantChain(auth, g.st.conns, g.graphNow())
}

func verifyGrantChain(auth Authority, edges map[ConnectionID]Connection, now time.Time) (Decision, error) {
	if !auth.ExpiresAt.IsZero() && !now.Before(auth.ExpiresAt) {
		return Decision{Code: "expired", Reason: "grant expired"}, ErrExpired
	}
	if auth.Principal.IsZero() || auth.Target.IsZero() || len(auth.Chain) == 0 {
		return Decision{Code: "invalid_chain"}, nil
	}
	current := auth.Principal
	var bound []Perm
	for i, hop := range auth.Chain {
		edge, ok := edges[hop.Edge]
		if !ok {
			return Decision{Code: "revoked", Reason: "grant edge was removed"}, ErrNotFound
		}
		if edge.Src != current {
			return Decision{Code: "invalid_chain"}, nil
		}
		if Epoch(edge.Epoch) != hop.Epoch {
			return Decision{Code: "fenced", Reason: "grant epoch changed"}, ErrFenced
		}
		if !connAlive(edge, now) {
			return Decision{Code: "expired", Reason: "grant expired"}, ErrExpired
		}
		if i > 0 && !permissionsContain(bound, edge.Perms) {
			return Decision{Code: "permission_escalation"}, nil
		}
		current, bound = edge.Dst, edge.Perms
	}
	if current != auth.Target {
		return Decision{Code: "invalid_chain"}, nil
	}
	if !permissionsContain(bound, auth.Perms) {
		return Decision{Code: "permission_escalation"}, nil
	}
	required := permissionForAction(auth.Action)
	if required == "" || !slices.Contains(auth.Perms, required) {
		return Decision{Code: "permission_denied"}, nil
	}
	cp := auth
	cp.Chain = slices.Clone(auth.Chain)
	cp.Perms = slices.Clone(auth.Perms)
	return Decision{Allowed: true, Authority: &cp}, nil
}

func permissionsContain(superset, subset []Perm) bool {
	for _, p := range subset {
		if !slices.Contains(superset, p) {
			return false
		}
	}
	return true
}

func permissionForAction(a Action) Perm {
	switch a {
	case nodegraphwire.ActionRead:
		return nodegraphwire.PermRead
	case nodegraphwire.ActionMessage, nodegraphwire.ActionReport:
		return nodegraphwire.PermMessage
	case nodegraphwire.ActionWorkspaceWrite:
		return nodegraphwire.PermWrite
	case nodegraphwire.ActionOutboundWrite:
		return nodegraphwire.PermOutbound
	case nodegraphwire.ActionSpawn, nodegraphwire.ActionManage:
		return nodegraphwire.PermManage
	default:
		return ""
	}
}
