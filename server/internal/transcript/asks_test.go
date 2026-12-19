package transcript

import (
	"regexp"
	"strings"
	"testing"
)

func TestAskOf(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"closing question", "改好了，测试都过了。\n\n要不要我现在推到 beta？", "要不要我现在推到 beta？"},
		{"question then how to answer", "两个方案：\n\n1. 改 hub\n2. 改 node\n\n你选哪个？回复 1 或 2 即可。", "你选哪个？"},
		{"markdown and closers", "**要我顺便把 PR 也提了吗？**", "要我顺便把 PR 也提了吗？"},
		{"english", "Done. The build is green.\n\nShould I merge it now?", "Should I merge it now?"},
		{"saying without question mark", "已经写好草稿。你定一下用哪个方案，我再继续。", "你定一下用哪个方案，我再继续。"},
		{"let me know", "Both options are in the doc. Let me know which one you prefer.", "Let me know which one you prefer."},
		{"japanese", "修正しました。マージしてもいいですか", "マージしてもいいですか"},
		{"report only", "修好了，测试都过了。PR #12 已经提了。", ""},
		{"question answered by itself", "为什么会挂？因为缓存没清。\n\n清掉以后测试都过了。\n\n已经提交。", ""},
		{"question in code", "改完了。\n\n```go\nfmt.Println(\"ok?\")\n```\n\n都提交了。", ""},
		{"empty", "  \n", ""},
		{"emoji after question", "要发布吗？🚀", "要发布吗？"},
		{"tell me when", "权限开好以后跟我说一声，我把两个分支推上去。等的这段时间，我继续提 issue。", "权限开好以后跟我说一声，我把两个分支推上去。"},
		{"reply with a number", "8 款都在上面。\n\n你回我编号就行，也可以混搭。选定后，我按这套风格统一改一遍。", "选定后，我按这套风格统一改一遍。"},
		{"nothing to decide", "都合进去了，测试也过了。要不要再看一眼也行。没有需要你拍板的问题。", ""},
		{"optional chaining", "Fixed the `user?.name` crash, tests pass.", ""},
		{"query string", "PR: https://github.com/o/r/pull/9?w=1 is up.", ""},
		{"we need", "需要我们在下个版本再处理。", ""},
		{"logs tell us", "日志告诉我们是超时。", ""},
		{"if you want", "如果你想看细节，日志在 /tmp/x。", ""},
		{"whichever", "不管哪一个都能跑。", ""},
		{"particle without mark", "两处都改好了。要我顺便提 PR 吗", "要我顺便提 PR 吗"},
		{"why, a statement", "这就是之前失败的原因，也说明了为什么。", ""},
		{"still running, a statement", "CI 还在跑呢。", ""},
		{"code kept in the question", "Should I merge `feat/x` into `release-1.2`?", "Should I merge feat/x into release-1.2?"},
		{"question before nothing else", "要不要推到 beta？其他没有需要你决定的。", "要不要推到 beta？"},
		{"is-it statement", "我检查了是否有遗漏，没有。", ""},
	} {
		if got := AskOf(c.text); got != c.want {
			t.Errorf("%s: AskOf = %q, want %q", c.name, got, c.want)
		}
	}
}

// 要不要 and 是否… ask a yes-or-no question, but they also make an indirect one inside a statement that says who decides
// ("要不要返工，由负责人决定。": whether to redo it is the person in charge's call). Such a sentence waits on nobody here;
// one that leaves the choice to the user, hands it over in so many words, or puts a real question still asks (#22188).
func TestAskOfDecisionLeftToOthers(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		// Someone else decides, or it depends on something: a statement.
		{"person in charge decides", "它的独立验收判定是「不通过」，报告已经交给负责人。要不要返工，由负责人决定。", ""},
		{"comes down to data", "是否需要回滚，取决于明天的监控数据。", ""},
		{"handed to the maintainers", "要不要合并已经交给维护者决定。", ""},
		{"waits for the review", "要不要发版，等评审结论出来再决定。", ""},
		{"the agent decides", "要不要重跑，由我来判断。", ""},
		{"decider with spaces", "是否继续由 PM 拍板。", ""},
		{"whether alone comes down to data", "要不要取决于测试结果。", ""},
		// The user decides, or is asked outright: still a question.
		{"real question", "两个方案都整理好了。你要 A 还是 B？", "你要 A 还是 B？"},
		{"left to the user", "要不要返工，由你决定。", "要不要返工，由你决定。"},
		{"left to the user politely", "是否继续，由您来定夺。", "是否继续，由您来定夺。"},
		{"left to the owner", "要不要返工，由主人决定。", "要不要返工，由主人决定。"},
		{"handed to the user", "要不要上线，交给你们定。", "要不要上线，交给你们定。"},
		{"the user among others", "要不要返工，由负责人和你一起决定。", "要不要返工，由负责人和你一起决定。"},
		{"someone else, then the user", "要不要返工由负责人决定，你确认后我再提交。", "要不要返工由负责人决定，你确认后我再提交。"},
		{"because is no decider", "由于负责人已经决定暂停，要不要继续由你定。", "由于负责人已经决定暂停，要不要继续由你定。"},
		{"whether alone", "两处都改好了。要不要我顺便提 PR", "要不要我顺便提 PR"},
		// The decider is what the whether-word asks about: whether to wait, whether they should decide.
		{"whether to wait", "测试还在跑。要不要等明天再决定", "要不要等明天再决定"},
		{"whether they decide", "要不要由负责人来决定", "要不要由负责人来决定"},
		{"whether to hand it over", "报告写好了。要不要我们先交给负责人", "要不要我们先交给负责人"},
		{"whether, needed, to wait", "是否需要等评审结论出来再定", "是否需要等评审结论出来再定"},
		{"whether to agree they decide", "是否同意由负责人决定", "是否同意由负责人决定"},
		{"whether to keep waiting", "是否继续等评审结论出来再定", "是否继续等评审结论出来再定"},
		{"whether to keep waiting, 要不要", "要不要继续等明天再决定", "要不要继续等明天再决定"},
		{"question mark wins", "要不要先合并？负责人还没回。", "要不要先合并？"},
	} {
		if got := AskOf(c.text); got != c.want {
			t.Errorf("%s: AskOf = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAskOfClips(t *testing.T) {
	long := ""
	for range 200 {
		long += "长"
	}
	got := []rune(AskOf(long + "吗？"))
	if len(got) != askMost+1 || got[askMost] != '…' {
		t.Fatalf("not clipped to %d runes: %d", askMost, len(got))
	}
}

// The sayings are matched on every session of every list a manager publishes, and most replies hold none of them: each
// pattern keeps its gate (lazyre.NewGated), which turns such a reply away before the regexp engine walks every
// alternative at every position (BenchmarkAskOf, a reply that asks nothing: about 72 to 5 microseconds). A
// saying that may start with anything (a class, a repeat, (?i)) would drop the gate. The code-block and 吗 patterns
// are gated too: most replies hold neither, and a gated replacement gives such a text back without copying it.
func TestAskPatternsGated(t *testing.T) {
	for name, re := range map[string]interface{ Gated() bool }{"askPhrases": askPhrases, "askNone": askNone, "askInline": askInline, "askFence": askFence,
		"askParticle": askParticle, "askCourtesy": askCourtesy, "askWhether": askWhether, "askDecider": askDecider} {
		if !re.Gated() {
			t.Errorf("%s lost its gate: every match must start with a literal", name)
		}
	}
}

// A finished turn that closes on a courtesy line, or whose only question mark sits in quoted, heading, table or code text,
// waits on nobody; a closing question or hand-over that names a step or a choice still waits, courtesy or not (#4110).
func TestAskOfCourtesyAndMarkup(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		// Courtesy closers: not a question to the user.
		{"lmk questions", "Fixed the flaky test and pushed the branch. Let me know if you have any questions.", ""},
		{"lmk anything else", "The migration is in place.\n\nLet me know if you need anything else!", ""},
		{"lmk comes up", "Docs are updated. Please let me know if anything else comes up 🙂", ""},
		{"lmk helps", "Here is the summary of the three logs. Let me know if this helps.", ""},
		{"feel free", "All checks are green. Feel free to ask if anything is unclear.", ""},
		{"anything else", "Deployed to beta, all checks green. Anything else?", ""},
		{"anything else you'd like", "Done! Is there anything else you'd like me to look at?", ""},
		{"any questions", "That covers the three options. Any questions?", ""},
		{"explain more offer", "The cache was keyed on the wrong field. Would you like me to explain further?", ""},
		{"zh anything else", "已经修好，测试都过了。还有什么需要帮忙的吗？", ""},
		{"zh any issue", "PR 已经提了。有问题随时告诉我。", ""},
		{"zh if other needs", "文档已更新。如有其他需要，欢迎随时提出。", ""},
		{"zh questions?", "以上就是三个方案的对比。还有问题吗？", ""},
		{"zh explain offer", "原因是缓存键用错了字段。需要我详细解释一下吗？", ""},
		{"ja anything", "修正してテストも通りました。他に何かあれば教えてください。", ""},
		{"ja anything?", "デプロイしました。他に何かありますか？", ""},
		// Markup: its question marks are not the agent asking.
		{"quote", "You asked:\n\n> Why does the build fail on arm64?\n\nIt was a missing flag; fixed and pushed.", ""},
		{"quote last", "Summary of the thread is above, closing with the reviewer's words:\n\n> Is this safe to merge?", ""},
		{"heading", "## Why did it fail?\n\nThe cache was stale.\n\nCleared it.", ""},
		{"table", "Status:\n\n| Step | Done? |\n| --- | --- |\n| Build | yes |\n| Deployed? | yes |", ""},
		{"tilde fence", "Fixed.\n\n~~~sh\nread -p \"Continue? \" x\n~~~", ""},
		{"open fence", "Here is the patch:\n\n```js\nconst y = x ? a : b;\nif (ok) { ask(\"retry? \") }", ""},
		{"issue number line", "#12 合了吗？", "12 合了吗？"},
		// Real waits stay, with a courtesy line or markup around them.
		{"real then courtesy", "Two fixes are ready.\n\nShould I merge them now? Let me know if you have any questions.", "Should I merge them now?"},
		{"lmk names a step", "The branch is ready. Let me know if you want me to merge it.", "Let me know if you want me to merge it."},
		{"lmk which", "Both drafts are in the doc. Let me know which one you prefer.", "Let me know which one you prefer."},
		{"would you like an action", "Tests pass. Would you like me to deploy it to beta?", "Would you like me to deploy it to beta?"},
		{"anything else with a choice", "Anything else, or should I tag the release?", "Anything else, or should I tag the release?"},
		{"zh real then courtesy", "两个方案都写好了。你选哪个？有问题随时告诉我。", "你选哪个？"},
		{"zh deploy offer", "改好了。要不要我推到 beta？", "要不要我推到 beta？"},
		{"zh conditional step", "如果需要部署到 beta，请告诉我。", "如果需要部署到 beta，请告诉我。"},
		{"question after quote", "> Can we drop the old flag?\n\nYes, nothing reads it. Should I remove it in this PR?", "Should I remove it in this PR?"},
		{"question after table", "| Step | State |\n| --- | --- |\n| Build | ok |\n\nShip it to production?", "Ship it to production?"},
		{"question after closed fence", "```sh\nmake ship\n```\n\nRun it now?", "Run it now?"},
	} {
		if got := AskOf(c.text); got != c.want {
			t.Errorf("%s: AskOf = %q, want %q", c.name, got, c.want)
		}
	}
}

// cutListMark is the list-mark regexp it replaced, written out.
func TestCutListMarkMatchesRegexp(t *testing.T) {
	re := regexp.MustCompile(`^\s*(?:[-*+>#]+|\d+[.)、])\s*`)
	for _, line := range []string{"", "   ", "plain", "  plain ", "- item", "\t* item", "+item", "> quote", ">> - nested",
		"## Heading", "-", "1. one", "12) twelve", "3、三", "3。三", "42 is", "4.5 GB", "7.", " \r\f9.\tx", "— dash", "一、列表"} {
		if got, want := cutListMark(line), re.ReplaceAllString(line, ""); got != want {
			t.Errorf("cutListMark(%q) = %q, want %q", line, got, want)
		}
	}
}

// A reply without code blocks or markup is split into sentences without copying it, its lines or a list of all its
// sentences, and its sentences, which start with a capital but hold none of the sayings' words, are not lowered to be
// matched (MayMatchLowered): it allocates nothing. It was 16: two copies for each regexp and replacer pass, and the
// list's growth; then 3, a strings.ToLower of each sentence in the tail.
func TestAskOfAllocations(t *testing.T) {
	text := strings.Repeat("The tests pass and the branch is pushed. ", 6)
	if n := testing.AllocsPerRun(100, func() { AskOf(text) }); n > 0 {
		t.Fatalf("AskOf allocates %v times for a reply that asks nothing", n)
	}
}

// BenchmarkAskOf is a reply that reports and asks nothing, the usual last words of a session in a list.
func BenchmarkAskOf(b *testing.B) {
	text := strings.Repeat("The tests pass and the branch is pushed. ", 6)
	b.ReportAllocs()
	for b.Loop() {
		if AskOf(text) != "" {
			b.Fatal("asked")
		}
	}
}
