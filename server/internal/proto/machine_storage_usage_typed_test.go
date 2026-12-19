package proto

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/wireids"
)

// The storage wire fields keep their named types. A silent return to a bare string (or a move to another ID type)
// breaks the build instead of slipping back through review.
var (
	_ wireids.MachineID = StorageUsageReport{}.MachineID
	_ wireids.MachineID = StorageTrashResult{}.MachineID
	_ wireids.MachineID = StorageUntrashResult{}.MachineID
	_ wireids.MachineID = StoragePurgeResult{}.MachineID

	_ StorageTrashID   = StorageTrashItem{}.TrashID
	_ StorageTrashID   = StoragePurgeItem{}.TrashID
	_ []StorageTrashID = StorageUntrashParams{}.TrashIDs
	_ []StorageTrashID = StoragePurgeParams{}.TrashIDs
	_ StorageBundleID  = StorageUsageApp{}.BundleID
	_ StorageNodeID    = StorageUsageNode{}.ID
	_ StorageCacheID   = StorageUsageNode{}.CacheID

	_ StorageUsageKind   = StorageUsageNode{}.Kind
	_ StorageUsageKind   = StorageCheckItem{}.Kind
	_ StorageUsageState  = StorageUsageReport{}.State
	_ StorageTrashStatus = StorageTrashItem{}.Status
	_ StoragePurgeStatus = StoragePurgeItem{}.Status

	// The error strings stay bare on purpose: they are node-side prose, not a closed code set.
	_ string = StorageTrashItem{}.Error
	_ string = StoragePurgeItem{}.Error
)

func TestStorageEnumsClosedSetAndCounterexamples(t *testing.T) {
	kindCases := []StorageUsageKind{
		UsageKindRoot, UsageKindGroup, UsageKindDir, UsageKindFile, UsageKindApp,
		UsageKindMount, UsageKindOther, UsageKindFree, UsageKindUnmeasured,
	}
	for _, k := range kindCases {
		if !k.Valid() {
			t.Errorf("StorageUsageKind(%q) should be valid", k)
		}
	}
	stateCases := []StorageUsageState{StorageUsageScanning, StorageUsageReady}
	for _, s := range stateCases {
		if !s.Valid() {
			t.Errorf("StorageUsageState(%q) should be valid", s)
		}
	}
	trashCases := []StorageTrashStatus{
		StorageTrashPreview, StorageTrashTrashed, StorageTrashRefused, StorageTrashMissing, StorageTrashFailed,
	}
	for _, s := range trashCases {
		if !s.Valid() {
			t.Errorf("StorageTrashStatus(%q) should be valid", s)
		}
	}
	purgeCases := []StoragePurgeStatus{
		StoragePurgePurged, StoragePurgeMissing, StoragePurgeFailed, StoragePurgeUnsupported,
	}
	for _, s := range purgeCases {
		if !s.Valid() {
			t.Errorf("StoragePurgeStatus(%q) should be valid", s)
		}
	}
	// The empty value (a node that has not produced its answer) and unknown values are never valid.
	for _, bad := range []StorageUsageKind{"", "socket", "future-kind"} {
		if bad.Valid() {
			t.Errorf("StorageUsageKind(%q) should not be valid", bad)
		}
	}
	for _, bad := range []StorageUsageState{"", "paused", "future-state"} {
		if bad.Valid() {
			t.Errorf("StorageUsageState(%q) should not be valid", bad)
		}
	}
	for _, bad := range []StorageTrashStatus{"", "queued", "future-trash"} {
		if bad.Valid() {
			t.Errorf("StorageTrashStatus(%q) should not be valid", bad)
		}
	}
	for _, bad := range []StoragePurgeStatus{"", "cancelled", "future-purge"} {
		if bad.Valid() {
			t.Errorf("StoragePurgeStatus(%q) should not be valid", bad)
		}
	}
}

func TestStorageIDsValid(t *testing.T) {
	for _, id := range []StorageTrashID{"t1", "weird-but-non-empty"} {
		if !id.Valid() {
			t.Errorf("StorageTrashID(%q) should be valid", id)
		}
		if id.String() != string(id) {
			t.Errorf("StorageTrashID(%q).String() changed the value", id)
		}
	}
	for _, bad := range []StorageTrashID{""} {
		if bad.Valid() {
			t.Errorf("StorageTrashID(%q) should not be valid", bad)
		}
	}
	if !StorageNodeID("group:root").Valid() || StorageNodeID("").Valid() {
		t.Error("StorageNodeID.Valid semantics broken")
	}
	if !StorageBundleID("com.example.app").Valid() || StorageBundleID("").Valid() {
		t.Error("StorageBundleID.Valid semantics broken")
	}
	if !StorageCacheID("xcode").Valid() || StorageCacheID("").Valid() {
		t.Error("StorageCacheID.Valid semantics broken")
	}
}

// storageMarshalers are every JSON encoder the server speaks; both must emit the same wire bytes for these types.
var storageMarshalers = map[string]func(any) ([]byte, error){
	"encoding/json": json.Marshal,
	"json/v2":       func(v any) ([]byte, error) { return jsonv2.Marshal(v, json.DefaultOptionsV1()) },
}

// TestStorageWireBytesRoundTrip pins the exact on-wire bytes of the typed report, so a change in a json tag or a
// field's order is a deliberate, reviewed wire change.
func TestStorageWireBytesRoundTrip(t *testing.T) {
	report := StorageUsageReport{
		MachineID:  "mac-1",
		At:         1767000000,
		OS:         "darwin",
		State:      StorageUsageScanning,
		Partial:    true,
		ScannedAt:  99,
		DurationMS: 12,
		Home:       "/Users/me",
		Volume:     StorageUsageVolume{Mount: "/", TotalBytes: 100, UsedBytes: 60, FreeBytes: 40},
		Node: StorageUsageNode{
			ID: "group:root", Name: "root", Kind: UsageKindRoot, Category: UsageCategoryOther, Bytes: 100,
			HasChildren: true, CanTrash: true, CanOffload: true,
			Children: []StorageUsageNode{{
				ID: "/Users/me/big", Name: "big", Path: "/Users/me/big", Display: "~/big", Kind: UsageKindApp,
				Category: UsageCategoryApps, Bytes: 60, HasChildren: true, CanOffload: true,
				Refusal: RefusalAppBundle, CacheID: "xcode", CacheInUse: true,
				App: &StorageUsageApp{BundleID: "com.example.big", Version: "1.2"},
			}},
		},
	}
	want := `{"machine_id":"mac-1","at":1767000000,"os":"darwin","path":"","state":"scanning","partial":true,` +
		`"cached":false,"scanned_at":99,"duration_ms":12,"home":"/Users/me","volume":{"mount":"/",` +
		`"total_bytes":100,"used_bytes":60,"free_bytes":40},"node":{"id":"group:root","name":"root","kind":"root",` +
		`"category":"other","bytes":100,"has_children":true,"partial":false,"children":[` +
		`{"id":"/Users/me/big","name":"big","path":"/Users/me/big","display":"~/big","kind":"app",` +
		`"category":"apps","bytes":60,"has_children":true,"partial":false,"can_trash":false,"can_offload":true,` +
		`"refusal":"app_bundle","cache_id":"xcode","cache_in_use":true,` +
		`"app":{"bundle_id":"com.example.big","version":"1.2"}}],"can_trash":true,"can_offload":true}}`
	for name, marshal := range storageMarshalers {
		got, err := marshal(report)
		if err != nil {
			t.Fatalf("%s marshal report: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("%s report bytes changed:\n got: %s\nwant: %s", name, got, want)
		}
		var back StorageUsageReport
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatalf("%s unmarshal report: %v", name, err)
		}
		if !reflect.DeepEqual(back, report) {
			t.Fatalf("%s report round trip changed the value:\n got: %+v\nwant: %+v", name, back, report)
		}
	}

	// The trash/untrash/purge answers carry the typed IDs and statuses on the same tags as before, and omit an empty
	// machine_id and an item's empty trash_id.
	trash := StorageTrashResult{
		MachineID: "mac-1", DryRun: false, FreedBytes: 0, PendingBytes: 9, AvailableBefore: 100, AvailableAfter: 100,
		Items: []StorageTrashItem{{
			Path: "/Users/me/a", Display: "~/a", Bytes: 9, Status: StorageTrashTrashed, TrashID: "t1",
		}},
	}
	wantTrash := `{"machine_id":"mac-1","dry_run":false,"freed_bytes":0,"pending_bytes":9,"available_before":100,` +
		`"available_after":100,"items":[{"path":"/Users/me/a","display":"~/a","bytes":9,"status":"trashed",` +
		`"trash_id":"t1"}]}`
	if got, _ := json.Marshal(trash); string(got) != wantTrash {
		t.Fatalf("trash bytes changed:\n got: %s\nwant: %s", got, wantTrash)
	}
	purge := StoragePurgeResult{
		MachineID: "mac-1", AvailableBefore: 100, AvailableAfter: 109,
		Items: []StoragePurgeItem{{TrashID: "t1", Status: StoragePurgePurged}},
	}
	wantPurge := `{"machine_id":"mac-1","freed_bytes":0,"available_before":100,"available_after":109,` +
		`"items":[{"trash_id":"t1","status":"purged"}]}`
	if got, _ := json.Marshal(purge); string(got) != wantPurge {
		t.Fatalf("purge bytes changed:\n got: %s\nwant: %s", got, wantPurge)
	}
	params := StoragePurgeParams{TrashIDs: []StorageTrashID{"t1", "t2"}, Confirm: true}
	if got, _ := json.Marshal(params); string(got) != `{"trash_ids":["t1","t2"],"confirm":true}` {
		t.Fatalf("purge params bytes changed: %s", got)
	}
	// An empty machine id and an empty trash id stay omitted, and the bare error prose still goes out.
	empty := StorageTrashResult{Items: []StorageTrashItem{{Path: "p", Display: "p", Status: StorageTrashFailed, Error: "no trash folder"}}}
	got, _ := json.Marshal(empty)
	if strings.Contains(string(got), `"machine_id"`) || strings.Contains(string(got), `"trash_id"`) {
		t.Fatalf("empty machine_id/trash_id must be omitted: %s", got)
	}
	if !strings.Contains(string(got), `"error":"no trash folder"`) {
		t.Fatalf("bare error prose must stay on the wire: %s", got)
	}
}

// TestStorageUnknownEnumsPassThrough: a newer node's enum value is carried verbatim, never rejected, and round-trips
// back to the same bytes.
func TestStorageUnknownEnumsPassThrough(t *testing.T) {
	in := `{"machine_id":"mac-1","at":1,"os":"darwin","path":"","state":"future-state","partial":false,` +
		`"cached":false,"scanned_at":0,"duration_ms":0,"home":"/Users/me",` +
		`"volume":{"mount":"/","total_bytes":0,"used_bytes":0,"free_bytes":0},` +
		`"node":{"id":"group:root","name":"root","kind":"future-kind","category":"other","bytes":0,` +
		`"has_children":false,"partial":false,"can_trash":false,"can_offload":false}}`
	var report StorageUsageReport
	if err := json.Unmarshal([]byte(in), &report); err != nil {
		t.Fatalf("unknown state/kind must unmarshal without error: %v", err)
	}
	if report.State.Valid() || string(report.State) != "future-state" {
		t.Fatalf("unknown state not carried verbatim: %q", report.State)
	}
	if report.Node.Kind.Valid() || string(report.Node.Kind) != "future-kind" {
		t.Fatalf("unknown kind not carried verbatim: %q", report.Node.Kind)
	}
	out, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("re-marshal unknown enums: %v", err)
	}
	if string(out) != in {
		t.Fatalf("unknown enum bytes did not round-trip:\n got: %s\nwant: %s", out, in)
	}

	var items struct {
		Trash StorageTrashItem `json:"trash"`
		Purge StoragePurgeItem `json:"purge"`
		Check StorageCheckItem `json:"check"`
	}
	raw := `{"trash":{"path":"p","display":"p","bytes":0,"status":"future-trash"},` +
		`"purge":{"trash_id":"t1","status":"future-purge"},` +
		`"check":{"path":"p","ok":false,"kind":"socket"}}`
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatalf("unknown item enums must unmarshal: %v", err)
	}
	if items.Trash.Status.Valid() || items.Purge.Status.Valid() || items.Check.Kind.Valid() {
		t.Fatalf("unknown item enums must be carried as invalid, not rejected: %+v", items)
	}
	if string(items.Trash.Status) != "future-trash" || string(items.Purge.Status) != "future-purge" ||
		string(items.Check.Kind) != "socket" {
		t.Fatalf("unknown item enums changed value: %+v", items)
	}
}

var storageDecoders = map[string]func([]byte, any) error{
	"encoding/json": json.Unmarshal,
	"json/v2":       func(b []byte, v any) error { return jsonv2.Unmarshal(b, v, json.DefaultOptionsV1()) },
}

// TestStorageNullMatchesBareStrings: the named types have no UnmarshalJSON method, so an explicit null must behave
// exactly as it did when these fields were bare strings, under both decoders. encoding/json leaves a scalar untouched
// on null and clears a slice; pin that equivalence instead of assuming one library's rule for the other.
func TestStorageNullMatchesBareStrings(t *testing.T) {
	type legacyNode struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		CacheID string `json:"cache_id,omitempty"`
	}
	type legacyReport struct {
		MachineID string     `json:"machine_id,omitempty"`
		State     string     `json:"state"`
		Node      legacyNode `json:"node"`
	}
	type legacyItem struct {
		Status  string `json:"status"`
		TrashID string `json:"trash_id,omitempty"`
	}
	type legacyParams struct {
		TrashIDs []string `json:"trash_ids"`
	}
	for name, decode := range storageDecoders {
		legacy := legacyReport{MachineID: "mac-1", State: "ready", Node: legacyNode{ID: "n1", Kind: "file", CacheID: "c1"}}
		typed := StorageUsageReport{MachineID: "mac-1", State: StorageUsageReady,
			Node: StorageUsageNode{ID: "n1", Kind: UsageKindFile, CacheID: "c1"}}
		raw := `{"machine_id":null,"state":null,"node":null}`
		if err := decode([]byte(raw), &legacy); err != nil {
			t.Fatalf("%s null legacy report: %v", name, err)
		}
		if err := decode([]byte(raw), &typed); err != nil {
			t.Fatalf("%s null typed report: %v", name, err)
		}
		if string(typed.MachineID) != legacy.MachineID || string(typed.State) != legacy.State ||
			string(typed.Node.ID) != legacy.Node.ID || string(typed.Node.Kind) != legacy.Node.Kind ||
			string(typed.Node.CacheID) != legacy.Node.CacheID {
			t.Fatalf("%s null report differs from bare strings:\ntyped:  %+v\nlegacy: %+v", name, typed, legacy)
		}

		oldItem := legacyItem{Status: "trashed", TrashID: "t1"}
		item := StorageTrashItem{Status: StorageTrashTrashed, TrashID: "t1"}
		raw = `{"status":null,"trash_id":null}`
		if err := decode([]byte(raw), &oldItem); err != nil {
			t.Fatalf("%s null legacy item: %v", name, err)
		}
		if err := decode([]byte(raw), &item); err != nil {
			t.Fatalf("%s null typed item: %v", name, err)
		}
		if string(item.Status) != oldItem.Status || string(item.TrashID) != oldItem.TrashID {
			t.Fatalf("%s null item differs from bare strings: typed %+v legacy %+v", name, item, oldItem)
		}

		oldParams := legacyParams{TrashIDs: []string{"t1", "t2"}}
		params := StoragePurgeParams{TrashIDs: []StorageTrashID{"t1", "t2"}, Confirm: true}
		if err := decode([]byte(`{"trash_ids":null}`), &oldParams); err != nil {
			t.Fatalf("%s null legacy params: %v", name, err)
		}
		if err := decode([]byte(`{"trash_ids":null}`), &params); err != nil {
			t.Fatalf("%s null typed params: %v", name, err)
		}
		if (oldParams.TrashIDs == nil) != (params.TrashIDs == nil) || len(oldParams.TrashIDs) != len(params.TrashIDs) {
			t.Fatalf("%s trash_ids:null differs from []string: typed %+v legacy %+v", name, params.TrashIDs, oldParams.TrashIDs)
		}
		if params.TrashIDs != nil {
			t.Fatalf("%s trash_ids:null must clear the slice, got %+v", name, params.TrashIDs)
		}
		if !params.Confirm {
			t.Fatalf("%s an unrelated field must survive trash_ids:null", name)
		}
	}

	// Null into a zero value stays zero and never errors.
	var report StorageUsageReport
	if err := json.Unmarshal([]byte(`{"machine_id":null,"state":null,"node":null}`), &report); err != nil {
		t.Fatalf("null into a zero report: %v", err)
	}
	if !reflect.DeepEqual(report, StorageUsageReport{}) {
		t.Fatalf("null into a zero report changed it: %+v", report)
	}
}
