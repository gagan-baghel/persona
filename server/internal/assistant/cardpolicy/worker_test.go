package cardpolicy

import "testing"

func TestDirectWorkerRequiresUnboundLeaderAssignment(t *testing.T) {
	if !DirectWorker(true, "parent", "", "", "") {
		t.Fatal("lost direct worker")
	}
	if DirectWorker(false, "parent", "", "", "") || DirectWorker(true, "", "", "", "") ||
		DirectWorker(true, "parent", "hold", "", "") || DirectWorker(true, "parent", "", "continued", "") ||
		DirectWorker(true, "parent", "", "", "bound") {
		t.Fatal("blocked an owner card or existing assignment")
	}
}
