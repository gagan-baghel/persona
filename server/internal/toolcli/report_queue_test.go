package toolcli

import (
	"bytes"
	"context"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"os"
	"strings"
	"testing"
)

func TestToolCLIQueuesReportWhenNodeIsDown(t *testing.T) {
	t.Setenv("PERSONA_HOME", t.TempDir())
	t.Setenv("CODEX_THREAD_ID", "worker-thread")
	old := dial
	dial = func(context.Context, any) ([]byte, error) { return nil, nodeclient.ErrNoNode }
	t.Cleanup(func() { dial = old })
	var stdout, stderr bytes.Buffer
	code := Main(t.Context(), []string{"report_to_supervisor", `{"kind":"done","text":"Investigation ready"}`}, strings.NewReader(""), &stdout, &stderr)
	if code != exitOK || !strings.Contains(stdout.String(), "not reached the supervisor yet") {
		t.Fatalf("exit %d: %s %s", code, &stdout, &stderr)
	}
	files, err := os.ReadDir(nodeclient.ReportQueuePath())
	if err != nil || len(files) != 1 {
		t.Fatalf("missing durable report: %v %v", files, err)
	}
}
