package tododir

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }

func TestCreateOwnerProvenance(t *testing.T) {
	// Authenticated owner creates normal to-do -> hub-verified owner_requested=true, override=false.
	if req, ov, err := CreateOwnerProvenance(true, nil, nil, ""); err != nil || !req || ov {
		t.Fatalf("owner normal = (%v, %v, %v), want (true, false, nil)", req, ov, err)
	}
	// Authenticated owner explicitly creates low-priority to-do -> owner_requested=true, override=true.
	if req, ov, err := CreateOwnerProvenance(true, nil, nil, "low"); err != nil || !req || !ov {
		t.Fatalf("owner low = (%v, %v, %v), want (true, true, nil)", req, ov, err)
	}
	// Non-owner / extension normal create -> owner_requested=false.
	if req, ov, err := CreateOwnerProvenance(false, nil, nil, "high"); err != nil || req || ov {
		t.Fatalf("ext normal = (%v, %v, %v), want (false, false, nil)", req, ov, err)
	}
	// Non-owner attempting to spoof owner_requested=true -> forbidden.
	if _, _, err := CreateOwnerProvenance(false, boolPtr(true), nil, ""); !errors.Is(err, ErrOwnerProvenanceForbidden) {
		t.Fatalf("ext spoof owner_requested err = %v, want ErrOwnerProvenanceForbidden", err)
	}
	// Non-owner attempting to set owner_priority_override -> forbidden.
	if _, _, err := CreateOwnerProvenance(false, nil, boolPtr(false), ""); !errors.Is(err, ErrOwnerProvenanceForbidden) {
		t.Fatalf("ext spoof override err = %v, want ErrOwnerProvenanceForbidden", err)
	}
}

func TestEditOwnerOverride(t *testing.T) {
	// Owner lowering an owner-requested item to normal or low sets override=true.
	for _, prio := range []string{"", "normal", "low"} {
		ov, err := EditOwnerOverride(true, true, nil, nil, strPtr(prio))
		if err != nil || ov == nil || !*ov {
			t.Fatalf("owner demote to %q = (%v, %v), want (&true, nil)", prio, ov, err)
		}
	}
	// Owner raising priority to high does not silently clear an existing override.
	if ov, err := EditOwnerOverride(true, true, nil, nil, strPtr("high")); err != nil || ov != nil {
		t.Fatalf("owner raise to high = (%v, %v), want (nil, nil)", ov, err)
	}
	// Attempting to forge owner_requested=true on a non-owner item fails even for owner PATCH.
	if _, err := EditOwnerOverride(true, false, boolPtr(true), nil, nil); !errors.Is(err, ErrOwnerProvenanceImmutable) {
		t.Fatalf("forge owner_requested err = %v, want ErrOwnerProvenanceImmutable", err)
	}
	// Non-owner cannot touch owner_requested or owner_priority_override.
	if _, err := EditOwnerOverride(false, false, boolPtr(true), nil, nil); !errors.Is(err, ErrOwnerProvenanceForbidden) {
		t.Fatalf("ext forge owner_requested err = %v, want ErrOwnerProvenanceForbidden", err)
	}
	if _, err := EditOwnerOverride(false, true, nil, boolPtr(false), nil); !errors.Is(err, ErrOwnerProvenanceForbidden) {
		t.Fatalf("ext touch override err = %v, want ErrOwnerProvenanceForbidden", err)
	}
}

func TestCompareByDueWithOwnerPriority(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	dueSoon := t0.Add(2 * time.Hour)
	type row struct {
		id       string
		hasDue   bool
		due      time.Time
		ownerReq bool
		override bool
		priority string
		created  time.Time
	}
	rows := []row{
		{id: "auto-high", priority: "high", created: t0.Add(3 * time.Minute)},
		{id: "owner-demoted", ownerReq: true, override: true, priority: "", created: t0.Add(2 * time.Minute)},
		{id: "owner-normal", ownerReq: true, override: false, priority: "", created: t0.Add(time.Minute)},
		{id: "due-auto-low", hasDue: true, due: dueSoon, priority: "low", created: t0},
	}

	sortIDs := func(boost bool) []string {
		cp := slices.Clone(rows)
		slices.SortStableFunc(cp, func(a, b row) int {
			return CompareByDueWithOwnerPriority(boost, false, false, a.due, b.due, a.hasDue, b.hasDue,
				a.ownerReq, a.override, a.priority, b.ownerReq, b.override, b.priority, a.created, b.created)
		})
		out := make([]string, len(cp))
		for i, r := range cp {
			out[i] = r.id
		}
		return out
	}

	// Off: due first, then high, then newest normal.
	if got, want := sortIDs(false), []string{"due-auto-low", "auto-high", "owner-demoted", "owner-normal"}; !slices.Equal(got, want) {
		t.Fatalf("boost=false order = %v, want %v", got, want)
	}
	// On: due constraint still leads, then boosted owner-requested leads ahead of auto-high, demoted stays normal.
	if got, want := sortIDs(true), []string{"due-auto-low", "owner-normal", "auto-high", "owner-demoted"}; !slices.Equal(got, want) {
		t.Fatalf("boost=true order = %v, want %v", got, want)
	}
}
