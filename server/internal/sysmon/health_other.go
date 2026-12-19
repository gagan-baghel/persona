//go:build !linux && !darwin

package sysmon

// osHealth reads nothing here: Windows has no per-user process limit, and its handles are not counted against one.
var osHealth = healthReader{}
