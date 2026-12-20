package federation

import (
	"slices"

	"github.com/nwverse/persona/server/internal/db"
)

// reconcilePeerRecord mirrors root meshState.reconcilePeerRecord under the
// caller-held Mesh.Mu. It updates the coalesced seen-pending metadata.
func (ms *Mesh) reconcilePeerRecord(p db.Peer) {
	if r := (*ms.Records)[p.HubID]; r != nil {
		eps := rankEndpoints(slices.Concat(r.Endpoints, r.PlainEndpoints))
		if p.Name != r.Name || !slices.Equal(p.Endpoints, eps) {
			ms.queuePeerSeen(p, r.Name, eps)
		}
	}
}

// queuePeerSeen coalesces peer metadata writes (caller holds Mu).
func (ms *Mesh) queuePeerSeen(p db.Peer, name string, endpoints []string) {
	p.Name, p.Endpoints = name, endpoints
	meshPut(&(*ms.SeenPending), p.HubID, p)
	meshWake((*ms.SeenWake))
}

// forgetRecord removes a topology record (caller holds Mu).
func (ms *Mesh) forgetRecord(id string) {
	delete((*ms.Records), id)
	delete((*ms.SeenAt), id)
	(*ms.Dirty) = true
}

// linkList returns the sorted live links (caller holds Mu).
func (ms *Mesh) linkList() []*Link {
	out := make([]*Link, 0, len((*ms.Links)))
	for _, l := range *ms.Links {
		out = append(out, l)
	}
	return out
}

// ConfirmedPairing is the exported generation check for root tests.
func (ms *Mesh) ConfirmedPairing(id, credential string) bool {
	return ms.confirmedPairing(id, credential)
}
