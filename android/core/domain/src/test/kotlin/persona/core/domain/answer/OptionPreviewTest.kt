package persona.core.domain.answer

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption

class OptionPreviewTest {
    @Test fun normalizeHandlesMissingBlankAndEmptyFencedPreviews() {
        assertNull(OptionPreview.normalize(null))
        assertNull(OptionPreview.normalize(""))
        assertNull(OptionPreview.normalize("   \n\t\r\n  "))
        assertNull(OptionPreview.normalize("```\n\n```"))
        assertNull(OptionPreview.normalize("```ts\n   \n```"))
        assertNull(OptionPreview.normalize("~~~\n\t\n~~~"))
    }

    @Test fun normalizePreservesIndentationStripsOuterBlankLinesAndUnwrapsSingleFence() {
        assertEquals(
            "  ● Parent 0/4\n    ● Child  done\n    ○ Other  not started",
            OptionPreview.normalize("\n\n  ● Parent 0/4\n    ● Child  done\n    ○ Other  not started\n  \n"),
        )
        assertEquals(
            "const limit = 4;\n  return limit;",
            OptionPreview.normalize("```ts\r\nconst limit = 4;\r\n  return limit;\r\n```\r\n"),
        )
        assertEquals(
            "key: value",
            OptionPreview.normalize("~~~\nkey: value\n~~~\n"),
        )
        val multiBlock = "```\na\n```\ntext\n```\nb\n```"
        assertEquals(multiBlock, OptionPreview.normalize(multiBlock))
    }

    @Test fun foldThresholdMatchesSixLineBoundary() {
        val sixLines = (1..6).joinToString("\n") { "line $it" }
        val sevenLines = (1..7).joinToString("\n") { "line $it" }
        assertFalse(OptionPreview.shouldFold("single line"))
        assertFalse(OptionPreview.shouldFold(sixLines))
        assertTrue(OptionPreview.shouldFold(sevenLines))
        assertEquals(sixLines, OptionPreview.collapsedText(sevenLines))
    }

    @Test fun previewBearingQuestionsBlockNotificationOneTapButAllowConversationAnswers() {
        val previewCard = Interaction(
            id = "q_preview",
            kind = "question",
            questions = listOf(
                Question(
                    question = "Which layout?",
                    options = listOf(
                        QuestionOption("Option A"),
                        QuestionOption("Option B"),
                        QuestionOption("Option C"),
                        QuestionOption("Option D", preview = "+--+\n|D |\n+--+"),
                    ),
                ),
            ),
        )
        assertTrue(previewCard.hasOptionPreview)

        val notifyContext = AnswerContext(entry = AnswerEntry.Notification, locked = false)
        assertFalse(
            AnswerBuilder.build(previewCard, AnswerAction.PickOption, AnswerDraft(optionIndex = 0), notifyContext).allowed,
        )

        val conversationResult = AnswerBuilder.build(
            previewCard,
            AnswerAction.PickOption,
            AnswerDraft(optionIndex = 3),
            AnswerContext(entry = AnswerEntry.Conversation),
        )
        assertTrue(conversationResult.allowed)
        assertEquals(mapOf("Which layout?" to "Option D"), conversationResult.resolution?.answers)

        val blankPreviewCard = previewCard.copy(
            questions = listOf(
                Question(
                    question = "Which layout?",
                    options = listOf(
                        QuestionOption("Option A", preview = "  \n  "),
                        QuestionOption("Option B", preview = "```\n\n```"),
                    ),
                ),
            ),
        )
        assertFalse(blankPreviewCard.hasOptionPreview)
        val notifyBlankResult = AnswerBuilder.build(
            blankPreviewCard,
            AnswerAction.PickOption,
            AnswerDraft(optionIndex = 0),
            notifyContext,
        )
        assertTrue(notifyBlankResult.allowed)
        assertNotNull(notifyBlankResult.resolution)
    }
}
