//go:build toyother

package svc

// kbOther is built only with a tag the test never sets: it moves with its package clause rewritten only.
func kbOther() string { return "other" }
