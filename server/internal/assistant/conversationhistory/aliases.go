package conversationhistory

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
)

type Computers interface {
	Canonical(string) string
}

// Physical equivalence comes from authenticated devices, never node-supplied identities or the public transport projection.
func SamePhysicalMachine(d Computers, a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if d != nil {
		return d.Canonical(a) == d.Canonical(b)
	}
	return a == b
}

func PhysicalAliases(d Computers, machine string) []string {
	out := []string{machine}
	if d != nil {
		out = append(out, d.Canonical(machine))
		if aliases, ok := d.(interface{ PhysicalAliases(string) []string }); ok {
			out = append(out, aliases.PhysicalAliases(machine)...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Resolve every physical alias, including when the first key matches.
// A merge that exposes two distinct logical roots must fail closed.
func resolvePhysical(aliases []string, session string, lookup LogicalLookup) (*db.LogicalConversation, error) {
	var found *db.LogicalConversation
	for _, alias := range aliases {
		c, err := lookup(alias, session)
		if err != nil {
			return nil, err
		}
		if c == nil {
			continue
		}
		if found != nil && (found.MachineID != c.MachineID || found.SessionID != c.SessionID) {
			return nil, db.ErrConversationEpoch
		}
		found = c
	}
	return found, nil
}

// PhysicalConversation reads the durable store, where deleted rows still
// exist and must reject a lookup through any of the computer's aliases.
func PhysicalConversation(ctx context.Context, lookup func(context.Context, string, string) (*db.LogicalConversation, error), aliases []string, session string) (*db.LogicalConversation, error) {
	return resolvePhysical(aliases, session, func(alias, id string) (*db.LogicalConversation, error) {
		c, err := lookup(ctx, alias, id)
		if err == nil && c != nil && c.Deleted {
			return nil, db.ErrConversationDeleted
		}
		return c, err
	})
}

// IndexLookup resolves physical sessions against an already loaded index.
// All readers use the same conflict rule, including live usage attribution.
func IndexLookup(index map[[2]string]*db.LogicalConversation, aliases func(string) []string) LogicalLookup {
	return func(machine, session string) (*db.LogicalConversation, error) {
		return resolvePhysical(aliases(machine), session, func(alias, id string) (*db.LogicalConversation, error) {
			return index[[2]string{alias, id}], nil
		})
	}
}
