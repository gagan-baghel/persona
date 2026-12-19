package hub

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt/integration"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/manager"
	"github.com/nwverse/persona/server/internal/noderunner"
	"github.com/nwverse/persona/server/internal/testhome"
	"github.com/nwverse/persona/server/internal/update"
)

// TestMain runs the tests on a database of their own (dbtest, #583); re-run with PERSONA_TEST_ASSISTANT=1 the test
// binary is the assistant's process (TestAssistantProcessIsSupervised), and as the processes of the listening-socket
// tests (listenHelpers, listen_unix_test.go) with theirs.
func TestMain(m *testing.M) {
	integration.RunChild()
	if len(os.Args) > 1 && os.Args[1] == "runner" {
		if err := noderunner.Command(context.Background(), os.Args[2:], "fixture"); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if code, isCutover := runCutoverFixture(); isCutover {
		os.Exit(code)
	}
	listenHelpers()
	if dir := os.Getenv("PERSONA_TEST_MANAGER_DIR"); dir != "" {
		if err := manager.Run(context.Background(), update.Build{Version: "test"}, dir, os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}
	if os.Getenv("PERSONA_TEST_ASSISTANT") == "1" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := assistant.Main(ctx, update.Build{Version: "test"}, os.Stdin); err != nil {
			log.Fatal(err)
		}
		return
	}
	// An extension the tests start answers its first /health after host.HealthFirst, 1 s in production; at 50 ms, as
	// in the host's own tests, a test that waits for a local extension to run waits ~1 s less each time (#30835). Set
	// before any test runs; the helper processes above keep the production timings.
	host.HealthFirst = 50 * time.Millisecond
	os.Exit(testhome.Main(func() int { return dbtest.Main(m) }))
}

// The package's tests never see the developer's HOME or PERSONA_HOME (testhome); the two tests that start the
// assistant need a database and skip in CI, this one keeps the TestMain wiring from being dropped there.
func TestTestsRunInAThrowAwayHome(t *testing.T) {
	if !testhome.Active() || os.Getenv("PERSONA_HOME") != "" {
		t.Fatalf("not isolated: active %v, PERSONA_HOME %q", testhome.Active(), os.Getenv("PERSONA_HOME"))
	}
}
