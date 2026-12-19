package urgentcall

import "testing"

// What the component's tests use of the root package's test helpers, copied (named after it) so they run without it.

// liveMark is a live row's mark: ok, MISS (the test fails) or KNOWN (a miss the case records as known: logged, not
// failed). A known miss that passes is logged too, so its mark can be dropped once the fix holds. The root's
// testkit_task_test.go has it, for its own live judges.
func liveMark(t *testing.T, name, miss, known, why string) string {
	t.Helper()
	switch {
	case miss == "" && known != "":
		t.Logf("%s: a known miss passed (%s): drop known once the fix holds", name, known)
	case miss == "":
	case known != "":
		t.Logf("%s: known miss: %s (%s)", name, miss, known)
		return "KNOWN"
	default:
		t.Errorf("%s: %s (%q)", name, miss, why)
		return "MISS"
	}
	return "ok  "
}
