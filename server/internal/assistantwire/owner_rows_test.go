package assistantwire

import "testing"

// TestListedTaskRowPinsDefaultPredicate guards the owner_rows opt-in contract
// (#34745 W2-S4, owner option A): with the opt-in off the rule must be exactly
// the historical /tasks membership, and with it on standalone concerns and
// asks join while the default page stays unchanged.
func TestListedTaskRow(t *testing.T) {
	cases := []struct {
		name                                      string
		hasChildren, hasTaskWork, checklistLoaded bool
		concern, ask, ownerRows                   bool
		wantDefault, wantOwnerRows                bool
	}{
		{"plain core task", false, false, false, false, false, false, true, true},
		{"task with children", true, false, true, false, false, false, true, true},
		{"task with workspace work", false, true, true, false, false, false, true, true},
		{"personal item while module loaded", false, false, true, false, false, false, false, false},
		{"personal item while module absent", false, false, false, false, false, false, true, true},
		{"standalone concern", false, false, true, true, false, false, false, true},
		{"standalone ask", false, false, true, false, true, false, false, true},
		{"concern with children still listed", true, false, true, true, false, false, true, true},
		{"ask with workspace work still listed", false, true, true, false, true, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDefault := ListedTaskRow(tc.hasChildren, tc.hasTaskWork, tc.checklistLoaded, tc.concern, tc.ask, false)
			if gotDefault != tc.wantDefault {
				t.Errorf("default ListedTaskRow = %v, want %v", gotDefault, tc.wantDefault)
			}
			gotOwner := ListedTaskRow(tc.hasChildren, tc.hasTaskWork, tc.checklistLoaded, tc.concern, tc.ask, true)
			if gotOwner != tc.wantOwnerRows {
				t.Errorf("owner_rows ListedTaskRow = %v, want %v", gotOwner, tc.wantOwnerRows)
			}
		})
	}
}
