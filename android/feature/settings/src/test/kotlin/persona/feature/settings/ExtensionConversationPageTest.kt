package persona.feature.settings

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.contracts.generated.ExtensionConversationIntent
import persona.core.contracts.generated.ExtensionConversationScopeID
import persona.core.contracts.generated.ExtensionWorkspaceContextRef
import persona.core.contracts.generated.ExtensionWorkspaceObjectRef
import persona.core.contracts.generated.ExtensionWorkspacePresentation
import persona.core.contracts.generated.ExtensionWorkspacePromptID

internal class RecordingConversationHost : ExtensionConversationHost {
    override var presentations: Set<ExtensionWorkspacePresentation> = setOf(ExtensionWorkspacePresentation.Sheet)
    val visits = mutableListOf<ExtensionConversationVisit>()
    val closed = mutableListOf<ExtensionConversationVisit>()
    var enabled = true
    var verify: suspend (ExtensionConversationVisit) -> SessionKey? = { null }
    override fun available(origin: ExtensionConversationOrigin) = enabled
    override fun open(visit: ExtensionConversationVisit) = visits.add(visit)
    override fun close(visit: ExtensionConversationVisit) { closed.add(visit) }
    override suspend fun verifiedSession(visit: ExtensionConversationVisit) = verify(visit)

    fun page(origin: ExtensionConversationOrigin = ExtensionConversationOrigin("owner", "manager-a", "example", "home"),
             current: () -> Boolean = { true }, navigate: suspend (ExtensionConversationVisit, SessionKey) -> Boolean = { _, _ -> false }) =
        ExtensionConversationPage(origin, this, current, navigate).also { it.show(true) }
}

class ExtensionConversationPageTest {
    private val host = RecordingConversationHost()
    private val page = host.page()
    private val intent = ExtensionConversationIntent(ExtensionConversationScopeID("item"), ExtensionWorkspaceObjectRef("obj_1234"))
    private fun open(next: ExtensionConversationIntent = intent): ExtensionConversationVisit {
        assertTrue(page.present(page.request(), next))
        return host.visits.last()
    }

    @Test fun focusAndReopeningKeepTheDraftButScopeObjectAndVisibilityBoundIt() {
        val first = open()
        first.draft = "editing"
        first.dismiss()
        val focused = open(intent.copy(contextRef = ExtensionWorkspaceContextRef("ctx_aabb"), promptId = ExtensionWorkspacePromptID("help")))
        first.draft = "stale"
        first.dismiss()
        assertTrue(focused.isCurrent())
        assertEquals("editing", focused.draft)
        val other = open(intent.copy(objectRef = ExtensionWorkspaceObjectRef("obj_abcd")))
        assertFalse(focused.isCurrent())
        assertEquals("", other.draft)
        other.draft = "another"
        val changed = open(other.intent.copy(scope = ExtensionConversationScopeID("category")))
        assertEquals("", changed.draft)
        changed.draft = "private"
        page.show(false)
        assertNull(page.request())
        page.show(true)
        assertEquals("", open(changed.intent).draft)
        assertEquals(listOf(first, focused, other, changed), host.closed)
    }

    @Test fun onlyTheNewestActionCanOpenAndTicketsCannotCrossPagesOrOwners() {
        val stale = page.request()
        val fresh = page.request()
        assertFalse(page.present(stale, intent))
        assertTrue(page.present(fresh, intent))
        assertFalse(page.present(fresh, intent))
        val origin = page.origin
        for (next in listOf(origin.copy(account = "new"), origin.copy(manager = "other"),
            origin.copy(extension = "other"), origin.copy(ui = "other"))) {
            val replacement = host.page(next)
            replacement.request()
            assertFalse(replacement.present(page.request(), intent))
        }
        page.leave()
        assertFalse(host.visits.single().isCurrent())
        host.enabled = false
        assertNull(page.request())
    }

    @Test fun aReplyBelongsToTheNegotiatedPresentation() {
        val visit = open()
        val request = page.request()
        host.presentations = setOf(ExtensionWorkspacePresentation.Page)
        assertFalse(visit.isCurrent())
        assertFalse(page.present(request, intent))
        assertNull(page.request(listOf("sheet")))
    }

    @Test fun anAccountChangeOrRevocationRetiresVisitsAndOutstandingReplies() {
        val auth = ExtensionAuth(state = ExtensionAuth.SignedIn, account = "one")
        page.authChanged(auth)
        val visit = open()
        visit.draft = "private"
        val ticket = page.request()
        page.authChanged(auth)
        assertTrue(visit.isCurrent())
        page.authChanged(auth.copy(account = "two"))
        assertFalse(visit.isCurrent())
        assertFalse(page.present(ticket, intent))
        assertEquals("", open().draft)
        page.authChanged(ExtensionAuth(state = ExtensionAuth.Expired))
        assertNull(page.request())
        page.authChanged(auth)
        assertEquals("", open().draft)
        page.revoke()
        assertFalse(host.visits.last().isCurrent())
        assertNull(page.request())
    }

    @Test fun anExplicitVerifiedBindingIsRequiredAndAnInFlightLookupCannotOutliveItsOwner() = runTest {
        val key = SessionKey("machine", "session")
        val routes = mutableListOf<SessionKey>()
        var current = true
        val owner = host.page(current = { current }) { _, verified -> routes.add(verified) }
        assertTrue(owner.present(owner.request(), intent))
        val visit = host.visits.single()
        assertFalse(visit.openBoundSession())
        val lookup = CompletableDeferred<SessionKey>()
        host.verify = { lookup.await() }
        val opening = async(start = CoroutineStart.UNDISPATCHED) { visit.openBoundSession() }
        assertFalse(visit.openBoundSession())
        current = false
        lookup.complete(key)
        assertFalse(opening.await())
        assertTrue(routes.isEmpty())
        assertFalse(visit.isCurrent())
        val replacement = host.page { _, verified -> routes.add(verified) }
        assertTrue(replacement.present(replacement.request(), intent))
        val active = host.visits.last()
        assertTrue(active.openBoundSession())
        assertFalse(active.openBoundSession())
        assertEquals(listOf(key), routes)
    }

    private class Api : ExtensionApiStub() {
        var draws = 0
        val view = ExtensionView(title = "Page", filter = ExtensionViewFilter("filter", action = ExtensionViewAction("pick")),
            search = ExtensionViewSearch(action = ExtensionViewAction("find")),
            sections = listOf(ExtensionViewSection(items = listOf(ExtensionViewItem("field", name = "note", value = "default")))))
        var answer: suspend () -> ExtensionUiResult = { ExtensionUiResult(toast = "OK") }
        override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView {
            draws++
            assertEquals(listOf("sheet"), context?.conversation?.presentations(extension, ui))
            return view
        }
        override suspend fun uiAction(extension: String, ui: String, action: String, context: ExtensionUiContext?, state: String?,
                                      values: Map<String, String>?): ExtensionUiResult = answer()
    }

    @Test fun allHttpActionsShareTheVisitAndRefreshKeepsLocalInput() = runTest {
        val api = Api()
        val model = ExtensionViewModel(api, "example", "home", conversations = page)
        model.shown(true)
        model.load()
        model.edit("note", "typed")
        model.search("query")
        model.filter("selected")
        api.answer = { ExtensionUiResult(conversation = intent) }
        val action = ExtensionViewAction("discuss")
        model.press(action)
        assertEquals(1, api.draws)
        host.visits.single().draft = "local"
        model.invalidate()
        assertEquals(2, api.draws)
        assertTrue(host.visits.single().isCurrent())
        model.fetch(action, emptyMap())
        model.change(ExtensionRowControl(name = "flag", action = action), "true")
        api.answer = { ExtensionUiResult(view = api.view, conversation = intent) }
        model.filter("next")
        assertEquals(4, host.visits.size)
        assertEquals("local", host.visits.last().draft)
        assertEquals(mapOf("note" to "typed", "filter" to "next"), model.state.value.values)
        assertEquals("query", model.state.value.query)
        model.covered()
        assertFalse(host.visits.last().isCurrent())
    }

    @Test fun aLateHttpActionCannotOpenOrReplaceThePageAndForbiddenRevokesAccess() = runTest {
        val api = Api()
        val model = ExtensionViewModel(api, "example", "home", conversations = page)
        model.load()
        val answer = CompletableDeferred<ExtensionUiResult>()
        api.answer = { answer.await() }
        val pending = async(start = CoroutineStart.UNDISPATCHED) { model.press(ExtensionViewAction("discuss")) }
        page.show(false)
        page.show(true)
        answer.complete(ExtensionUiResult(view = ExtensionView(title = "Old"), conversation = intent))
        pending.await()
        assertTrue(host.visits.isEmpty())
        assertEquals("Page", model.state.value.view?.title)
        assertEquals(1, api.draws)
        val visit = open()
        api.answer = { throw ExtensionUiForbidden("Denied") }
        model.press(ExtensionViewAction("denied"))
        assertFalse(visit.isCurrent())
        assertNull(page.request())
    }
}
