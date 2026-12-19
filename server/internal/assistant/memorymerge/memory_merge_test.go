package memorymerge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// fakeHost is the component's Host in its tests: the platform's fake, the computer and the main conversation the
// settings name, the assistant's directory on a computer that reported its home, and the pushes told.
type fakeHost struct {
	*platformtest.FakeBase
	machine, main string
	pushes        []assistantwire.Notification
}

func (h *fakeHost) MachineAndMain(context.Context) (string, string) { return h.machine, h.main }

func (h *fakeHost) SpaceCwd(_ context.Context, d assistantwire.Device, space string) string {
	if space != "" || d.Home == "" {
		return ""
	}
	return d.Home + "/.persona/assistant"
}

func (h *fakeHost) TellMerged(_ context.Context, n assistantwire.Notification) {
	h.pushes = append(h.pushes, n)
}

// mergeNode answers the node's side of assistant.memory: the merges it has recorded, and the report's write.
type mergeNode struct {
	runs     []memoryMergeRun
	byDevice map[string][]memoryMergeRun // when set, each computer's own runs
	err      error
	writes   []struct{ Device, Cwd, Name, Content string }
}

func (n *mergeNode) answer(_ context.Context, device, method string, params any) (any, error) {
	if method != assistantwire.DeviceAssistantMemory {
		return nil, errors.New("unexpected call " + method)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	var op struct{ Op, Cwd, Name, Content string }
	if err := json.Unmarshal(raw, &op); err != nil {
		return nil, err
	}
	switch op.Op {
	case "merges":
		if n.err != nil {
			return nil, n.err
		}
		if n.byDevice != nil {
			return map[string]any{"runs": n.byDevice[device]}, nil
		}
		return map[string]any{"runs": n.runs}, nil
	case "write":
		n.writes = append(n.writes, struct{ Device, Cwd, Name, Content string }{device, op.Cwd, op.Name, op.Content})
		return map[string]any{"ok": true}, nil
	}
	return nil, errors.New("unexpected memory op " + op.Op)
}

// newMergeTest is the component on a fake Host: the user reads English in UTC, the machines are devices, and node
// answers their calls.
func newMergeTest(t *testing.T, node *mergeNode, devices ...assistantwire.Device) (*Component, *fakeHost) {
	base := platformtest.NewBase(t)
	base.SetDevices(devices...)
	base.SetHello(assistantwire.Hello{Locale: "en"})
	base.HandleCalls(node.answer)
	h := &fakeHost{FakeBase: base}
	return New(h), h
}

// What the node merged reaches the user once: a report among the notes of the Memory page, with both sides of every
// conflict, and one push. A later run is told again, with the earlier ones still in the report.
func TestMemoryMergeIsToldOnce(t *testing.T) {
	ctx := context.Background()
	node := &mergeNode{}
	c, h := newMergeTest(t, node, assistantwire.Device{ID: "server", Online: true, Home: "/home/example"})
	h.machine, h.main = "server", "main"

	c.memoryMergeTell(ctx) // nothing merged: nothing said
	node.err = errors.New("unknown memory op merges")
	c.memoryMergeTell(ctx) // a node that does not know the request yet
	node.err = nil
	if len(node.writes) != 0 || len(h.pushes) != 0 {
		t.Fatalf("told with nothing merged: %+v %+v", node.writes, h.pushes)
	}

	at := time.Date(2026, 11, 17, 9, 30, 0, 0, time.UTC)
	node.runs = []memoryMergeRun{{
		ID: "20261117T093000Z", At: at, Backup: "/data/memory-merge/key/20261117T093000Z", Added: []string{"tunnel.md", "tea.md"},
		Conflicts: []memoryMergeConflict{
			{Name: "scope.md", Kept: "copy", MemoryModified: at.Add(-48 * time.Hour), CopyModified: at.Add(-24 * time.Hour), Other: "skip the guards\n```sh\nmake\n```\n"},
			{Name: "tone.md", Kept: "memory", MemoryModified: at.Add(-2 * time.Hour), CopyModified: at.Add(-72 * time.Hour), Other: "be formal", Truncated: true},
		},
	}}
	c.memoryMergeTell(ctx)
	c.memoryMergeTell(ctx)
	if len(node.writes) != 1 || node.writes[0].Name != memoryMergeReportName || node.writes[0].Cwd == "" {
		t.Fatalf("report writes %+v", node.writes)
	}
	report := node.writes[0].Content
	for _, want := range []string{
		"---\nname: Memory merge report\n", "## Merged on 2026-11-17 09:30", "`/data/memory-merge/key/20261117T093000Z`",
		"### Notes brought in (2)\n\n- `tunnel.md`\n- `tea.md`\n", "### Notes that differed (2)",
		"#### `scope.md`\n\nKept: the other copy's version, modified 2026-11-16 09:30. It replaced this memory's version, modified 2026-11-15 09:30.",
		"````text\nskip the guards\n```sh\nmake\n```\n````\n", // a note with a fence of its own is quoted whole
		"#### `tone.md`\n\nKept: this memory's version, modified 2026-11-17 07:30. The other copy's version, modified 2026-11-14 09:30, was not used.",
		"```text\nbe formal\n```\n\nThe text above is cut short",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
	got := h.pushes
	if len(got) != 1 || got[0].SessionID != "main" || got[0].DeviceID != "server" || got[0].Level != "P1" ||
		!strings.Contains(got[0].Body, "other copy: 2.") || !strings.Contains(got[0].Body, "differed: 2.") {
		t.Fatalf("pushes %+v", got)
	}

	// A later run (a conversation that was still writing to its profile's copy): told again, the first run kept below it.
	node.runs = append(node.runs, memoryMergeRun{ID: "20261118T080000Z", At: at.Add(24 * time.Hour), Backup: "/data/memory-merge/key/20261118T080000Z", Added: []string{"late.md"}})
	h.SetHello(assistantwire.Hello{Locale: "zh-Hans"})
	c.memoryMergeTell(ctx)
	c.memoryMergeTell(ctx)
	if len(node.writes) != 2 || len(h.pushes) != 2 {
		t.Fatalf("after a second run: %d writes, %d pushes", len(node.writes), len(h.pushes))
	}
	report = node.writes[1].Content
	first, second := strings.Index(report, "2026-11-18 09:30 的合并"), strings.Index(report, "2026-11-17 09:30 的合并")
	if first < 0 || second < first || !strings.Contains(report, "name: 记忆合并清单") || !strings.Contains(report, "并进来的条目（1）\n\n- `late.md`") {
		t.Errorf("the second report:\n%s", report)
	}
	if body := h.pushes[1].Body; !strings.Contains(body, "并进来 1 条") || !strings.Contains(body, "不一样的 0 条") {
		t.Errorf("the second push counts only the new run: %q", body)
	}

	// Never on a computer marked for work, and not by a standby manager.
	node.runs = append(node.runs, memoryMergeRun{ID: "20261119T080000Z", At: at.Add(48 * time.Hour), Added: []string{"more.md"}})
	h.SetHello(assistantwire.Hello{Locale: "zh-Hans", Assistant: assistantwire.Placement{Standby: true}})
	c.memoryMergeTell(ctx)
	if len(node.writes) != 2 || len(h.pushes) != 2 {
		t.Fatal("a standby manager told the user")
	}
}

// Moving the assistant to another computer and back: each computer's runs are told once, by that computer's own
// progress. Runs made on the first computer while the assistant was away are told on return, and the ones told before
// are not told again.
func TestMemoryMergeIsToldOncePerComputer(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 11, 17, 9, 30, 0, 0, time.UTC)
	node := &mergeNode{byDevice: map[string][]memoryMergeRun{
		"server": {{ID: "20261117T093000Z", At: at, Added: []string{"a.md"}}},
		"laptop": {{ID: "20261116T080000Z", At: at.Add(-24 * time.Hour), Added: []string{"b.md", "c.md"}}},
	}}
	c, h := newMergeTest(t, node, assistantwire.Device{ID: "server", Online: true, Home: "/home/example"},
		assistantwire.Device{ID: "laptop", Online: true, Home: "/home/example"})
	on := func(machine string) { h.machine, h.main = machine, "main" } // the settings name the assistant's computer

	on("server")
	c.memoryMergeTell(ctx)
	on("laptop")
	c.memoryMergeTell(ctx)
	// Back on the server, which merged once more meanwhile.
	node.byDevice["server"] = append(node.byDevice["server"], memoryMergeRun{ID: "20261118T080000Z", At: at.Add(24 * time.Hour), Added: []string{"d.md"}})
	on("server")
	c.memoryMergeTell(ctx)
	c.memoryMergeTell(ctx)
	on("laptop")
	c.memoryMergeTell(ctx) // nothing new there

	got := h.pushes
	if len(got) != 3 || len(node.writes) != 3 {
		t.Fatalf("%d pushes, %d reports, want 3 each: %+v", len(got), len(node.writes), got)
	}
	for i, want := range []struct{ device, body string }{{"server", "other copy: 1."}, {"laptop", "other copy: 2."}, {"server", "other copy: 1."}} {
		if got[i].DeviceID != want.device || !strings.Contains(got[i].Body, want.body) || node.writes[i].Device != want.device {
			t.Errorf("push %d: %s %q (report on %s), want %s %q", i, got[i].DeviceID, got[i].Body, node.writes[i].Device, want.device, want.body)
		}
	}
}
