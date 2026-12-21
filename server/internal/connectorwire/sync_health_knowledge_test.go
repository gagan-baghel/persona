package connectorwire

import (
	"math"
	"testing"
)

func TestKnowledgeWatermarkValidation(t *testing.T) {
	for _, state := range []SyncState{SyncHealthy, SyncDisabled, SyncDegraded, SyncPartial, SyncReconnect} {
		h := SyncHealth{State: state, Channel: "docs", Pending: new(0), Coverage14d: new(0.0)}
		if v, ok := h.ForKnowledge(); !ok || v.Pending == nil || v.Coverage14d == nil {
			t.Fatal(v)
		}
	}
	for _, h := range []SyncHealth{{State: "untrusted"}, {State: SyncDegraded, Channel: "private details"}} {
		if _, ok := h.ForKnowledge(); ok {
			t.Fatal(h)
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1.5, -1} {
		h := SyncHealth{State: SyncDegraded, Pending: new(-1), Coverage14d: &v}
		if got, ok := h.ForKnowledge(); !ok || got.Coverage14d != nil || got.Pending != nil {
			t.Fatal(got)
		}
	}
}
