//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
)

type captureModel struct {
	mu     sync.Mutex // the knowledge points steps call it topicWorkers at a time
	reply  string
	suffix string
	calls  [][2]string // system, user
}

func (m *captureModel) JSONMax(ctx context.Context, system, user string, maxTokens int, out any) error {
	m.mu.Lock()
	m.calls = append(m.calls, [2]string{system, user})
	m.mu.Unlock()
	return json.Unmarshal([]byte(m.reply), out)
}

func (m *captureModel) golden(t *testing.T, name string) {
	t.Helper()
	if len(m.calls) != 1 {
		t.Fatalf("%s: %d model calls, want 1", name, len(m.calls))
	}
	writerGolden(t, name+m.suffix+".system", m.calls[0][0])
	writerGolden(t, name+m.suffix+".user", m.calls[0][1])
	m.calls = nil
}

func goldenEngine(t *testing.T, m kb.Model) *testEngine {
	t.Helper()
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rezone(goldenZone); err != nil { // the user's zone, whatever the machine's
		t.Fatal(err)
	}
	return newTestEngine(&kb.Engine{Store: st, Model: m, Owner: "示例用户", Logf: func(string, ...any) {}})
}

const writersDir = "../recording/writers"

var goldenZone = writerstest.GoldenZone

func writerGolden(t *testing.T, name, got string) {
	t.Helper()
	writerstest.Golden(t, writersDir, name, got)
}
