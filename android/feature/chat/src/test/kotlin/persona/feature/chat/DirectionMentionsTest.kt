package persona.feature.chat

import android.content.Context
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Direction
import persona.core.contracts.DirectionTree
import persona.core.contracts.ExternalDirection
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.DraftUploadState
import persona.core.contracts.api.SessionFileEntry

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class DirectionMentionsTest {
    private val res = ApplicationProvider.getApplicationContext<Context>().resources

    private val main = Session(machineId = "example-hub", sessionId = "main", title = "Assistant", assistant = true)
    private val release = Session(
        machineId = "example-hub",
        sessionId = "release-direction",
        title = "Release planning",
        assistant = true,
        lastText = "The preview is ready.",
    )
    private val review = Session(
        machineId = "example-hub",
        sessionId = "review-direction",
        title = "Review planning",
        assistant = true,
    )
    private val background = Session(
        machineId = "example-hub",
        sessionId = "bg-supervisor",
        title = "Background supervisor",
        assistant = true,
    )
    private val archived = Session(
        machineId = "example-hub",
        sessionId = "archived-direction",
        title = "Archived direction",
        assistant = true,
        archived = true,
    )
    private val trip = Session(
        machineId = "example-hub",
        sessionId = "trip",
        title = "Weekend trip",
        assistant = true,
    )
    private val agent = Session(
        machineId = "example-hub",
        sessionId = "weather-agent",
        title = "Weather app",
        cwd = "/w/weather",
        agent = "claude",
        assistant = false,
        updatedAt = "2026-12-10T10:00:00Z",
        lastText = "Tests are green.",
    )

    private val snapshot = AssistantSnapshot(
        mainSession = main.key,
        conversations = listOf(main, release, review, background, archived, trip),
        manager = "work",
        leaders = listOf(
            main.sessionId,
            release.sessionId,
            release.sessionId,
            review.sessionId,
            archived.sessionId,
            background.sessionId,
            "external-direction",
            "unlinked-direction",
        ),
        directionNames = mapOf(
            release.sessionId to "Release Review",
            review.sessionId to "设计评审", // i18n-ignore: synthetic fixture direction name
            "external-direction" to "External Review",
            "unlinked-direction" to "Unlinked",
        ),
        directionTree = DirectionTree(
            directions = listOf(
                Direction(id = release.sessionId, name = "Release Review"),
                Direction(id = review.sessionId, name = "设计评审"), // i18n-ignore: synthetic fixture direction name
                Direction(
                    id = "external-direction",
                    name = "External Review",
                    external = ExternalDirection(machineId = agent.machineId, sessionId = agent.sessionId),
                ),
                Direction(
                    id = "unlinked-direction",
                    name = "Unlinked",
                    external = ExternalDirection(),
                ),
            ),
        ),
        backgroundSupervisor = background.sessionId,
    )

    @Test
    fun projectsUnarchivedLinkedDirectionsAndOmitsCurrentConversation() {
        val fromMain = snapshot.directionMentions(
            liveSessions = listOf(agent, trip),
            current = main.key,
            untitled = "New Chat",
            expectedManager = "work",
        )
        assertEquals(listOf("release-direction", "review-direction", "external-direction"), fromMain.map { it.id })
        assertEquals(listOf("Release Review", "设计评审", "External Review"), fromMain.map { it.name })
        assertEquals("Release planning", fromMain[0].detail)
        assertEquals("release-direction", fromMain[0].conversationId)
        assertNull(fromMain[2].conversationId)
        assertEquals(agent.key, fromMain[2].target)
        assertEquals("Tests are green.", fromMain[2].lastText)

        // Current direction is omitted; other directions remain available.
        val fromRelease = snapshot.directionMentions(
            liveSessions = listOf(agent, trip),
            current = release.key,
            untitled = "New Chat",
            expectedManager = "work",
        )
        assertEquals(listOf("review-direction", "external-direction"), fromRelease.map { it.id })

        // Current linked Agent omits the external direction pointing at it.
        val fromLinkedAgent = snapshot.directionMentions(
            liveSessions = listOf(agent),
            current = agent.key,
            untitled = "New Chat",
            expectedManager = "work",
        )
        assertEquals(listOf("release-direction", "review-direction"), fromLinkedAgent.map { it.id })

        // Different manager receives no directions from this snapshot.
        assertEquals(
            emptyList<DirectionMention>(),
            snapshot.directionMentions(liveSessions = listOf(agent), current = main.key, expectedManager = "other"),
        )
        assertEquals(
            emptyList<DirectionMention>(),
            snapshot.directionMentionsForChat(
                chat = main.key,
                sessionManager = "other",
                machineManager = null,
                requestManager = "other",
                liveSessions = listOf(agent),
            ),
        )
    }

    @Test
    fun filtersByFriendlyNameTitleAndIdentifiersSeparatelyFromAgentSessions() {
        val directions = snapshot.directionMentions(liveSessions = listOf(agent, trip), current = main.key, expectedManager = "work")
        val source = ComposerMentions(
            files = emptyList(),
            cwd = "/w/assistant",
            sessions = listOf(release, review, trip, agent),
            except = main.key,
            folders = MentionFolders { _, _ -> emptyList() },
            directions = directions,
        )

        // Empty query shows Directions separately from the Agent session (ordinary Assistant chat "trip" is excluded).
        val allRows = mentionRows(source, "")
        assertEquals(
            listOf("direction:release-direction", "direction:review-direction", "direction:external-direction", "session:example-hub/weather-agent"),
            allRows.map { it.key },
        )

        // Case-insensitive English friendly name, Chinese friendly name, conversation title, and opaque IDs all match.
        assertEquals(listOf("direction:release-direction"), mentionRows(source, "rElEaSe").map { it.key })
        assertEquals(listOf("direction:review-direction"), mentionRows(source, "设计").map { it.key })
        assertEquals(listOf("direction:review-direction"), mentionRows(source, "review planning").map { it.key })
        assertEquals(listOf("direction:review-direction"), mentionRows(source, "review-direction").map { it.key })
        assertEquals(
            listOf("direction:external-direction"),
            mentionRows(source, "weather-agent").filterIsInstance<MentionRow.Direction>().map { it.key },
        )

        // Folder browsing hides directions and shows only directory entries.
        val browsing = mentionRows(source, "src/", listing = listOf(SessionFileEntry("Release.kt")))
        assertEquals(listOf("fs:src/Release.kt"), browsing.map { it.key })

        // Reference filters isolate files and sessions cleanly while keeping All and Other inclusive.
        assertTrue(source.forReference(ComposerReference.File).directions.isEmpty())
        assertTrue(source.forReference(ComposerReference.Session).directions.isEmpty())
        assertEquals(directions, source.forReference(ComposerReference.All).directions)
        assertEquals(directions, source.forReference(ComposerReference.Other).directions)
    }

    @Test
    fun directionAndOrdinaryAgentSessionKeepIndependentIdentitiesAndSerializeCorrectly() {
        val directions = snapshot.directionMentions(liveSessions = listOf(agent), current = main.key, expectedManager = "work")
        val releaseDir = directions.first { it.id == "release-direction" }
        val externalDir = directions.first { it.id == "external-direction" }

        val externalQuote = directionQuote(externalDir, res)
        val agentQuote = sessionQuote(agent, res)
        assertEquals(externalQuote.url, agentQuote.url)
        assertEquals("external-direction", externalQuote.directionId)
        assertNull(agentQuote.directionId)

        // Both coexist without overwriting each other, while duplicates of either are ignored.
        val starter = StarterMentions(mutableStateOf(emptyList()))
        starter.add(externalQuote)
        starter.add(externalQuote.copy(id = "dup-1"))
        starter.add(agentQuote)
        starter.add(agentQuote.copy(id = "dup-2"))
        assertEquals(2, starter.quotes.size)
        assertEquals(listOf("external-direction", null), starter.quotes.map { it.directionId })

        val chatContexts = withMention(withMention(withMention(emptyList(), externalQuote), agentQuote), externalQuote.copy(id = "dup-3"))
        assertEquals(2, chatContexts.size)

        // Assistant direction serialization carries direction_id, conversation_id, session_id, machine_id, manager, and excerpt.
        val releaseQuote = directionQuote(releaseDir, res)
        val xml = releaseQuote.xml()
        assertTrue(xml.startsWith("""<persona-context kind="context" title="Release Review" url="persona://session/example-hub/release-direction""""))
        assertTrue(xml.contains("""direction_id="release-direction""""))
        assertTrue(xml.contains("""conversation_id="release-direction""""))
        assertTrue(xml.contains("""machine_id="example-hub""""))
        assertTrue(xml.contains("""session_id="release-direction""""))
        assertTrue(xml.contains("""manager="work""""))
        assertTrue(xml.contains("Direction: Release Review"))
        assertTrue(xml.contains("Last said: The preview is ready."))

        // External direction omits conversation_id.
        val externalXml = externalQuote.xml()
        assertTrue(externalXml.contains("""direction_id="external-direction""""))
        assertFalse(externalXml.contains("conversation_id="))

        // History link resolves back to the referenced session/direction.
        assertEquals(
            ChatAppLink.Session("example-hub", "release-direction"),
            ChatLinks.appLink(releaseQuote.url),
        )
    }

    @Test
    fun textAndImageSendPreservesDirectionContextAndWebInlineAnchorsStripCleanly() {
        val directions = snapshot.directionMentions(liveSessions = listOf(agent), current = main.key, expectedManager = "work")
        val releaseQuote = directionQuote(directions.first { it.id == "release-direction" }, res)

        // Simulate a start-of-message direction mention combined with an attached screenshot.
        val composer = ChatComposerState().apply {
            photosOnlyText = "Please look at the image"
            value = TextFieldValue("Check this screenshot please.", TextRange(29))
            attachments = listOf(
                ComposerAttachment(
                    id = "img-1",
                    name = "preview.png",
                    uri = "content://example/preview.png",
                    image = true,
                    path = "/tmp/preview.png",
                    uploadState = DraftUploadState.Uploaded,
                ),
            )
        }
        val wire = linkMessage(composer.message(), listOf(releaseQuote), res)
        assertTrue(wire.contains("""direction_id="release-direction""""))
        assertTrue(wire.contains("<attached_images>"))
        assertTrue(wire.contains("/tmp/preview.png"))
        assertTrue(wire.contains("Check this screenshot please."))

        val model = messageModel(wire, user = true)
        assertEquals(1, model.contexts.size)
        assertTrue(model.contexts.single().isDirectionContext())
        assertEquals("Release Review", model.contexts.single().title)
        assertEquals(listOf("/tmp/preview.png"), model.images)
        assertEquals("Check this screenshot please.", model.plain)

        // Web-sent inline anchor trailer is stripped from message display and search fields.
        val webWire = releaseQuote.xml() + "\n\nRelease Review about this.\n\n<!-- persona-inline-v1 [[26,14,\"[\\\"context\\\",[\\\"release-direction\\\",\\\"persona://session/example-hub/release-direction\\\"]]\"]] -->"
        val webModel = messageModel(webWire, user = true)
        assertEquals("Release Review about this.", webModel.plain)
        assertEquals("Release Review about this.", ChatLinkContext.parse(webWire).second)
        val search = Item(id = "u1", seq = 1, role = "user", kind = "text", text = webWire).searchFields()
        assertTrue(search.contains("text" to "Release Review about this."))
        assertTrue(search.any { it.first == "quoted" && it.second.contains("The preview is ready.") })
        assertFalse(search.joinToString("\n") { it.second }.contains("direction_id"))
        assertFalse(search.joinToString("\n") { it.second }.contains("persona-inline-v1"))
    }
}
