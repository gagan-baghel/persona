package hub

import (
	"math"
	"slices"
	"strconv"
)

// A newer (epoch, rev) replaces every earlier record from the same hub.
type hubRecord struct {
	HubID                  string              `json:"hub_id"`
	Name                   string              `json:"name"`
	Version                string              `json:"version,omitempty"`
	Epoch                  int64               `json:"epoch"` // when the hub started (Unix ns): a restarted hub's records are newer
	Rev                    int64               `json:"rev"`
	TLSPort                int                 `json:"tls_port,omitempty"`
	FP                     string              `json:"fp,omitempty"`
	Endpoints              []string            `json:"endpoints,omitempty"` // its https candidates
	PlainEndpoints         []string            `json:"plain_endpoints,omitempty"`
	Neighbors              []recNeighbor       `json:"neighbors,omitempty"` // hubs it has a live link to
	Center                 string              `json:"center,omitempty"`
	Term                   int64               `json:"term,omitempty"`
	Machines               []recMachine        `json:"machines,omitempty"`
	AppOrigins             []string            `json:"app_origins,omitempty"`
	ShareOrigins           []string            `json:"share_origins,omitempty"`
	SharingOrigin          string              `json:"sharing_origin,omitempty"`
	SharingDedicated       bool                `json:"sharing_dedicated,omitempty"`
	ArtifactsOrigin        string              `json:"artifacts_origin,omitempty"`
	ArtifactsAliasOrigins  []string            `json:"artifacts_alias_origins,omitempty"`
	ArtifactsAllowIndexing bool                `json:"artifacts_allow_indexing,omitempty"`
	SignIn                 *meshSignInIdentity `json:"sign_in,omitempty"`
}

type recNeighbor struct {
	HubID string `json:"hub_id"`
	RTTMS int    `json:"rtt_ms,omitempty"` // the link's last ping round trip; 0 unknown
}

// recMachine advertises a route without disclosing its address or credentials.
type recMachine struct {
	ID    string        `json:"id"` // its id in that hub's hub.json
	Cfg   MachineConfig `json:"cfg"`
	Kind  string        `json:"kind"` // how that hub reaches it: local | ssh | tailcat | link | service
	Avail bool          `json:"avail,omitempty"`
	RTTMS int           `json:"rtt_ms,omitempty"`
}

func (r *hubRecord) newer(than *hubRecord) bool {
	return than == nil || r.Epoch > than.Epoch || r.Epoch == than.Epoch && r.Rev > than.Rev
}

func (r *hubRecord) lists(hubID string) (recNeighbor, bool) {
	for _, n := range r.Neighbors {
		if n.HubID == hubID {
			return n, true
		}
	}
	return recNeighbor{}, false
}

type meshView struct {
	self string
	hubs map[string]*viewHub
}

type viewHub struct {
	rec       *hubRecord
	reachable bool
	visit     int    // index in the route search queue
	hops      int    // mesh links from here (0: this hub)
	rtt       int    // ms over those links; -1 when a link's is unknown
	next      string // the direct peer the way there starts with ("" for this hub)
}

func (v *meshView) online(id string) *viewHub {
	if v != nil {
		if hub := v.hubs[id]; hub != nil && hub.reachable {
			return hub
		}
	}
	return nil
}

func (v *meshView) reachable(id string) bool { return v.online(id) != nil }

func (v *meshView) next(id string) string {
	if hub := v.online(id); hub != nil && id != v.self {
		return hub.next
	}
	return ""
}

func (v *meshView) rttTo(id string) int {
	if hub := v.online(id); hub != nil {
		return hub.rtt
	}
	return -1
}

// computeView works out from the records (self's own among them) how every hub can be reached.
func computeView(own *hubRecord, recs map[string]*hubRecord) *meshView {
	count := len(recs)
	if recs[own.HubID] == nil {
		count++
	}
	v := &meshView{self: own.HubID, hubs: make(map[string]*viewHub, count)}
	hubs := make([]viewHub, 1, count)
	hubs[0] = viewHub{rec: own, reachable: true}
	root := &hubs[0]
	v.hubs[v.self] = root
	for id, r := range recs {
		if id != v.self && r != nil {
			hubs = append(hubs, viewHub{rec: r, hops: -1, rtt: -1})
			v.hubs[id] = &hubs[len(hubs)-1]
		}
	}
	v.routes(root)
	return v
}

type meshPath struct {
	rtt  int
	next string
}

func (p meshPath) better(rtt int, next string) bool {
	return p.rtt < rtt || p.rtt == rtt && p.next < next
}

// Search in hop order, retaining the cheapest prefix for unknown tails and the best measured prefix for known tails.
func (v *meshView) routes(root *viewHub) {
	type visit struct {
		hub      *viewHub
		cheapest meshPath
	}
	var small [8]visit
	queue := small[:1]
	if len(v.hubs) > len(small) {
		queue = make([]visit, 1, len(v.hubs))
	}
	queue[0].hub = root
	// On high-degree hubs, scanning the reverse edge for each neighbor is quadratic.
	var indexed map[*viewHub]map[string]int
	lookup := func(hub *viewHub, id string) (int, bool) {
		if len(hub.rec.Neighbors) <= 8 {
			n, found := hub.rec.lists(id)
			return n.RTTMS, found
		}
		if indexed == nil {
			indexed = make(map[*viewHub]map[string]int)
		}
		edges := indexed[hub]
		if edges == nil {
			edges = make(map[string]int, len(hub.rec.Neighbors))
			for _, n := range slices.Backward(hub.rec.Neighbors) {
				edges[n.HubID] = n.RTTMS // the first advertisement wins
			}
			indexed[hub] = edges
		}
		rtt, found := edges[id]
		return rtt, found
	}
	for head := 0; head < len(queue); head++ {
		cur, prefix := queue[head].hub, queue[head].cheapest
		for _, edge := range cur.rec.Neighbors {
			to := v.hubs[edge.HubID]
			if to == nil || to.reachable && to.hops <= cur.hops {
				continue
			}
			reverse, ok := lookup(to, cur.rec.HubID)
			if !ok {
				continue
			}
			forward, _ := lookup(cur, edge.HubID)
			lo, hi := min(forward, reverse), max(forward, reverse)
			weight := max(hi, 0) // one measurement suffices
			if lo > 0 {
				weight = lo + (hi-lo)/2
			}
			extend := func(rtt int, next string) meshPath {
				if cur == root {
					next = edge.HubID
				}
				return meshPath{min(rtt, math.MaxInt-weight) + weight, next}
			}
			path := extend(prefix.rtt, prefix.next)
			if !to.reachable {
				to.reachable, to.hops, to.visit = true, cur.hops+1, len(queue)
				queue = append(queue, visit{to, path})
			} else if old := queue[to.visit].cheapest; path.better(old.rtt, old.next) {
				queue[to.visit].cheapest = path
			}
			if cur.rtt >= 0 && weight > 0 {
				known := extend(cur.rtt, cur.next)
				if to.rtt < 0 || known.better(to.rtt, to.next) {
					to.rtt, to.next = known.rtt, known.next
				}
			}
		}
		if cur.rtt < 0 {
			cur.next = prefix.next
		}
	}
}

func (v *meshView) onlineIDs(yield func(string) bool) {
	if v != nil {
		for id, hub := range v.hubs {
			if hub.reachable && !yield(id) {
				return
			}
		}
	}
}

func (v *meshView) reachableIDs() []string { return slices.Sorted(v.onlineIDs) }

func shortID(hubID string) string {
	return hubID[:min(len(hubID), 6)]
}

// peer_node.go also formats the wire hop budget with this helper.
func itoa(n int) string { return strconv.Itoa(n) }
