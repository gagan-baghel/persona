package persona.module.knowledge

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.TopicPoint
import persona.core.contracts.api.TopicSource
import java.time.LocalDate

class KnowledgeMapExportTest {
    private val mapWords = MapWords(
        knowledge = "Knowledge", byTopic = "by topic", other = "Other", otherBody = { "Points under $it" }, notRated = "Not rated",
        projects = "Projects", byStatus = "by status", active = "Active", done = "Done", paused = "Paused", summary = "Summary",
        goal = "Goal", role = "My role", latest = "Latest", notes = "Main chat notes", folders = "Code folders", chats = "Chats", people = "People",
    )

    private val enWords = MapExportWords(
        kindLabel = { kind ->
            when (kind) {
                PointKind.Concept -> "Concept"
                PointKind.Decision -> "Decision"
                PointKind.Practice -> "How to"
                PointKind.Pitfall -> "Pitfall"
                PointKind.Fact -> "Fact"
                PointKind.Question -> "Open question"
                PointKind.Plain -> "Point"
            }
        },
        reason = { "reason: $it" },
        cause = { "cause: $it" },
        sources = { "from $it" },
        confirmed = { "confirmed $it" },
        formatDay = { day ->
            when (day.trim()) {
                "2026-11-20" -> "Nov 20"
                "2025-05-04" -> "May 4, 2025"
                else -> day.trim()
            }
        },
    )

    private fun point(
        id: String,
        text: String,
        path: List<String>? = null,
        kind: String = "fact",
        why: String? = null,
        sources: List<TopicSource>? = null,
        confirmed: String? = null,
    ) = TopicPoint(id = id, path = path, kind = kind, text = text, why = why, sources = sources, confirmed = confirmed)

    private fun topic(
        id: String,
        name: String,
        points: List<TopicPoint>? = emptyList(),
        note: String? = null,
        links: List<KnowledgeEntry> = listOf(KnowledgeEntry("chats", "c1", "Seed swap chat")),
    ) = MapTopic(
        entry = KnowledgeEntry("topics", id, name, oneLine = note, extra = points?.size?.toString()),
        detail = points?.let { KnowledgeDetail("topics", id, "data/topics/$id", points = it, links = links) },
    )

    @Test
    fun writesTopicsSubtopicsAndPointsAsHeadingsAndBulletsWithKindReasonSourceAndDay() {
        val links = listOf(KnowledgeEntry("chats", "c1", "Seed swap chat"))
        val bedsNode = KnowledgeMap.topics(
            listOf(
                topic(
                    id = "beds",
                    name = "Beds",
                    points = listOf(
                        point("p1", "Four raised beds"),
                        point(
                            id = "p2",
                            text = "Sow after the last frost",
                            path = listOf("Sowing"),
                            kind = "practice",
                            why = "seedlings rot in cold soil",
                            sources = listOf(TopicSource("chats", "c1")),
                            confirmed = "2026-11-20",
                        ),
                        point("p3", "Peas go in first", path = listOf("Sowing", "Spring")),
                    ),
                    links = links,
                ),
            ),
            mapWords,
        ).kids.single().copy(kind = MapKind.Topic)

        val gardenNode = MapNode(
            id = "topic:garden",
            title = "Garden",
            kind = MapKind.Branch,
            tone = MapTone.Accent,
            body = "Plants and plots",
            kids = listOf(bedsNode),
        )
        val cookingNode = KnowledgeMap.topics(
            listOf(topic("cooking", "Cooking", listOf(point("p1", "Plan meals on Sunday")))),
            mapWords,
        ).kids.single()
        val root = MapNode(
            id = "root:topics",
            title = "Knowledge",
            kind = MapKind.Root,
            tone = MapTone.Accent,
            kids = listOf(gardenNode, cookingNode),
        )

        val md = topicTreeMarkdown(root, enWords)

        assertTrue(md.startsWith("# Knowledge\n"))
        assertTrue(
            md.contains(
                "## Garden\n\nPlants and plots\n\n### Beds\n\n- **Fact**: Four raised beds\n\n#### Sowing\n\n" +
                    "- **How to**: Sow after the last frost (reason: seedlings rot in cold soil; from Seed swap chat; confirmed Nov 20)",
            ),
        )
        assertTrue(md.contains("##### Spring\n\n- **Fact**: Peas go in first"))
        assertTrue(md.contains("## Cooking\n\n- **Fact**: Plan meals on Sunday"))
        assertTrue(md.endsWith("\n"))
        assertFalse(md.contains("\n\n\n"))
    }

    @Test
    fun holdsEveryPointOnceAndNeverEmitsCollapsedOtherBucket() {
        val many = (0 until 9).map { i -> point("l$i", "Loose $i") }
        val root = KnowledgeMap.topics(
            listOf(topic("t", "Topic", many + point("s", "In a subtopic", path = listOf("Sub")))),
            mapWords,
        )
        // Confirm the map actually folded the loose points under #other.
        assertTrue(root.kids.single().kids.any { it.id == "topic:t#other" })

        val md = topicTreeMarkdown(root, enWords)

        assertEquals(9, Regex("""Loose \d""").findAll(md).count())
        assertFalse(md.contains("Other"))
        assertTrue(md.contains("## Topic\n\n- **Fact**: Loose 0"))
        assertTrue(md.contains("### Sub\n\n- **Fact**: In a subtopic"))
    }

    @Test
    fun flattensWebStyleTildeOtherBucketToo() {
        val root = MapNode(
            id = "t:",
            title = "Knowledge",
            kind = MapKind.Root,
            tone = MapTone.Accent,
            kids = listOf(
                MapNode(
                    id = "t:main",
                    title = "Main",
                    kind = MapKind.Branch,
                    tone = MapTone.Accent,
                    kids = listOf(
                        MapNode(
                            id = "t:main/~other",
                            title = "Other",
                            kind = MapKind.Topic,
                            tone = MapTone.Accent,
                            kids = listOf(
                                MapNode("p1", "Loose point", MapKind.Point, MapTone.Accent, point = point("p1", "Loose point")),
                            ),
                        ),
                    ),
                ),
            ),
        )

        val md = topicTreeMarkdown(root, enWords)
        assertEquals("# Knowledge\n\n## Main\n\n- **Fact**: Loose point\n", md)
    }

    @Test
    fun formatsPitfallCauseUnknownKindMultiLineTextAndMissingOptionalFields() {
        val links = listOf(
            KnowledgeEntry("chats", "c1", "Weekly sync"),
            KnowledgeEntry("projects", "p1", "Garden App"),
        )
        val root = KnowledgeMap.topics(
            listOf(
                topic(
                    id = "ops",
                    name = "Ops & C# [v2]\nNotes",
                    points = listOf(
                        point(
                            id = "pit",
                            text = "Never force push\n  shared branches",
                            kind = "pitfall",
                            why = "Rewrites teammate\nhistory",
                            sources = listOf(
                                TopicSource("chats", "c1"),
                                TopicSource("chats", "c1"),
                                TopicSource("chats", "unlinked"),
                                TopicSource("projects", "p1"),
                            ),
                            confirmed = "2025-05-04",
                        ),
                        point(id = "plain", text = "Plain custom kind", kind = "future-kind"),
                    ),
                    links = links,
                ),
                topic(id = "empty", name = "No detail yet", points = null, note = "Pending read"),
            ),
            mapWords,
        )

        val md = topicTreeMarkdown(root, enWords)

        assertTrue(md.contains("## Ops & C# [v2] Notes\n\n"))
        assertTrue(
            md.contains(
                "- **Pitfall**: Never force push shared branches " +
                    "(cause: Rewrites teammate history; from Weekly sync, Garden App; confirmed May 4, 2025)",
            ),
        )
        assertTrue(md.contains("- **Point**: Plain custom kind\n"))
        assertTrue(md.contains("## No detail yet\n\nPending read\n"))
        assertFalse(md.contains("()"))
    }

    @Test
    fun usesBoldHeadingPastLevelSixAndHandlesEmptyTree() {
        val deepPoint = point("d1", "Deep leaf", path = listOf("L3", "L4", "L5", "L6", "L7", "L8"))
        val root = KnowledgeMap.topics(listOf(topic("t", "L2", listOf(deepPoint))), mapWords)
        val md = topicTreeMarkdown(root, enWords)

        assertTrue(md.contains("## L2\n"))
        assertTrue(md.contains("### L3\n"))
        assertTrue(md.contains("#### L4\n"))
        assertTrue(md.contains("##### L5\n"))
        assertTrue(md.contains("###### L6\n"))
        assertTrue(md.contains("**L7**\n\n**L8**\n\n- **Fact**: Deep leaf\n"))

        val emptyRoot = KnowledgeMap.topics(emptyList(), mapWords)
        assertEquals("# Knowledge\n", topicTreeMarkdown(emptyRoot, enWords))
    }

    @Test
    fun supportsLocalizedMetadataFormattingInChineseAndJapanese() {
        val zhWords = MapExportWords(
            kindLabel = { if (it == PointKind.Pitfall) "坑" else "做法" },
            reason = { "原因：$it" },
            cause = { "起因：$it" },
            sources = { "来自 $it" },
            confirmed = { "确认于 $it" },
            formatDay = { "11月20日" },
        )
        val jaWords = MapExportWords(
            kindLabel = { if (it == PointKind.Pitfall) "落とし穴" else "やり方" },
            reason = { "理由：$it" },
            cause = { "原因：$it" },
            sources = { "出典 $it" },
            confirmed = { "確認 $it" },
            formatDay = { "11月20日" },
        )
        val links = listOf(KnowledgeEntry("chats", "c1", "Design chat"))
        val root = KnowledgeMap.topics(
            listOf(
                topic(
                    id = "t",
                    name = "Topic",
                    points = listOf(
                        point(
                            id = "p1",
                            text = "Keep defaults simple",
                            kind = "practice",
                            why = "Easy to scan",
                            sources = listOf(TopicSource("chats", "c1")),
                            confirmed = "2026-11-20",
                        ),
                        point(id = "p2", text = "Avoid nesting", kind = "pitfall", why = "Hard to read"),
                    ),
                    links = links,
                ),
            ),
            mapWords,
        )

        val zhMd = topicTreeMarkdown(root, zhWords)
        assertTrue(zhMd.contains("- **做法**: Keep defaults simple (原因：Easy to scan; 来自 Design chat; 确认于 11月20日)"))
        assertTrue(zhMd.contains("- **坑**: Avoid nesting (起因：Hard to read)"))

        val jaMd = topicTreeMarkdown(root, jaWords)
        assertTrue(jaMd.contains("- **やり方**: Keep defaults simple (理由：Easy to scan; 出典 Design chat; 確認 11月20日)"))
        assertTrue(jaMd.contains("- **落とし穴**: Avoid nesting (原因：Hard to read)"))
    }

    @Test
    fun namesTheExportFileByLocalDateWithZeroPadding() {
        assertEquals("knowledge-topics-2026-12-05.md", topicTreeExportFileName(LocalDate.of(2026, 12, 5)))
        assertEquals("knowledge-topics-2026-01-09.md", topicTreeExportFileName(LocalDate.of(2026, 1, 9)))
    }
}
