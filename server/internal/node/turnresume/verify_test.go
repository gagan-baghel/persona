package turnresume

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

type fakeDeps struct {
	cause       proto.StopCause
	alive       bool
	disabled    bool
	busy        bool
	slot        bool
	slotDone    chan struct{}
	slotFin     bool
	file        *transcript.File
	refreshErr  error
	echo        []proto.Item
	refusalCode string
	refusalErr  error
}

func (f *fakeDeps) StopCause(string) proto.StopCause { return f.cause }
func (f *fakeDeps) ProcState(string) (bool, bool, bool) {
	return f.alive, f.disabled, f.busy
}
func (f *fakeDeps) RunnerSlot(string) (<-chan struct{}, bool, bool) {
	return f.slotDone, f.slotFin, f.slot
}
func (f *fakeDeps) Transcript(string) (*transcript.File, error) { return f.file, nil }
func (f *fakeDeps) Refresh(string, *transcript.File) error      { return f.refreshErr }
func (f *fakeDeps) EchoTag(_ string, items []proto.Item) []proto.Item {
	if f.echo != nil {
		return f.echo
	}
	return items
}
func (f *fakeDeps) Refusal(code, _ string) error {
	f.refusalCode = code
	if f.refusalErr != nil {
		return f.refusalErr
	}
	return errors.New("changed:" + code)
}

func writeTranscript(t *testing.T, lines ...string) *transcript.File {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(joinLines(lines)), 0o600); err != nil {
		t.Fatal(err)
	}
	f := transcript.NewFile(p)
	if _, err := f.Refresh(); err != nil {
		t.Fatal(err)
	}
	return f
}

func joinLines(lines []string) string {
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}

func TestCurrentRefusesLiveProcessAndUserStop(t *testing.T) {
	req := &Request{ownerID: "o", after: "a", checkpoint: 1, claimToken: "t"}
	d := &fakeDeps{alive: true}
	if err := Current(context.Background(), d, "s", req); err == nil || d.refusalCode != assistantwire.CodeAnswerAgainChanged {
		t.Fatalf("live process err=%v code=%q", err, d.refusalCode)
	}
	d = &fakeDeps{cause: proto.StopUser}
	if err := Current(context.Background(), d, "s", req); err == nil {
		t.Fatal("user stop must refuse")
	}
}

func TestCurrentRefusesBusyRunner(t *testing.T) {
	req := &Request{ownerID: "o", after: "a", checkpoint: 1, claimToken: "t"}
	done := make(chan struct{})
	d := &fakeDeps{slot: true, slotFin: false, slotDone: done}
	if err := Current(context.Background(), d, "s", req); err == nil {
		t.Fatal("a live runner slot must refuse")
	}
}

func TestScopeItemsPagesAndSorts(t *testing.T) {
	// Two plain owner text lines are enough to prove paging/order plumbing is
	// exercised; boundary qualification itself is covered in transcript tests.
	f := writeTranscript(t,
		`{"type":"user","uuid":"u1","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}}`)
	items, _ := ScopeItems(f)
	if len(items) == 0 {
		t.Fatal("expected items from transcript")
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Seq > items[i].Seq {
			t.Fatal("items not sorted by seq")
		}
	}
}
