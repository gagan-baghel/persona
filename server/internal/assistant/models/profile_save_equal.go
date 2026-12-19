package models

import "reflect"

// ProfileSaveImageEqual reports whether two saved model-profile images match, ignoring the per-edit UpdatedAt stamp:
// a planned batch edit and its approved save get their own timestamps.
func ProfileSaveImageEqual(a, b ModelProfile) bool {
	a.UpdatedAt = b.UpdatedAt
	return reflect.DeepEqual(a, b)
}
