package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// directLanguages are the caller-level golden languages: the owner's language by its own name, "" for Chinese.
var directLanguages = []struct{ name, lang string }{{"en", "English"}, {"zh-Hans", ""}, {"ja", "日本語"}}

func checkDirectGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("golden differs: %s\n--- got ---\n%s", path, got)
	}
}

func directClaudeMDFixture(lang, notes string) AssistantClaudeMD {
	return AssistantClaudeMD{
		Direct: true, Owner: "Alex", Language: lang, Notes: notes,
		StateDir: "/home/me/.persona", KnowledgeDir: "/home/me/.persona/data", ExtraDirs: []string{"/home/me/notes"},
		Machines: []AssistantMachine{
			{Name: "Hub", ID: "hub", Local: true},
			{Name: "Laptop", ID: "laptop", SSHHost: "laptop.local"},
			{Name: "Studio", ID: "studio", AgentsOnly: true},
		},
		// Ignored under Direct: none of these may bring back the standard instructions.
		PromptRuntimeSlim: true, WorkGuide: true, Autonomous: true, ModelLed: true, PhoneTools: true, LarkCLI: true,
		FullViewGuide: true, UrgentCall: &UrgentCall{Rules: []UrgentCallRule{{ID: "harm", Text: "someone may be hurt"}}},
	}
}

func TestDirectClaudeMDGoldens(t *testing.T) {
	for _, tc := range directLanguages {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderAssistantClaudeMD(directClaudeMDFixture(tc.lang, ""))
			nonClaude := directClaudeMDFixture(tc.lang, "")
			nonClaude.NonClaude = true
			if RenderAssistantClaudeMD(nonClaude) != got {
				t.Fatal("the direct instructions differ between runtimes")
			}
			checkDirectGolden(t, "direct_claude_md."+tc.name, got)
			if len(got) > 3*1024 {
				t.Fatalf("direct instructions without About me are %d bytes, over 3 KB", len(got))
			}
			for _, want := range []string{"Alex", "/home/me/.persona/data", "/home/me/notes", "`hub`", "laptop.local", "persona-work", "secret_run"} {
				if !strings.Contains(got, want) {
					t.Fatalf("direct instructions miss %q:\n%s", want, got)
				}
			}
			for _, standard := range []string{"lark-cli", "phone_*", "urgent", "persona-views"} {
				if strings.Contains(got, standard) {
					t.Fatalf("direct instructions carry the standard profile's %q:\n%s", standard, got)
				}
			}
		})
	}
}

func TestDirectClaudeMDKeepsAboutMeVerbatim(t *testing.T) {
	notes := "## Preferences\n- Reply in short bullets.\n- `code` stays as written: <b>not markup</b>."
	got := RenderAssistantClaudeMD(directClaudeMDFixture("", notes))
	if !strings.HasSuffix(got, "\n"+notes+"\n") {
		t.Fatalf("About me is not appended verbatim at the end:\n%s", got)
	}
	without := RenderAssistantClaudeMD(directClaudeMDFixture("", ""))
	if strings.Contains(without, "设置 › 助手 › 关于我") {
		t.Fatalf("an empty About me still renders its heading:\n%s", without)
	}
}

func TestStandardClaudeMDIgnoresTheDirectProfile(t *testing.T) {
	d := directClaudeMDFixture("", "notes")
	d.Direct = false
	got := RenderAssistantClaudeMD(d)
	if strings.Contains(got, "Persona 只负责把你和") || !strings.HasPrefix(got, "# Persona 助手") {
		t.Fatalf("the standard profile rendered the direct instructions:\n%.300s", got)
	}
}

func directSnapshotFixture() Snapshot {
	at := time.Date(2026, 12, 8, 21, 5, 0, 0, time.UTC)
	return Snapshot{
		Now: time.Date(2026, 12, 9, 9, 30, 0, 0, time.UTC), Zone: "Asia/Shanghai",
		SourceSyncHeading: "Sources to fix", SourceSync: []string{"Mail needs signing in again: Settings > Connectors"},
		Needs: []SnapshotAgent{{Label: "deploy-bot", Machine: "laptop", Session: "a1b2", Line: "asks for the 6-digit login code"}},
		Unread: []SnapshotAgent{
			{Label: "report", Machine: "hub", Session: "c3d4", Line: "finished"},
			{Label: "migrate", Machine: "hub", Session: "e5f6", Line: "pick A or B", AsksUser: true},
		},
		Awaiting:   []SnapshotAgent{{Label: "release", Machine: "studio", Session: "g7h8", Line: "ship today?"}},
		Asked:      []SnapshotAsked{{TodoID: "todo_1", Question: "Keep the old backups?", At: at}},
		Approvals:  []SnapshotApproval{{ID: "todo_2", Title: "Publish the site", Stage: "PR merged", Gate: "waiting to deploy"}},
		Plans:      []SnapshotPlan{{ID: "plan_1", At: at, Titles: []string{"Clean the inbox"}, Tasks: 1}},
		PlansTotal: 1,
		// The exceptions the standard snapshot asks to report: only the failed start, the held notification and the
		// missed runs show.
		Missed: []SnapshotMiss{{At: at, Label: "Nightly backup", Why: "disk full"}, {At: at, Label: "Weekly digest", Skipped: true}}, MissedTotal: 3,
		// Left to the tools under the direct profile.
		Machines:       []SnapshotMachine{{Name: "Hub", ID: "hub", Online: true}},
		Working:        []SnapshotAgent{{Label: "busy", Machine: "hub", Session: "i9j0"}},
		KB:             "KNOWLEDGE-DIGEST",
		Tasks:          []SnapshotTask{{ID: "todo_3", Title: "OPEN-TASK-ROW", State: "running"}},
		OpenTodos:      []SnapshotOpenTodo{{ID: "todo_4", Title: "OPEN-TODO-ROW"}, {ID: "todo_5", Title: "Rename the photos", Failed: true}},
		OpenTodosTotal: 2, OpenTodosLoaded: true,
		Unaccepted: []SnapshotAccept{{Title: "ACCEPTANCE-ROW", Verdict: "done", Since: at}}, UnacceptedTotal: 1,
		Followups: []SnapshotFollowup{{At: at, Label: "FOLLOWUP-ROW"}}, FollowupsTotal: 1,
		Notified:         []SnapshotNotified{{At: at, Level: "P1", Title: "NOTIFIED-ROW"}, {At: at, Level: "P0", Title: "Disk is almost full", Held: true}},
		NotifiedTotal:    2,
		FollowingEnabled: true, PhoneOnline: true, Apps: []SnapshotApp{{Platform: "ios", Version: "1.0"}},
	}
}

func TestSnapshotDirectGoldens(t *testing.T) {
	for _, tc := range directLanguages {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderSnapshotDirect(directSnapshotFixture(), tc.lang)
			checkDirectGolden(t, "snapshot_direct."+tc.name, got)
			for _, want := range []string{"Asia/Shanghai", "Mail needs signing in again", "6-digit login code", "pick A or B",
				"ship today?", "Keep the old backups?", "Publish the site", "Clean the inbox", `"Rename the photos" (todo_5)`,
				"Nightly backup", "disk full", "Weekly digest", "3", `P0 "Disk is almost full"`} {
				if !strings.Contains(got, want) {
					t.Fatalf("direct snapshot misses %q:\n%s", want, got)
				}
			}
			for _, left := range []string{"KNOWLEDGE-DIGEST", "OPEN-TASK-ROW", "OPEN-TODO-ROW", "ACCEPTANCE-ROW", "FOLLOWUP-ROW",
				"NOTIFIED-ROW", "busy", "c3d4", "iPhone"} {
				if strings.Contains(got, left) {
					t.Fatalf("direct snapshot keeps %q, which the tools answer:\n%s", left, got)
				}
			}
			if full := RenderSnapshot(directSnapshotFixture()); len(got) >= len(full) {
				t.Fatalf("direct snapshot (%d bytes) is not smaller than the standard one (%d bytes)", len(got), len(full))
			}
		})
	}
}

func TestSnapshotDirectWithNothingWaiting(t *testing.T) {
	got := RenderSnapshotDirect(Snapshot{Now: time.Date(2026, 12, 9, 9, 30, 0, 0, time.UTC), Zone: "UTC"}, "English")
	if want := "- Now: 2026-12-09 Wed 09:30 (UTC)\n- Everything else (tasks, acceptance, follow-ups, knowledge, Agents, computers): query the tools when you need it."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// directExceptionLabels start the lines the exceptions add, in each golden language.
var directExceptionLabels = []string{
	"- Tasks whose Agent did not start", "- Scheduled runs that did not succeed", "- Notifications quiet mode held back",
	"- 没开起来、还在等用户的任务", "- 没成功的定时任务", "- 被静音没响的通知",
	"- Agent が起動せずユーザー待ちのタスク", "- 昨日 18:00 以降に成功しなかった定期タスク", "- サイレントで鳴らなかった通知",
}

// Without an exception the direct snapshot is byte for byte what it was before the exception lines existed: the
// golden with those lines taken out. A notification that rang and a to-do that started add nothing.
func TestSnapshotDirectExceptionsOnlyWhenPresent(t *testing.T) {
	for _, tc := range directLanguages {
		t.Run(tc.name, func(t *testing.T) {
			s := directSnapshotFixture()
			s.Missed, s.MissedTotal = nil, 0
			s.OpenTodos = s.OpenTodos[:1]
			s.Notified = s.Notified[:1]
			got := RenderSnapshotDirect(s, tc.lang)
			want, err := os.ReadFile(filepath.Join("testdata", "snapshot_direct."+tc.name+".golden"))
			if err != nil {
				t.Fatal(err)
			}
			var kept []string
			removed := 0
			for l := range strings.SplitSeq(string(want), "\n") {
				if slicesContainsPrefix(directExceptionLabels, l) {
					removed++
					continue
				}
				kept = append(kept, l)
			}
			if removed != 3 {
				t.Fatalf("the golden has %d exception lines, want 3", removed)
			}
			if got != strings.Join(kept, "\n") {
				t.Fatalf("without exceptions the direct snapshot changed:\n%s", got)
			}
		})
	}
}

func slicesContainsPrefix(prefixes []string, line string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

func TestContextDirectGoldens(t *testing.T) {
	snapshot := RenderSnapshotDirect(directSnapshotFixture(), "")
	for _, tc := range directLanguages {
		t.Run(tc.name, func(t *testing.T) {
			c := AssistantContext{Direct: true, Main: true, Language: tc.lang, Owner: "Alex", Snapshot: snapshot, Autonomous: true,
				ModelLed: true, Directions: []ContextDirection{{ID: "lead-1", Name: "Research"}}}
			got := RenderAssistantContext(c)
			checkDirectGolden(t, "context_direct."+tc.name, got)
			if strings.Contains(got, "lead-1") || strings.Contains(got, "Autonomous tier active") {
				t.Fatalf("direct context keeps standard instructions:\n%s", got)
			}
			c.Direct = false
			if standard := RenderAssistantContext(c); !strings.Contains(standard, "lead-1") {
				t.Fatalf("the standard context lost its directions:\n%s", standard)
			}
		})
	}
}

// A direction leader under the direct prompt profile gets the direct context: its role line (with the direction's name and
// its project's status), the direct snapshot, nothing of the main conversation's directions and no tier line. The
// standard leader context is unchanged.
func TestContextDirectLeaderGoldens(t *testing.T) {
	snapshot := RenderSnapshotDirect(directSnapshotFixture(), "")
	for _, tc := range directLanguages {
		t.Run(tc.name, func(t *testing.T) {
			c := AssistantContext{Direct: true, Leader: true, Language: tc.lang, Owner: "Alex", Snapshot: snapshot, Autonomous: true,
				LeaderName: "Research", LeaderStatus: "Beta out on Android"}
			got := RenderAssistantContext(c)
			checkDirectGolden(t, "context_direct_leader."+tc.name, got)
			for _, want := range []string{"leader", "Research", "Beta out on Android", "needs_user", snapshot} {
				if !strings.Contains(got, want) {
					t.Fatalf("direct leader context misses %q:\n%s", want, got)
				}
			}
			if strings.Contains(got, "Autonomous tier active") || strings.Contains(got, "主对话**") {
				t.Fatalf("direct leader context keeps standard lines:\n%s", got)
			}
			c.Direct = false
			standard := RenderAssistantContext(c)
			if !strings.HasPrefix(standard, "**这是 leader 对话**（主管，方向「Research」）") || !strings.Contains(standard, "Autonomous tier active") {
				t.Fatalf("the standard leader context changed:\n%s", standard)
			}
		})
	}
}

func TestSupervisionPointerReplacesOnlyTheDirectMainPolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    SupervisionParts
	}{
		{"guided", SupervisionParts{Main: true, StartRemedies: true}},
		{"autonomous", SupervisionParts{Main: true, StartRemedies: true, ModelLed: true, Autonomous: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := RenderSupervisionInstructionsFor(tc.p)
			direct := tc.p
			direct.Direct = true
			pointer := RenderSupervisionInstructionsFor(direct)
			if pointer != RenderSupervisionPointer(tc.p) {
				t.Fatal("a direct policy is not the pointer")
			}
			if n := utf8.RuneCountInString(pointer); n > 600 {
				t.Fatalf("pointer is %d characters, over 600:\n%s", n, pointer)
			}
			for _, want := range []string{SupervisionReferenceFile, "`task_review`", "`supervision_finish`", `visibility="silent"`} {
				if !strings.Contains(pointer, want) {
					t.Fatalf("pointer misses %q:\n%s", want, pointer)
				}
			}
			if RenderSupervisionReference(direct) != full || RenderSupervisionReference(tc.p) != full {
				t.Fatal("the reference file is not the complete policy the standard profile renders")
			}
			if len(pointer)*4 > len(full) {
				t.Fatalf("pointer (%d bytes) is not much shorter than the policy (%d bytes)", len(pointer), len(full))
			}
		})
	}
}

func TestSupervisionPointerInlineOmitsReferenceFile(t *testing.T) {
	for _, autonomous := range []bool{false, true} {
		p := SupervisionParts{Main: true, Autonomous: autonomous}
		filePtr := RenderSupervisionPointer(p)
		inlinePtr := RenderSupervisionPointerInline(p)
		if strings.Contains(inlinePtr, SupervisionReferenceFile) {
			t.Fatalf("inline pointer (autonomous=%v) must not mention %s:\n%s", autonomous, SupervisionReferenceFile, inlinePtr)
		}
		if strings.Contains(inlinePtr, "working directory") {
			t.Fatalf("inline pointer (autonomous=%v) must not tell the model to read from its working directory:\n%s", autonomous, inlinePtr)
		}
		for _, want := range []string{"`task_review`", "`supervision_finish`", `visibility="silent"`, "closing sentence", "empty"} {
			if !strings.Contains(inlinePtr, want) {
				t.Fatalf("inline pointer (autonomous=%v) misses %q:\n%s", autonomous, want, inlinePtr)
			}
		}
		if gotAuto, ok := MatchSupervisionPointer(filePtr); !ok || gotAuto != autonomous {
			t.Fatalf("MatchSupervisionPointer(filePtr autonomous=%v) = (%v, %v)", autonomous, gotAuto, ok)
		}
		if _, ok := MatchSupervisionPointer(inlinePtr); ok {
			t.Fatalf("MatchSupervisionPointer unexpectedly matched inline pointer:\n%s", inlinePtr)
		}
	}
}

func TestContextSpaceSupervisors(t *testing.T) {
	for _, lang := range directLanguages {
		for _, direct := range []bool{false, true} {
			c := AssistantContext{Main: true, Direct: direct, Language: lang.lang, SpaceSupervisors: []BriefLeader{{ID: "lead-space", Name: "Sample", SpaceSlug: "space-alpha", Open: 2, Waiting: 1, Doing: "Review changes"}}}
			got := RenderAssistantContext(c)
			for _, part := range []string{"lead-space", "space_slug=space-alpha", "open=2", "waiting=1", "Review changes"} {
				if !strings.Contains(got, part) {
					t.Errorf("%s direct=%v missing %s in %q", lang.name, direct, part, got)
				}
			}
			c.Main = false
			if got := RenderAssistantContext(c); strings.Contains(got, "space-alpha") {
				t.Error("main snapshot escaped its audience")
			}
		}
	}
}
