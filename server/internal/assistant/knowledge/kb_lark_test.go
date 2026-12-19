package knowledge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/cliport"
	"github.com/nwverse/persona/server/internal/cliwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// The Lark minutes import's round (kb_lark.go), moved from the root package (#22701). lark-cli is the lark module's
// adapter, which only the composition root links (internal/modules/all); here the test binary provides the port with
// larkRunner, a stand-in that answers the import's commands as the stub binary the tests name (cliwire.Config.Bin)
// says, and counts its runs. The real lark-cli run is the root's TestRealLarkImportShowsOnTheRoutes.

func init() {
	cliport.Provide("lark", cliport.Provider{
		NewRunner: func(cfg cliwire.Config) cliport.Runner {
			stub, _ := larkStubs.Load(cfg.Bin)
			s, _ := stub.(*larkStub)
			return larkRunner{stub: s}
		},
	})
}

// larkStubs are the stub binaries by name.
var larkStubs sync.Map

// larkStub is a lark-cli binary: what it answers, whether it fails, how often it ran.
type larkStub struct {
	mu   sync.Mutex
	body string
	fail bool
	runs int
}

// larkRunner runs a stub; only Run is asked of it (the import's commands).
type larkRunner struct {
	cliport.Runner
	stub *larkStub
}

func (r larkRunner) Run(context.Context, ...string) ([]byte, error) {
	if r.stub == nil {
		return nil, errors.New("no such lark-cli")
	}
	r.stub.mu.Lock()
	defer r.stub.mu.Unlock()
	r.stub.runs++
	if r.stub.fail {
		return nil, errors.New(r.stub.body)
	}
	return []byte(r.stub.body), nil
}

// stubLark is a lark-cli binary answering body, or failing with it; bin is its name.
func stubLark(t *testing.T, body string, fail bool) (bin string, stub *larkStub) {
	t.Helper()
	bin, stub = t.Name()+"/lark-cli", &larkStub{body: body, fail: fail}
	larkStubs.Store(bin, stub)
	t.Cleanup(func() { larkStubs.Delete(bin) })
	return bin, stub
}

func (s *larkStub) ran() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs
}

// The switch decides whether lark-cli is called at all.
func TestKBLarkMinutesSwitch(t *testing.T) {
	f := newFakeHub()
	s := newKBService(t, f)
	e := kbEng(t, s)
	bin, stub := stubLark(t, `{"ok":true,"data":{"items":[],"has_more":false}}`, false)

	f.hello.KB.LarkMinutes = &assistantwire.KBLarkMinutes{Enabled: false, Binary: bin, IntervalMinutes: 1}
	s.LarkMinutes(context.Background(), e, &Rounds{})
	if stub.ran() != 0 {
		t.Fatal("the disabled import ran lark-cli")
	}

	f.hello.KB.LarkMinutes.Enabled = true
	s.LarkMinutes(context.Background(), e, &Rounds{})
	if stub.ran() == 0 {
		t.Fatal("the enabled import did not run lark-cli")
	}
}

// The interval: a second round right after one does not run lark-cli again.
func TestKBLarkMinutesRespectsTheInterval(t *testing.T) {
	f := newFakeHub()
	s := newKBService(t, f)
	e := kbEng(t, s)
	bin, stub := stubLark(t, `{"ok":true,"data":{"items":[],"has_more":false}}`, false)
	f.hello.KB.LarkMinutes = &assistantwire.KBLarkMinutes{Enabled: true, Binary: bin, IntervalMinutes: 60}

	r := &Rounds{}
	s.LarkMinutes(context.Background(), e, r)
	s.LarkMinutes(context.Background(), e, r)
	if stub.ran() != 1 {
		t.Fatalf("ran %d times, want once (a round runs lark-cli once; a second round within the interval not at all)", stub.ran())
	}
	r.lark = time.Time{} // the interval passed
	s.LarkMinutes(context.Background(), e, r)
	if stub.ran() != 2 {
		t.Fatalf("ran %d times, want twice after the interval passed", stub.ran())
	}
}

// A failing lark-cli is logged and the round goes on: nothing is written and no panic escapes.
func TestKBLarkMinutesFailureIsLoggedOnly(t *testing.T) {
	f := newFakeHub()
	s := newKBService(t, f)
	e := kbEng(t, s)
	bin, stub := stubLark(t, `{"error":{"type":"authentication","subtype":"not_logged_in"}}`, true)
	f.hello.KB.LarkMinutes = &assistantwire.KBLarkMinutes{Enabled: true, Binary: bin, IntervalMinutes: 1}

	s.LarkMinutes(context.Background(), e, &Rounds{})
	if stub.ran() == 0 {
		t.Fatal("lark-cli was not run")
	}
	if n := len(e.Store.Items(kb.KindMeeting)); n != 0 {
		t.Fatalf("%d minutes written by a failing lark-cli", n)
	}
}

// Without the lark module (left out of the build, or switched off as here) the import never runs lark-cli, and the
// round goes on.
func TestKBLarkMinutesWithoutTheLarkModule(t *testing.T) {
	f := newFakeHub()
	s := newKBService(t, f)
	e := kbEng(t, s)
	f.modules = moduleswitch.Off("lark")
	bin, stub := stubLark(t, `{"ok":true,"data":{"items":[],"has_more":false}}`, false)
	f.hello.KB.LarkMinutes = &assistantwire.KBLarkMinutes{Enabled: true, Binary: bin, IntervalMinutes: 1}

	s.LarkMinutes(context.Background(), e, &Rounds{})
	if stub.ran() != 0 {
		t.Fatal("the import ran lark-cli without the lark module")
	}
}
