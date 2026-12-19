package proto

import "slices"

// Equal reports whether two hardware video channel descriptors are the same: both absent, or the same version,
// codecs in the same order, permission, asked and x264. A helper that appears or goes, or changes what it can
// encode, is a change the hub announces to the apps.
func (v *ScreenVideo) Equal(other *ScreenVideo) bool {
	if v == nil || other == nil {
		return v == other
	}
	return v.Version == other.Version && v.Permission == other.Permission && v.Asked == other.Asked &&
		v.X264 == other.X264 && slices.Equal(v.Codecs, other.Codecs)
}
