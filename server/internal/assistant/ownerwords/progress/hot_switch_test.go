package progress_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/modruntime"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/progresstest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/modapi"
	_ "github.com/nwverse/persona/server/internal/modules/all"
	"github.com/nwverse/persona/server/internal/proto"
)

type blockedProgressHost struct {
	*progresstest.Host
	starting chan struct{}
	settling chan error
	release  chan struct{}
}

func (h blockedProgressHost) StartConversation(ctx context.Context, text string, source *proto.MessageSource, title string) (string, string, error) {
	machine, conversation, err := h.Host.StartConversation(ctx, text, source, title)
	if err != nil {
		return "", "", err
	}
	h.starting <- struct{}{}
	<-ctx.Done()
	return machine, conversation, ctx.Err()
}

func (h blockedProgressHost) ArchiveConversation(ctx context.Context, machine, conversation string) (bool, error) {
	h.settling <- ctx.Err()
	<-h.release
	return h.Host.ArchiveConversation(ctx, machine, conversation)
}

type workspaceProgressWords struct {
	modapi.OwnerUtterancePort
	progress *progress.Progress
}

func (w workspaceProgressWords) OwnerWordsProgress() modapi.OwnerWordsProgressPort { return w.progress }
func (workspaceProgressWords) RunOwnerUtteranceTriage(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

type workspacePromptFixture struct{ modapi.PromptPort }

func (workspacePromptFixture) ToolPrompt(name string) (string, modapi.ToolSchema) {
	return name, modapi.ToolSchema(`{"type":"object"}`)
}

func TestHotTaskWorkspaceJoinsProgressSettlement(t *testing.T) {
	const moduleID = "task-workspace"
	mods := kernel.Builtin()
	i := slices.IndexFunc(mods, func(m modapi.Module) bool { return m.Info().ID == moduleID })
	if i < 0 {
		t.Skip("Task Workspace is outside this build")
	}
	w := newWorld(t)
	w.task("todo_test", "A task", []string{"agent-1"}, "Check the result")
	w.sessions("agent-1")
	host := blockedProgressHost{Host: w.host, starting: make(chan struct{}, 2), settling: make(chan error, 2), release: make(chan struct{})}
	p := progress.New(host, nil)
	var r modruntime.Runtime
	r.Load(mods[i:i+1], nil, modapi.Ports{OwnerUtterances: workspaceProgressWords{progress: p}, Prompts: workspacePromptFixture{}}, nil,
		func(_ string, handler http.HandlerFunc) http.HandlerFunc { return handler }, t.Logf)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	stop := r.StartJobs(ctx, make(chan struct{}), func(context.Context) {})
	release := sync.OnceFunc(func() { close(host.release) })
	t.Cleanup(func() { release(); cancel(); stop() })

	request := func() *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		r.ServeHTTP(out, httptest.NewRequestWithContext(ctx, http.MethodPost, modapi.TaskWorkspacePath+"/progress", nil))
		return out
	}
	start := func() {
		t.Helper()
		w.waitFor("workspace progress running", func() bool { return progress.Running(p) })
		if res := request(); res.Code != http.StatusAccepted {
			t.Fatalf("start progress: %d %s", res.Code, res.Body)
		}
		select {
		case <-host.starting:
		case <-ctx.Done():
			t.Fatal("progress did not start a conversation")
		}
	}
	start()
	off := make(chan error, 1)
	go func() {
		off <- r.Publish(settings.ModuleSwitch{Disabled: []string{moduleID}}, func(bool) {})
	}()
	select {
	case err := <-host.settling:
		if err != nil {
			t.Errorf("progress settlement inherited job cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the old progress job never reached settlement")
	}
	if res := request(); res.Code != http.StatusNotFound {
		t.Errorf("disabled progress returned %d %s", res.Code, res.Body)
	}
	select {
	case <-off:
		t.Fatal("disable returned before progress finished archiving")
	default:
	}
	release()
	if err := <-off; err != nil {
		t.Fatal(err)
	}
	var state struct {
		LastRun struct {
			Ended time.Time `json:"ended"`
		} `json:"last_run"`
	}
	if found, err := w.host.Store().Setting(ctx, "assistant.owner_words_progress", &state); err != nil || !found || state.LastRun.Ended.IsZero() {
		t.Fatalf("the cancelled progress run did not write its ending: %+v, %v", state, err)
	}
	if err := r.Publish(settings.ModuleSwitch{Enabled: []string{moduleID}}, func(bool) {}); err != nil {
		t.Fatal(err)
	}
	if r.Current().Kernel().OwnerWordsProgress() != p {
		t.Fatal("re-enabling replaced the progress instance")
	}
	start()
	stop()
	if progress.Running(p) {
		t.Fatal("shutdown did not join the restarted job")
	}
}
