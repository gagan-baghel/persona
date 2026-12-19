package conversationhistory

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memoryapp"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func sessionIDs(ids ...string) []wireids.SessionID {
	out := make([]wireids.SessionID, len(ids))
	for i, id := range ids {
		out[i] = wireids.SessionID(id)
	}
	return out
}

func sessionPlaceOptions(index *logicalIndexFixture, machines []string, facts func(context.Context, []string) (map[string]string, map[string]string)) Options {
	o := NewOptions(false, machines, func(m string) string { return m }, nil, nil).
		Logical(index.lookup, func(a, b string) bool { return a == b }).
		Places(facts).
		Read(time.Time{}, time.Time{}, 0, 0, "conv-main")
	return o
}

// TestSessionPlacesBatchGeometry covers every coordinate kind, logical-root replacement, unknown ids, ordering and
// duplicate/empty filtering. Facts are read once for the distinct roots, never for a private physical segment.
func TestSessionPlacesBatchGeometry(t *testing.T) {
	root := logicalFixtureConversation("machine-a", "root-a", time.Time{}, false)
	index := &logicalIndexFixture{convs: map[[2]string]*db.LogicalConversation{
		{"machine-a", "root-a"}: root,
		{"machine-a", "seg-b"}:  root,
	}}
	var asked [][]string
	facts := func(_ context.Context, ids []string) (map[string]string, map[string]string) {
		asked = append(asked, append([]string(nil), ids...))
		return map[string]string{
			"conv-main":   "stale-main-space",
			"conv-space":  "qa-space",
			"conv-leader": "must-stay-empty",
			"conv-plain":  "",
			"root-a":      "qa-space",
		}, map[string]string{"conv-leader": "proj-alpha"}
	}
	o := sessionPlaceOptions(index, []string{"machine-a"}, facts)
	ids := sessionIDs("", "conv-main", "conv-space", "conv-leader", "conv-plain", "seg-b", "missing", "conv-main")
	res, err := o.SessionPlaces(t.Context(), ids)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{"conv-main", "conv-space", "conv-leader", "conv-plain", "seg-b", "missing"}
	if len(res.Items) != len(wantOrder) {
		t.Fatalf("items = %d, want %d: %+v", len(res.Items), len(wantOrder), res.Items)
	}
	for i, id := range wantOrder {
		if string(res.Items[i].ID) != id {
			t.Errorf("item %d id = %q, want %q", i, res.Items[i].ID, id)
		}
	}
	byID := map[string]int{}
	for i, item := range res.Items {
		byID[string(item.ID)] = i
	}
	cases := map[string]struct {
		logical, space, project string
		found, main             bool
	}{
		"conv-main":   {"conv-main", "", "", true, true},
		"conv-space":  {"conv-space", "qa-space", "", true, false},
		"conv-leader": {"conv-leader", "", "proj-alpha", true, false},
		"conv-plain":  {"conv-plain", "", "", true, false},
		"seg-b":       {"root-a", "qa-space", "", true, false},
		"missing":     {"missing", "", "", false, false},
	}
	for id, want := range cases {
		got := res.Items[byID[id]]
		if got.LogicalID.String() != want.logical || got.Found != want.found || got.Main != want.main ||
			got.Space != want.space || got.Project != want.project {
			t.Errorf("%s = %+v, want logical=%q found=%v main=%v space=%q project=%q",
				id, got, want.logical, want.found, want.main, want.space, want.project)
		}
	}
	wantAsked := []string{"conv-main", "conv-space", "conv-leader", "conv-plain", "root-a", "missing"}
	if len(asked) != 1 || !reflect.DeepEqual(asked[0], wantAsked) {
		t.Fatalf("place facts asked = %v, want one batch %v", asked, wantAsked)
	}

	empty, err := o.SessionPlaces(t.Context(), sessionIDs("", "  "))
	if err != nil || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("empty batch = %+v, %v; want a non-nil empty items list", empty, err)
	}
	var rpcErr *rpc.Error
	if _, err := o.SessionPlaces(t.Context(), nil); !errors.As(err, &rpcErr) || rpcErr.Code != bus.CodeInvalidParams {
		t.Fatalf("missing ids error = %v, want invalid_params", err)
	}
	tooMany := make([]wireids.SessionID, assistantwire.AssistantSessionPlacesMost+1)
	for i := range tooMany {
		tooMany[i] = wireids.SessionID(fmt.Sprintf("id-%d", i))
	}
	if _, err := o.SessionPlaces(t.Context(), tooMany); !errors.As(err, &rpcErr) || rpcErr.Code != bus.CodeInvalidParams {
		t.Fatalf("%d ids error = %v, want invalid_params", len(tooMany), err)
	}
	atMost := tooMany[:assistantwire.AssistantSessionPlacesMost]
	if res, err := o.SessionPlaces(t.Context(), atMost); err != nil || len(res.Items) != len(atMost) {
		t.Fatalf("at-most batch: %d items, %v", len(res.Items), err)
	}
}

// Deleted and ambiguous ids are isolated as found=false; a real index outage must not become negative cache data.
func TestSessionPlacesResolutionFailures(t *testing.T) {
	deleted := logicalFixtureConversation("machine-a", "deleted-root", time.Time{}, true)
	good := logicalFixtureConversation("machine-a", "good-root", time.Time{}, false)
	other := logicalFixtureConversation("machine-b", "other-root", time.Time{}, false)
	index := &logicalIndexFixture{convs: map[[2]string]*db.LogicalConversation{
		{"machine-a", "deleted-seg"}: deleted,
		{"machine-a", "good-seg"}:    good,
		{"machine-a", "ambiguous"}:   good,
		{"machine-b", "ambiguous"}:   other,
	}}
	o := sessionPlaceOptions(index, []string{"machine-a", "machine-b"}, nil)
	res, err := o.SessionPlaces(t.Context(), sessionIDs("deleted-seg", "ambiguous", "good-seg"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Items[0].Found || res.Items[1].Found {
		t.Fatalf("deleted/ambiguous ids must be unfound: %+v", res.Items)
	}
	if !res.Items[2].Found || res.Items[2].LogicalID.String() != "good-root" {
		t.Fatalf("good id = %+v", res.Items[2])
	}

	index.err = errors.New("index unavailable")
	if _, err := o.SessionPlaces(t.Context(), sessionIDs("good-seg")); err == nil || errors.Is(err, ErrLogicalUnavailable) {
		t.Fatalf("index error = %v, want the original outage", err)
	}
}

func requireUnknownSessionPlace(t *testing.T, got assistantwire.AssistantSessionPlace, raw string) {
	t.Helper()
	want := assistantwire.AssistantSessionPlace{ID: wireids.SessionID(raw), LogicalID: wireids.SessionID(raw)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hidden/unknown item = %+v, want exactly %+v", got, want)
	}
}

// The extension-trust wall covers health spaces, logical segments, leaders and the main conversation. A denied
// item is indistinguishable from an unknown id and its logical root is not disclosed.
func TestSessionPlacesHiddenConversationIsUnknown(t *testing.T) {
	rootHidden := logicalFixtureConversation("machine-a", "root-hidden", time.Time{}, false)
	index := &logicalIndexFixture{convs: map[[2]string]*db.LogicalConversation{
		{"machine-a", "root-hidden"}: rootHidden,
		{"machine-a", "seg-hidden"}:  rootHidden,
	}}
	spaces := map[string]string{
		"health-conv":   "health",
		"leader-hidden": "",
		"main-hidden":   "",
		"visible-conv":  "qa-space",
	}
	leaders := map[string]string{"leader-hidden": "proj-secret"}
	probes := map[string]proto.Session{}
	o := sessionPlaceOptions(index, []string{"machine-a"}, func(_ context.Context, _ []string) (map[string]string, map[string]string) {
		return spaces, leaders
	}).Ledgers(nil, func(_ context.Context, c proto.Session) bool {
		probes[c.SessionID] = c
		return c.Space == "health" || c.SessionID == "root-hidden" || c.SessionID == "leader-hidden" || c.SessionID == "main-hidden"
	}, nil, nil)
	o.main = "main-hidden"
	res, err := o.SessionPlaces(t.Context(), sessionIDs("health-conv", "seg-hidden", "leader-hidden", "main-hidden", "visible-conv"))
	if err != nil {
		t.Fatal(err)
	}
	for i, raw := range []string{"health-conv", "seg-hidden", "leader-hidden", "main-hidden"} {
		requireUnknownSessionPlace(t, res.Items[i], raw)
	}
	if got := res.Items[4]; !got.Found || got.Space != "qa-space" || got.LogicalID.String() != "visible-conv" {
		t.Fatalf("visible conversation = %+v", got)
	}
	if p := probes["root-hidden"]; p.MachineID != "machine-a" || !p.Assistant || !p.LogicalPlaceholder || p.Space != "" {
		t.Errorf("unlocated logical probe = %+v, want machine/assistant and LogicalPlaceholder with empty space", p)
	}
	if p := probes["health-conv"]; p.LogicalPlaceholder || p.Space != "health" {
		t.Errorf("known health-space probe = %+v, want its known space without placeholder", p)
	}
	if p := probes["leader-hidden"]; p.LogicalPlaceholder || p.Space != "" {
		t.Errorf("leader probe = %+v, want no placeholder and empty space", p)
	}
	if p := probes["main-hidden"]; p.LogicalPlaceholder || p.Space != "" {
		t.Errorf("main probe = %+v, want no placeholder and empty space", p)
	}
}

// Deletion and guest checks look at both the raw segment and the public root, and include the logical row's machine
// even when it is not one of the scanned machine candidates.
func TestSessionPlacesDeletedAndGuestSegmentsAreUnknown(t *testing.T) {
	rootDeleted := logicalFixtureConversation("machine-b", "root-del", time.Time{}, false)
	rootGuest := logicalFixtureConversation("machine-a", "root-guest", time.Time{}, false)
	rootGood := logicalFixtureConversation("machine-a", "root-good", time.Time{}, false)
	index := &logicalIndexFixture{convs: map[[2]string]*db.LogicalConversation{
		{"machine-a", "seg-del"}:   rootDeleted,
		{"machine-a", "seg-guest"}: rootGuest,
		{"machine-a", "seg-good"}:  rootGood,
	}}
	sawDeletedRootOnRowMachine := false
	o := sessionPlaceOptions(index, []string{"machine-a"}, nil).Ledgers(
		func(_ context.Context, _ string, id string) bool { return id == "seg-guest" },
		nil, nil,
		func(_ context.Context, machine, id string) bool {
			if machine == "machine-b" && id == "root-del" {
				sawDeletedRootOnRowMachine = true
				return true
			}
			return false
		},
	)
	res, err := o.SessionPlaces(t.Context(), sessionIDs("seg-del", "seg-guest", "seg-good"))
	if err != nil {
		t.Fatal(err)
	}
	requireUnknownSessionPlace(t, res.Items[0], "seg-del")
	requireUnknownSessionPlace(t, res.Items[1], "seg-guest")
	if !sawDeletedRootOnRowMachine {
		t.Error("deletion check did not include the logical row's own machine")
	}
	if got := res.Items[2]; !got.Found || got.LogicalID.String() != "root-good" {
		t.Fatalf("visible good segment = %+v", got)
	}
}

// A segment switch changes the physical id but not the public root. Assembly must match the root id that
// assistant.conversations published, and the deepest-cover reinclusion rules still apply on those coordinates.
func TestLogicalRootDrivesMemoryApplicabilityAfterSegmentSwitch(t *testing.T) {
	root := logicalFixtureConversation("machine-a", "root-a", time.Time{}, false)
	index := &logicalIndexFixture{convs: map[[2]string]*db.LogicalConversation{
		{"machine-a", "root-a"}: root,
		{"machine-a", "seg-b"}:  root,
	}}
	o := sessionPlaceOptions(index, []string{"machine-a"}, nil)
	resolved, err := o.SessionPlaces(t.Context(), sessionIDs("seg-b"))
	if err != nil || len(resolved.Items) != 1 || !resolved.Items[0].Found || resolved.Items[0].LogicalID.String() != "root-a" {
		t.Fatalf("resolve seg-b = %+v, %v", resolved.Items, err)
	}
	rootID := resolved.Items[0].LogicalID.String()
	place := func(task string) [4]string {
		return memoryapp.CurrentPlace(memoryapp.SystemPersona, "qa-space", "", task)
	}
	taskA := proto.AssistantEntryPlace{Kind: proto.AssistantEntryPlaceTask, ID: "root-a"}
	spaceQ := proto.AssistantEntryPlace{Kind: proto.AssistantEntryPlaceSpace, ID: "qa-space"}

	excludedTask := &proto.AssistantEntryWhere{Mode: proto.AssistantEntryApplicabilityUnstated, Excluded: []proto.AssistantEntryPlace{taskA}}
	if !memoryapp.Allows(excludedTask, nil, nil, place("seg-b"), false, "worker", time.Time{}, nil) {
		t.Fatal("test premise: the unnormalized physical id misses the root-A exclusion")
	}
	if memoryapp.Allows(excludedTask, nil, nil, place(rootID), false, "worker", time.Time{}, nil) {
		t.Fatal("normalized root-A place must match the exclusion after the segment switch")
	}
	if !memoryapp.Allows(excludedTask, nil, nil, place("other-session"), false, "worker", time.Time{}, nil) {
		t.Fatal("an unrelated session must not inherit root A's exclusion")
	}

	spaceExcludedTaskReincluded := &proto.AssistantEntryWhere{
		Mode:       proto.AssistantEntryApplicabilityUnstated,
		Excluded:   []proto.AssistantEntryPlace{spaceQ},
		Reincluded: []proto.AssistantEntryPlace{taskA},
	}
	if !memoryapp.Allows(spaceExcludedTaskReincluded, nil, nil, place(rootID), false, "worker", time.Time{}, nil) {
		t.Fatal("a strictly deeper task reinclusion must lift the space exclusion")
	}
	equalDepth := &proto.AssistantEntryWhere{
		Mode:       proto.AssistantEntryApplicabilityUnstated,
		Excluded:   []proto.AssistantEntryPlace{taskA},
		Reincluded: []proto.AssistantEntryPlace{taskA},
	}
	if memoryapp.Allows(equalDepth, nil, nil, place(rootID), false, "worker", time.Time{}, nil) {
		t.Fatal("equal-depth exclusion must win over reinclusion")
	}
}
