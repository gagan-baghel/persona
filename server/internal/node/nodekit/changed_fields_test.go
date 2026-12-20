package nodekit

import "testing"

func TestChangedFieldsNamesTheFieldsThatDiffer(t *testing.T) {
	type exec struct {
		Model          string
		Strict         bool `json:",omitempty"`
		FollowsSetting bool `json:",omitempty"`
		Window         int  `json:",omitempty"`
	}
	before := exec{Model: "m", FollowsSetting: true}
	if names, changed := ChangedFields(before, before); changed || names != "" {
		t.Fatalf("equal values: %q %v", names, changed)
	}
	after := exec{Model: "m", Window: 200000}
	if names, changed := ChangedFields(before, after); !changed || names != ": FollowsSetting,Window" {
		t.Fatalf("ChangedFields = %q %v", names, changed)
	}
	if names, changed := ChangedFields([]int{1}, []int{2}); !changed || names != "" {
		t.Fatalf("not objects: %q %v", names, changed)
	}
}
