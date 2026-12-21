package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SkillCatalogEntry

class SkillMentionsTest {
    private val review = SkillCatalogEntry(
        id = "opaque-a",
        name = "review",
        description = "Inspect security boundaries",
        source = "project · .",
    )

    @Test fun hasSlashSkillQueryRequiresNonBlankKeyword() {
        assertFalse(hasSlashSkillQuery(null))
        assertFalse(hasSlashSkillQuery(""))
        assertFalse(hasSlashSkillQuery("   "))
        assertTrue(hasSlashSkillQuery("r"))
        assertTrue(hasSlashSkillQuery(" review "))
    }

    @Test fun rankSlashSkillsOrdersExactThenPrefixThenContainsThenDescriptionAndIgnoresBareSlash() {
        val descOnly = SkillCatalogEntry("id-desc", "audit", "Run review checks", "user")
        val contains = SkillCatalogEntry("id-contains", "code-review", "Checks diffs", "user")
        val prefix = SkillCatalogEntry("id-prefix", "reviewer", "Second opinion", "project")
        val exact = SkillCatalogEntry("id-exact", "review", "Primary review", "project")
        val unrelated = SkillCatalogEntry("id-other", "deploy", "Ship builds", "user")
        val all = listOf(descOnly, contains, unrelated, prefix, exact)

        assertEquals(emptyList<SkillCatalogEntry>(), rankSlashSkills(all, ""))
        assertEquals(emptyList<SkillCatalogEntry>(), rankSlashSkills(all, "  "))
        assertEquals(
            listOf(exact, prefix, contains, descOnly),
            rankSlashSkills(all, "review"),
        )
        assertEquals(
            listOf(exact, prefix, contains, descOnly),
            rankSlashSkills(all, "REVIEW"),
        )
    }

    @Test fun matchingSkillsSearchesNameAndDescriptionAndPreservesDuplicateNamesWithDistinctIds() {
        val other = review.copy(id = "opaque-b", source = "user")
        assertEquals(listOf(review, other), matchingSkills(listOf(review, other), "SECURITY"))
        assertEquals(listOf(review, other), matchingSkills(listOf(review, other), ""))
        assertNotEquals(skillContext(review).skillRef, skillContext(other).skillRef)
    }

    @Test fun skillDraftAndSplitSkillDraftRoundTripWithoutInferringFromPlainAtText() {
        val selection = skillContext(review)
        val text = "Email me@example.com, literal @review and @src/file.ts"
        val saved = skillDraft(listOf(selection), text)
        val restored = splitSkillDraft(saved)

        assertEquals(text, restored.text)
        assertEquals(listOf(selection), restored.skills)
        assertEquals(saved, skillDraft(restored.skills, restored.text))
        assertEquals(SplitSkillDraft(text, emptyList()), splitSkillDraft(text))
        assertEquals(emptyList<SkillContextRef>(), splitSkillDraft("Quoted:\n${selection.toXml()}").skills)
        assertEquals(emptyList<SkillContextRef>(), splitSkillDraft("> ${selection.toXml()}").skills)

        val (contexts, plain) = parseContexts(saved)
        assertEquals("skill", contexts.single().kind)
        assertEquals(review.id, contexts.single().attributes["ref"])
        assertEquals(text, plain)
    }

    @Test fun skillDraftDeduplicatesRepeatedSkillIdsAndPreservesNonSkillContextBlocks() {
        val selection = skillContext(review)
        val deduped = skillDraft(listOf(selection, selection.copy()), "Check this")
        assertEquals(1, splitSkillDraft(deduped).skills.size)

        val fileBlock = "<persona-context kind=\"context\" title=\"file\" url=\"\">\n@src/main.ts\n</persona-context>"
        val combined = "$fileBlock\n$deduped"
        val split = splitSkillDraft(combined)
        assertEquals("$fileBlock\n\nCheck this", split.text)
        assertEquals(listOf(selection), split.skills)
        assertEquals("", skillDraft(emptyList(), ""))
    }

    @Test fun splitSkillDraftHandlesScheduledSeparatorAndDropsInternalSkillInstructions() {
        val selected = skillContext(review)
        val fileRef = SkillContextRef(
            id = "file:notes.txt",
            kind = "file",
            title = "Notes",
            url = "",
            text = "notes.txt",
            attrs = mapOf("path" to "notes.txt", "machine" to "test", "cwd" to "/work", "launcher" to "claude"),
        )
        val literalSkill = skillContext(review.copy(id = "literal")).toXml()
        val body = "$literalSkill\n\n  Keep this example verbatim.\n"
        for (separator in listOf("\n \n", "\n\t\n", " \t\r\n\t \r\n", "\n\n")) {
            val encoded = listOf(selected, fileRef).joinToString("\n") { it.toXml() } + separator + body
            val restored = splitSkillDraft(encoded, includeFiles = true)
            assertEquals(SplitSkillDraft(body, listOf(selected, fileRef)), restored)
        }

        val nbspBody = "\u00a0$literalSkill"
        assertEquals(
            SplitSkillDraft("\n$nbspBody", listOf(selected)),
            splitSkillDraft("${selected.toXml()}\n$nbspBody", includeFiles = true),
        )

        val ordinary = "<persona-context kind=\"context\" title=\"Note\" url=\"\">\nQuoted example\n</persona-context>"
        val rawOrdinary = "$ordinary\n \n$literalSkill"
        assertEquals(SplitSkillDraft(rawOrdinary, emptyList()), splitSkillDraft(rawOrdinary, includeFiles = true))

        val withInternal = "<persona-context kind=\"skill-instructions\" title=\"review\" url=\"\">\nSecret body\n</persona-context>\n\nHello"
        assertEquals(SplitSkillDraft("Hello", emptyList()), splitSkillDraft(withInternal))
    }

    @Test fun skillEditTextPreservesSkillContextsAndIgnoresOrdinaryQuotedContexts() {
        val selection = skillContext(review)
        val (contexts, plain) = parseContexts(skillDraft(listOf(selection), "Check this"))
        assertEquals(listOf(selection), splitSkillDraft(skillEditText(contexts, plain)).skills)
        assertEquals(
            "Ordinary",
            skillEditText(listOf(MessageContext("context", "@review", null, "@review")), "Ordinary"),
        )
    }

    @Test fun addAndRemoveSkillContextDeduplicateByOpaqueId() {
        val a = skillContext(review)
        val b = skillContext(review.copy(id = "opaque-b", source = "user"))
        val afterAdd = addSkillContext(addSkillContext(addSkillContext(emptyList(), a), a), b)
        assertEquals(listOf(a, b), afterAdd)
        assertEquals(listOf(b), removeSkillContext(afterAdd, a.id))
    }
}
