package schedulewatch

import (
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const testTurnDurationKind = "turn_duration"

func TestRunPromptAnswered(t *testing.T) {
	prompt := proto.Item{ID: "p-k", Role: "user", Kind: proto.KindText, Text: "scheduled prompt"}
	toolUse := func(id string) proto.Item {
		return proto.Item{ID: "tu-" + id, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: id}
	}
	toolRes := func(id string) proto.Item {
		return proto.Item{ID: "tr-" + id, Role: "user", Kind: proto.KindToolResult, ToolUseID: id, Text: "ok"}
	}
	thinking := proto.Item{ID: "th", Role: "assistant", Kind: proto.KindThinking, Text: "planning"}
	toolImgAssistant := proto.Item{ID: "ti-a", Role: "assistant", Kind: proto.KindImage, ToolUseID: "t1"}
	toolImgUser := proto.Item{ID: "ti-u", Role: "user", Kind: proto.KindImage, ToolUseID: "t1"}
	plainAssistantImg := proto.Item{ID: "img-a", Role: "assistant", Kind: proto.KindImage}
	reply := proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Done."}
	turnDone := proto.Item{ID: "td", Role: "system", Kind: testTurnDurationKind}
	compactBoundary := proto.Item{ID: "cb", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}}
	compactSummary := proto.Item{ID: "cs", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice}
	wake := proto.Item{ID: "wk", Role: "system", Kind: proto.KindNotice, Wake: true, Text: "bg finished"}

	for name, tc := range map[string]struct {
		items []proto.Item
		start int
		want  bool
	}{
		"invalid start":                              {[]proto.Item{prompt, reply}, -1, false},
		"unanswered prompt":                          {[]proto.Item{prompt}, 0, false},
		"pending tool use":                           {[]proto.Item{prompt, toolUse("t1")}, 0, false},
		"trailing thinking":                          {[]proto.Item{prompt, thinking}, 0, false},
		"narration then pending tool":                {[]proto.Item{prompt, reply, toolUse("t1")}, 0, false},
		"tool result awaiting model follow-up":       {[]proto.Item{prompt, toolUse("t1"), toolRes("t1")}, 0, false},
		"tool result assistant image awaiting reply": {[]proto.Item{prompt, toolUse("t1"), toolRes("t1"), toolImgAssistant}, 0, false},
		"tool result user image awaiting reply":      {[]proto.Item{prompt, toolUse("t1"), toolRes("t1"), toolImgUser}, 0, false},
		"tool result image then assistant text":      {[]proto.Item{prompt, toolUse("t1"), toolRes("t1"), toolImgAssistant, reply}, 0, true},
		"plain assistant image answers prompt":       {[]proto.Item{prompt, plainAssistantImg}, 0, true},
		"narration then tool result":                 {[]proto.Item{prompt, reply, toolUse("t1"), toolRes("t1")}, 0, false},
		"tool result then thinking":                  {[]proto.Item{prompt, toolUse("t1"), toolRes("t1"), thinking}, 0, false},
		"parallel batch one tool pending":            {[]proto.Item{prompt, toolUse("t1"), toolUse("t2"), toolRes("t1")}, 0, false},
		"parallel batch both resolved no reply":      {[]proto.Item{prompt, toolUse("t1"), toolUse("t2"), toolRes("t1"), toolRes("t2")}, 0, false},
		"unkeyed tool use pending":                   {[]proto.Item{prompt, toolUse("")}, 0, false},
		"unkeyed tool result awaiting follow-up":     {[]proto.Item{prompt, toolUse(""), toolRes("")}, 0, false},
		"tool only turn closed by turn_duration":     {[]proto.Item{prompt, toolUse("t1"), toolRes("t1"), turnDone}, 0, true},
		"parallel batch closed by assistant text":    {[]proto.Item{prompt, toolUse("t1"), toolUse("t2"), toolRes("t1"), toolRes("t2"), reply}, 0, true},
		"completed text reply":                       {[]proto.Item{prompt, toolUse("t1"), toolRes("t1"), reply}, 0, true},
		"turn duration closes turn":                  {[]proto.Item{prompt, toolUse("t1"), turnDone}, 0, true},
		"mid-turn compact boundary after text":       {[]proto.Item{prompt, reply, compactBoundary}, 0, false},
		"mid-turn compact summary after text":        {[]proto.Item{prompt, reply, compactBoundary, compactSummary}, 0, false},
		"mid-turn compact then tool result":          {[]proto.Item{prompt, reply, compactBoundary, compactSummary, toolUse("s1"), toolRes("s1")}, 0, false},
		"mid-turn compact then final reply":          {[]proto.Item{prompt, reply, compactBoundary, compactSummary, toolUse("s1"), toolRes("s1"), reply}, 0, true},
		"post-turn compaction after turnDuration":    {[]proto.Item{prompt, reply, turnDone, compactBoundary}, 0, true},
		"wake after turnDuration then compact":       {[]proto.Item{prompt, reply, turnDone, wake, toolUse("t2"), compactBoundary}, 0, false},
	} {
		if got := RunPromptAnswered(tc.items, tc.start, testTurnDurationKind); got != tc.want {
			t.Errorf("%s: RunPromptAnswered = %v, want %v", name, got, tc.want)
		}
	}
}

func TestTailShowsMidTurnWork(t *testing.T) {
	reply := proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Done."}
	turnDone := proto.Item{ID: "td", Role: "system", Kind: testTurnDurationKind}
	toolUse := proto.Item{ID: "tu1", Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolUseID: "c1"}
	toolRes := proto.Item{ID: "tr1", Role: "user", Kind: proto.KindToolResult, ToolUseID: "c1", Text: "ok"}
	toolImgAssistant := proto.Item{ID: "ti1", Role: "assistant", Kind: proto.KindImage, ToolUseID: "c1"}
	toolImgUser := proto.Item{ID: "ti2", Role: "user", Kind: proto.KindImage, ToolUseID: "c1"}
	userUploadImg := proto.Item{ID: "ui1", Role: "user", Kind: proto.KindImage}
	thinking := proto.Item{ID: "th1", Role: "assistant", Kind: proto.KindThinking, Text: "..."}
	compactBoundary := proto.Item{ID: "cb", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice, Compact: &proto.Compact{Trigger: "auto"}}
	compactSummary := proto.Item{ID: "cs", Role: "system", Kind: proto.KindNotice, Text: transcript.CompactSummaryNotice}

	for name, tc := range map[string]struct {
		items []proto.Item
		want  bool
	}{
		"empty":                          {nil, false},
		"assistant reply":                {[]proto.Item{reply}, false},
		"turn duration":                  {[]proto.Item{reply, turnDone}, false},
		"pending tool use":               {[]proto.Item{toolUse}, true},
		"trailing thinking":              {[]proto.Item{thinking}, true},
		"trailing tool result":           {[]proto.Item{toolUse, toolRes}, true},
		"trailing assistant tool image":  {[]proto.Item{toolUse, toolRes, toolImgAssistant}, true},
		"trailing user tool image":       {[]proto.Item{toolUse, toolRes, toolImgUser}, true},
		"trailing plain user image":      {[]proto.Item{userUploadImg}, false},
		"mid-turn compact boundary":      {[]proto.Item{toolRes, compactBoundary}, true},
		"mid-turn compact summary":       {[]proto.Item{reply, compactBoundary, compactSummary}, true},
		"post-turn checkpoint notice":    {[]proto.Item{reply, turnDone, compactBoundary}, false},
		"post-turn boundary and summary": {[]proto.Item{reply, turnDone, compactBoundary, compactSummary}, false},
		"compaction notice alone":        {[]proto.Item{compactBoundary}, true},
	} {
		if got := TailShowsMidTurnWork(tc.items, testTurnDurationKind); got != tc.want {
			t.Errorf("%s: TailShowsMidTurnWork = %v, want %v", name, got, tc.want)
		}
	}
}

func TestSessionPredicates(t *testing.T) {
	if !SessionInProgress(proto.Session{Status: proto.StatusWorking}) {
		t.Fatal("StatusWorking must be in progress")
	}
	if !SessionInProgress(proto.Session{State: proto.StateWorking}) {
		t.Fatal("StateWorking must be in progress")
	}
	if !SessionInProgress(proto.Session{Starting: true}) {
		t.Fatal("Starting must be in progress")
	}
	if !SessionInProgress(proto.Session{Queued: []string{"follow-up"}}) {
		t.Fatal("Queued input must be in progress")
	}
	if !SessionInProgress(proto.Session{Status: proto.StatusDone, Compaction: &proto.Compaction{State: proto.CompactionRunning}}) {
		t.Fatal("CompactionRunning must be in progress even when StatusDone")
	}
	if SessionInProgress(proto.Session{Status: proto.StatusDone, Compaction: &proto.Compaction{State: proto.CompactionDone}}) {
		t.Fatal("CompactionDone with StatusDone must not be in progress")
	}
	if !SessionHardStopped(proto.Session{TurnError: "boom"}) {
		t.Fatal("TurnError must be hard stopped")
	}
	if !SessionHardStopped(proto.Session{Status: proto.StatusOffline}) {
		t.Fatal("StatusOffline must be hard stopped")
	}
	if !SessionHardStopped(proto.Session{Status: proto.StatusInterrupted}) {
		t.Fatal("StatusInterrupted must be hard stopped")
	}
	if SessionHardStopped(proto.Session{Status: proto.StatusDone}) {
		t.Fatal("StatusDone without error must not be hard stopped")
	}
}

func TestRunBackground(t *testing.T) {
	prompt := proto.Item{Role: "user", Kind: proto.KindText, Text: "prompt"}
	launched := func(id, text string) proto.Item {
		return proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: id, Text: text}
	}
	ended := func(id, status string) proto.Item {
		return proto.Item{Role: "system", Kind: proto.KindNotice, Task: &proto.TaskNote{Status: status, ToolUseID: id}}
	}
	agent := launched("a", "Async agent launched successfully.\nagentId: a1 (internal ID)")
	shell := launched("b", "Command running in background with ID: b1. Output is being written to: /tmp/b1")
	moved := launched("c", "Command was moved to the background (ID: c1) after 2m")
	monitor := launched("m", "Monitor started (task m1, expires in 30m unless stopped)")
	plain := launched("p", "ok")

	for name, tc := range map[string]struct {
		items []proto.Item
		start int
		want  int
	}{
		"invalid start":       {[]proto.Item{agent}, -1, 0},
		"none":                {[]proto.Item{prompt, plain}, 0, 0},
		"an async subagent":   {[]proto.Item{prompt, agent}, 0, 1},
		"commands":            {[]proto.Item{prompt, shell, moved}, 0, 2},
		"reported back":       {[]proto.Item{prompt, agent, shell, ended("a", "completed"), ended("b", "failed")}, 0, 0},
		"still running":       {[]proto.Item{prompt, agent, ended("a", "running")}, 0, 1},
		"a monitor is no end": {[]proto.Item{prompt, monitor}, 0, 0},
		"before the run":      {[]proto.Item{agent, prompt}, 1, 0},
	} {
		if got := RunBackground(tc.items, tc.start); got != tc.want {
			t.Errorf("%s: got %d, want %d", name, got, tc.want)
		}
	}
}

func TestNativeLoopStartIgnoresAutomatedMessageSourceItems(t *testing.T) {
	fire := proto.Item{ID: "fire-1", Role: "system", Kind: proto.KindNotice, Wake: true, NativeLoopID: "job-1"}
	reply := proto.Item{ID: "a-1", Role: "assistant", Kind: proto.KindText, Text: "noop"}
	end := proto.Item{ID: "end-1", Kind: testTurnDurationKind}

	persistedSupervision := prompts.MessageSourceText(
		"Please verify the remaining checks.",
		&proto.MessageSource{Kind: proto.SourceSupervision, ConversationID: "conv-sup"},
	)
	persistedConversation := prompts.MessageSourceText(
		"Relayed status note from another conversation.",
		&proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "conv-peer", Title: "Peer"},
	)
	persistedNotice := prompts.MessageSourceText(
		"Automated hub notice.",
		&proto.MessageSource{Kind: proto.SourceNotice, Title: "System"},
	)
	ownerPastedEnvelope := prompts.ProtectUserMessage(persistedSupervision)

	automatedCases := []struct {
		name string
		item proto.Item
	}{
		{
			name: "structured supervision source",
			item: proto.Item{
				ID: "u-sup", Role: "user", Kind: proto.KindText, Text: "Status check",
				Source: &proto.MessageSource{Kind: proto.SourceSupervision, ConversationID: "conv-sup"},
			},
		},
		{
			name: "structured conversation relay source",
			item: proto.Item{
				ID: "u-conv", Role: "user", Kind: proto.KindText, Text: "Relayed update",
				Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "conv-peer"},
			},
		},
		{
			name: "structured notice source",
			item: proto.Item{
				ID: "u-notice", Role: "user", Kind: proto.KindText, Text: "Background notice",
				Source: &proto.MessageSource{Kind: proto.SourceNotice, Title: "Notice"},
			},
		},
		{
			name: "persisted message-source supervision text without Source field",
			item: proto.Item{ID: "u-hist-sup", Role: "user", Kind: proto.KindText, Text: persistedSupervision},
		},
		{
			name: "persisted message-source conversation text without Source field",
			item: proto.Item{ID: "u-hist-conv", Role: "user", Kind: proto.KindText, Text: persistedConversation},
		},
		{
			name: "persisted message-source notice text without Source field",
			item: proto.Item{ID: "u-hist-notice", Role: "user", Kind: proto.KindText, Text: persistedNotice},
		},
	}

	for _, tc := range automatedCases {
		t.Run("ignores "+tc.name, func(t *testing.T) {
			got := NativeLoopStart([]proto.Item{fire, tc.item, reply, end})
			if got.NativeLoopID != fire.NativeLoopID || got.ID != fire.ID {
				t.Fatalf("NativeLoopStart superseded by %s: got %+v, want %+v", tc.name, got, fire)
			}
		})
	}

	supersedingCases := []struct {
		name  string
		items []proto.Item
	}{
		{
			name: "real owner text",
			items: []proto.Item{
				fire,
				{ID: "u-owner", Role: "user", Kind: proto.KindText, Text: "Actually stop and fix the tests."},
				reply, end,
			},
		},
		{
			name: "real owner text with ClientMsgID pasting message-source block",
			items: []proto.Item{
				fire,
				{ID: "u-app", Role: "user", Kind: proto.KindText, ClientMsgID: "msg-owner-1", Text: persistedSupervision},
				reply, end,
			},
		},
		{
			name: "owner-protected pasted message-source block",
			items: []proto.Item{
				fire,
				{ID: "u-prot", Role: "user", Kind: proto.KindText, Text: ownerPastedEnvelope},
				reply, end,
			},
		},
		{
			name: "other non-loop wake",
			items: []proto.Item{
				fire,
				{ID: "w-other", Role: "system", Kind: proto.KindNotice, Wake: true, Text: "background task completed"},
				reply, end,
			},
		},
		{
			name: "native loop in previous closed turn",
			items: []proto.Item{
				fire,
				reply,
				{ID: "end-prev", Kind: testTurnDurationKind},
				{ID: "u-next", Role: "user", Kind: proto.KindText, Text: persistedSupervision},
				reply,
				end,
			},
		},
	}

	for _, tc := range supersedingCases {
		t.Run("supersedes on "+tc.name, func(t *testing.T) {
			if got := NativeLoopStart(tc.items); got.NativeLoopID != "" {
				t.Fatalf("NativeLoopStart did not supersede on %s: got %+v", tc.name, got)
			}
		})
	}
}
