package persona.core.domain.views

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

// Cards read and checked as CheckAssistantView does (sdk/go/wire/assistantview.go), with the shared examples.
class AssistantCardsTest {
    private fun example(name: String): String =
        generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir")).absoluteFile) { it.parentFile }
            .map { File(it, "schema/extension/examples/assistant/$name.json") }.first { it.exists() }.readText()

    private fun progressGolden(lang: String): String =
        generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir")).absoluteFile) { it.parentFile }
            .map { File(it, "server/internal/assistant/ownerwords/progress/testdata/cards/progress_card.$lang.golden") }.first { it.exists() }.readText()

    @Test fun everySharedExampleReads() {
        for (name in listOf("decision", "compare", "progress", "progress-updated", "form", "chart", "html")) {
            assertNotNull(name, AssistantCards.parse(example(name)))
        }
        val decision = AssistantCards.parse(example("decision"))!!
        assertEquals("选 B：队列去重", decision.actions.getValue("choose-b").reply)
        assertEquals(3, decision.root.sections.single().items.size)
        val form = AssistantCards.parse(example("form"))!!
        assertEquals(listOf("task", "priority", "notify"), form.fields(form.actions.getValue("submit")))
        val html = AssistantCards.parse(example("html"))!!.html.single()
        assertEquals("guide", html.key)
        assertEquals(320, html.height)
    }

    /** Share as a picture draws every example but the HTML page, which only runs live (#7261). */
    @Test fun whatAPictureDraws() {
        for (name in listOf("decision", "compare", "progress", "progress-updated", "form", "chart")) {
            assertTrue(name, AssistantCards.parse(example(name))!!.drawsInPicture)
        }
        assertTrue(!AssistantCards.parse(example("html"))!!.drawsInPicture)
    }

    @Test fun pagesAndOneComponent() {
        val card = AssistantCards.parse("""{"fallback":"f","sections":[{"items":[
            {"type":"row","title":"详情","action":{"id":"more","push":{"page":"detail"}}}]}],
            "pages":{"detail":{"title":"详情","sections":[{"items":[{"type":"button","title":"返回","action":{"id":"back","pop":true}},
            {"type":"button","title":"打开","action":{"id":"o","open":"persona://session/m1/s1"}}]}]}}}""")!!
        assertEquals("detail", card.actions.getValue("more").push)
        assertEquals("detail", card.actions.getValue("back").page)
        assertEquals("详情", card.page("detail")!!.title)
        val one = AssistantCards.parse("""{"type":"metric","label":"完成","value":"3","fallback":"完成 3"}""")!!
        assertEquals("metric", one.root.sections.single().items.single().type)
    }

    // The fields each action sends, as the hub's viewReplyMessage takes them: a submit must carry the search and filter.
    @Test fun searchAndFilterGoWithTheirActions() {
        val card = AssistantCards.parse("""{"fallback":"f","search":{"placeholder":"搜","value":"周","action":{"id":"find","reply":"按这个搜"}},
            "filter":{"name":"folder","choices":[{"value":"all"},{"value":"work"}],"value":"work","action":{"id":"pick","reply":"换文件夹"}},
            "sections":[{"items":[{"type":"field","name":"note","label":"备注","kind":"text"},
            {"type":"button","title":"提交","action":{"id":"go","reply":"就这样","submit":true}},
            {"type":"row","title":"选这个","action":{"id":"one","reply":"选这个"}}],
            "more":{"title":"再来一批","action":{"id":"more","reply":"再来一批"}}}]}""")!!
        fun fields(id: String) = card.fields(card.actions.getValue(id)).sorted()
        assertEquals(listOf("folder", "note", "q"), fields("go"))
        assertEquals(listOf("q"), fields("find"))
        assertEquals(listOf("folder", "q"), fields("pick"))
        assertEquals(emptyList<String>(), fields("one"))
        assertEquals(emptyList<String>(), fields("more"))
        assertEquals(mapOf("q" to "周", "folder" to "work"), card.searchValues(card.root))
    }

    @Test fun whatIsRefused() {
        val refused = mapOf(
            "no fallback" to """{"sections":[]}""",
            "blank fallback" to """{"fallback":" ","sections":[]}""",
            "two ways" to """{"fallback":"f","sections":[{"items":[{"type":"button","title":"x","action":{"id":"a","reply":"r","pop":true}}]}]}""",
            "no way" to """{"fallback":"f","sections":[{"items":[{"type":"button","title":"x","action":{"id":"a"}}]}]}""",
            "submit without reply" to """{"fallback":"f","sections":[{"items":[{"type":"button","title":"x","action":{"id":"a","pop":true,"submit":true}}]}]}""",
            "repeated id" to """{"fallback":"f","sections":[{"items":[{"type":"row","title":"x","action":{"id":"a","reply":"r"}},{"type":"row","title":"y","action":{"id":"a","reply":"s"}}]}]}""",
            "missing page" to """{"fallback":"f","sections":[{"items":[{"type":"row","title":"x","action":{"id":"a","push":{"page":"nope"}}}]}]}""",
            "extension push" to """{"fallback":"f","sections":[{"items":[{"type":"row","title":"x","action":{"id":"a","push":{"ui":"other"}}}]}]}""",
            "nested pages" to """{"fallback":"f","sections":[],"pages":{"p":{"sections":[],"pages":{"q":{"sections":[]}}}}}""",
            "bad page name" to """{"fallback":"f","sections":[],"pages":{"a b":{"sections":[]}}}""",
            "a secret" to """{"fallback":"f","sections":[{"items":[{"type":"field","name":"p","label":"密码","kind":"secret"}]}]}""",
            "bad open" to """{"fallback":"f","sections":[{"items":[{"type":"row","title":"x","action":{"id":"a","open":"http://example.com"}}]}]}""",
            "too deep" to "{\"fallback\":\"f\",\"x\":" + "[".repeat(40) + "]".repeat(40) + "}",
            "not JSON" to "invalid",
        )
        for ((why, raw) in refused) assertNull(why, AssistantCards.parse(raw))
        assertNull("too large", AssistantCards.parse("""{"fallback":"${"x".repeat(AssistantCards.MostBytes)}","sections":[]}"""))
    }

    @Test fun openTargets() {
        assertEquals(AssistantOpenTarget.Web("https://example.com/a?b=1"), AssistantOpen.target("https://example.com/a?b=1"))
        assertEquals(AssistantOpenTarget.Session("mac", "s 1"), AssistantOpen.target("persona://session/mac/s%201"))
        assertEquals(AssistantOpenTarget.Session("mac", "s1"), AssistantOpen.target("persona://session/mac/s1"))
        assertEquals(AssistantOpenTarget.Task("t1"), AssistantOpen.target("persona://task/t1"))
        assertEquals(AssistantOpenTarget.Knowledge("people/a.md"), AssistantOpen.target("persona://kb/people/a.md"))
        assertEquals(AssistantOpenTarget.File("mac", "/tmp/a b.txt"), AssistantOpen.target("persona://file/mac/%2Ftmp%2Fa%20b.txt"))
        assertEquals(AssistantOpenTarget.Knowledge("docs"), AssistantOpen.target("persona://kb/docs"))
        assertEquals(4096, AssistantOpen.MaxUrlLength)
        assertEquals(2048, AssistantOpen.HtmlMaxUrlLength)
        val exactCap = "https://example.com/" + "a".repeat(AssistantOpen.MaxUrlLength - "https://example.com/".length)
        assertEquals(AssistantOpenTarget.Web(exactCap), AssistantOpen.target(exactCap))
        val refused = listOf("", "http://example.com", "https://user:pw@example.com", "javascript:alert(1)", "file:///etc/passwd",
            "content://media/external/images/media/1", "tel:10086", "mailto:user@example.com", "data:text/html,<script>alert(1)</script>",
            "blob:https://example.com/1", "about:blank", "customscheme://open/now",
            "https://example.com/%ZZ", "https://example.com/%0A", "https://example.com/%0D", "https://example.com/%00",
            "https://example.com/%7F", "https://example.com/%C2%85", exactCap + "x",
            "persona://kb/../secret", "persona://kb/a/%2E%2E/b", "persona://session/m", "persona://session/m/s/x", "persona://task/a%2Fb",
            "persona://task/t?x=1", "persona://task/t#x", "persona://task/%zz", "persona://pair/x", "persona://settings/hub", "persona://file/m/relative",
            "persona://task/a\u0001", "persona://task/a\\b", "intent://x", "persona://task/%C3%28", "persona://task/+%2b")
        for (url in refused.dropLast(1)) assertNull(url, AssistantOpen.target(url))
        // A plus stays a plus; only percent escapes are undone.
        assertEquals(AssistantOpenTarget.Task("++"), AssistantOpen.target("persona://task/+%2b"))
        assertTrue(AssistantOpen.target("https://example.com") is AssistantOpenTarget.Web)
        assertTrue(AssistantOpen.target("HTTPS://example.com/path") is AssistantOpenTarget.Web)
        assertEquals(AssistantOpenTarget.Task("t1"), AssistantOpen.target("PERSONA://TASK/t1"))
    }

    @Test fun progressCardGoldensAndRowMenuActionsParse() {
        for (lang in listOf("en", "zh-Hans", "ja")) {
            val card = AssistantCards.parse(progressGolden(lang))
            assertNotNull("progress_card.$lang.golden", card)
            val sort = card!!.actions.getValue("sort")
            assertNull(sort.page)
            assertTrue(sort.answers)
            val apply = card.actions.getValue("apply")
            assertEquals("confirm", apply.page)
            assertTrue(apply.submit)
            val confirmSection = card.root.sections.first { it.key == "confirm" }
            assertEquals(5, confirmSection.items.size)
        }

        val withRecord = AssistantCards.parse(
            """{"title":"How your matters stand","fallback":"Summary","sections":[{"key":"confirm","items":[
                {"type":"loading","title":"Persona is sorting these 3; see the chat"},
                {"type":"row","title":"Persona sorted 2","action":{"id":"open-rec","push":{"page":"sort_record"}}}]}],
                "pages":{"sort_record":{"title":"Persona sorted","sections":[{"items":[
                    {"type":"row","title":"Book a dentist appointment","subtitle":"Created task","action":{"id":"t1","open":"persona://task/todo_1"},
                        "actions":[{"title":"Undo","action":{"id":"undo:r1","reply":"Undo Book a dentist appointment","confirm":"The task is closed."}}]},
                    {"type":"row","title":"Skip this","subtitle":"Not a task",
                        "actions":[{"title":"Undo","action":{"id":"undo:r2","reply":"Undo Skip this"}}]}]}]}}}"""
        )!!
        assertEquals("loading", withRecord.root.sections.single().items.first().type)
        val undo1 = withRecord.actions.getValue("undo:r1")
        assertEquals("sort_record", undo1.page)
        assertEquals("Undo Book a dentist appointment", undo1.reply)
        assertEquals("The task is closed.", undo1.confirm)
        val undo2 = withRecord.actions.getValue("undo:r2")
        assertEquals("sort_record", undo2.page)
        assertEquals("Undo Skip this", undo2.reply)
        assertNull(undo2.confirm)

        // Duplicate action id in a row's menu is still rejected.
        assertNull(
            AssistantCards.parse(
                """{"fallback":"f","sections":[{"items":[
                    {"type":"row","title":"A","action":{"id":"dup","open":"persona://task/t1"},
                        "actions":[{"title":"Undo","action":{"id":"dup","reply":"Undo"}}]}]}]}"""
            )
        )
    }
}
