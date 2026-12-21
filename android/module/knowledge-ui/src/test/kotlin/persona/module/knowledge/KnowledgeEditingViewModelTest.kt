package persona.module.knowledge

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.api.*
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class KnowledgeEditingViewModelTest {
    private val mainDispatcher = StandardTestDispatcher()

    @Before fun setUp() {
        Dispatchers.setMain(mainDispatcher)
    }

    @After fun tearDown() {
        Dispatchers.resetMain()
    }

    // ── Pure logic tests ─────────────────────────────────────────────────────

    @Test fun relationshipRemovalAllowanceAndConfirmationCoverAllPairsAndProvenance() {
        val project = KnowledgeDetail(
            kind = "projects",
            id = "weather",
            path = "data/projects/weather",
            meta = buildJsonObject {
                put("id", "weather")
                put("people", buildJsonArray { add("alex") })
                put("items", buildJsonArray { add("docs/spec_v1") })
                put("excluded", buildJsonObject { put("people", buildJsonArray { add("sam") }) })
                put("locked_fields", buildJsonArray { add("people") })
            },
        )
        val alex = KnowledgeEntry("people", "alex", "Alex")
        val sam = KnowledgeEntry("people", "sam", "Sam")
        val doc = KnowledgeEntry("docs", "spec/v1", "Spec v1")
        val provenanceOnly = KnowledgeEntry("people", "prov", "Prov")

        val remPerson = relationshipRemoval(project, "Weather", alex)!!
        assertEquals(KnowledgeKind.Projects, remPerson.targetKind)
        assertEquals("weather", remPerson.targetId)
        assertEquals(listOf("alex"), remPerson.baseUpdate.removePeople)
        assertEquals(true, removalUpdate(remPerson, lockLists = true).lockLists)
        assertEquals(false, removalUpdate(remPerson, lockLists = false).lockLists)

        // Project -> Item writes on the Item side (reverse = true)
        val remDoc = relationshipRemoval(project, "Weather", doc)!!
        assertEquals(KnowledgeKind.Docs, remDoc.targetKind)
        assertEquals("spec/v1", remDoc.targetId)
        assertEquals(listOf("weather"), remDoc.baseUpdate.removeProjects)
        assertEquals("docs/spec_v1", remDoc.first.member)
        assertEquals("spec_v1", remDoc.second.canonicalId)

        // Non-member provenance link cannot be removed
        assertNull(relationshipRemoval(project, "Weather", provenanceOnly))

        // Locked fields detected
        assertEquals(setOf(RelationshipListField.People), lockedRelationshipFields(project))

        // Allow again for excluded link
        val allow = relationshipAllowance(project, sam)!!
        assertEquals(KnowledgeKind.Projects, allow.targetKind)
        assertEquals(listOf("sam"), allow.update.allowPeople)

        // Confirmation verification (both ends excluded, absent from members, user-held, optional lock)
        val afterProject = KnowledgeDetail(
            kind = "projects",
            id = "weather",
            path = "x",
            meta = buildJsonObject {
                put("people", buildJsonArray {})
                put("excluded", buildJsonObject { put("people", buildJsonArray { add("alex") }) })
                put("locked_fields", buildJsonArray { add("people") })
            },
        )
        val afterAlex = KnowledgeDetail(
            kind = "people",
            id = "alex",
            path = "y",
            meta = buildJsonObject {
                put("projects", buildJsonArray {})
                put("excluded", buildJsonObject { put("projects", buildJsonArray { add("weather") }) })
                put("locked_fields", buildJsonArray { add("projects") })
            },
        )
        assertTrue(removalConfirmed(remPerson, listOf(afterProject, afterAlex), lockLists = true))
        assertTrue(removalConfirmed(remPerson, listOf(afterProject, afterAlex), lockLists = false))

        // Missing lock on one end fails lockLists = true, passes lockLists = false
        val unlockedAlex = afterAlex.copy(
            meta = buildJsonObject {
                put("projects", buildJsonArray {})
                put("excluded", buildJsonObject { put("projects", buildJsonArray { add("weather") }) })
            },
        )
        assertFalse(removalConfirmed(remPerson, listOf(afterProject, unlockedAlex), lockLists = true))
        assertTrue(removalConfirmed(remPerson, listOf(afterProject, unlockedAlex), lockLists = false))

        // Extension-held provenance fails confirmation
        val extHeldAlex = afterAlex.copy(
            meta = buildJsonObject {
                put("projects", buildJsonArray {})
                put("excluded", buildJsonObject { put("projects", buildJsonArray { add("weather") }) })
                put("locked_fields", buildJsonArray { add("projects") })
                put("provenance", buildJsonObject { put("projects", "ext:crm") })
            },
        )
        assertFalse(removalConfirmed(remPerson, listOf(afterProject, extHeldAlex), lockLists = true))
    }

    @Test fun projectTreeMoveValidationPreventsCyclesAndWarnsPastSuggestedDepth() {
        val list = listOf(
            KnowledgeEntry("projects", "root", "Root", extra = "long · active"),
            KnowledgeEntry("projects", "mid", "Mid", extra = "short · active", parent = "root"),
            KnowledgeEntry("projects", "leaf", "Leaf", extra = "short · active", parent = "mid"),
            KnowledgeEntry("projects", "other", "Other", extra = "short · active"),
            KnowledgeEntry("projects", "ignored", "Ignored", extra = "short · ignored"),
        )
        val (_, parents) = projectTreeParents(list)
        assertEquals(TreeMoveRefusal.Self, canMoveProject(parents, "root", "root").why)
        assertEquals(TreeMoveRefusal.Below, canMoveProject(parents, "root", "leaf").why)
        assertEquals(TreeMoveRefusal.Here, canMoveProject(parents, "mid", "root").why)
        assertTrue(canMoveProject(parents, "mid", null).ok)
        val deep = canMoveProject(parents, "mid", "other")
        assertTrue(deep.ok)
        assertNull(deep.warnDepth) // other(1) -> mid(2) -> leaf(3) <= 3
        val tooDeep = canMoveProject(parents, "other", "leaf")
        assertTrue(tooDeep.ok)
        assertEquals(4, tooDeep.warnDepth) // root(1)->mid(2)->leaf(3)->other(4)

        val targets = orderedMoveTargets(list, "mid", "Top level")
        assertEquals(listOf(null, "other", "root", "leaf"), targets.map { it.id })
        assertFalse(targets.first { it.id == "root" }.verdict.ok)
        assertFalse(targets.first { it.id == "leaf" }.verdict.ok)
    }

    @Test fun markdownHighlightPreservesCodeAndLinksWhileMarkingProse() {
        val md = """
            Release checklist for weather app.
            Check `weather_code` and [Weather docs](https://example.com/weather).
            ```kotlin
            val weather = "sunny"
            ```
            Ship weather update tomorrow.
        """.trimIndent()
        val highlighted = highlightMarkdownForQuery(md, "weather")
        assertTrue(highlighted.contains("Release checklist for ==weather== app."))
        assertTrue(highlighted.contains("`weather_code`"))
        assertTrue(highlighted.contains("[Weather docs](https://example.com/weather)"))
        assertTrue(highlighted.contains("val weather = \"sunny\""))
        assertTrue(highlighted.contains("Ship ==weather== update tomorrow."))
    }

    @Test fun parseRecentAndInboxOfRowsLinkMatchingMessages() {
        val recent = """
            ## 2026-12-14
            - 10:15 Alex: Ship the release today
              with dark mode verified
            - 10:20 Sam: Sounds good
        """.trimIndent()
        val days = parseRecent(recent)
        assertEquals(1, days.size)
        assertEquals("2026-12-14", days[0].day)
        assertEquals(2, days[0].messages.size)
        assertEquals("Alex", days[0].messages[0].sender)
        assertEquals("Ship the release today\nwith dark mode verified", days[0].messages[0].text)

        val inboxItem = KnowledgeChatInboxItem(
            id = "in-9",
            title = "Release sign-off",
            status = KnowledgeChatInboxStatus.Action,
            tier = KnowledgeChatInboxTier.Action,
            updatedAt = "2026-12-14T10:16:00Z",
            messages = listOf(
                KnowledgeChatInboxLine(
                    day = "2026-12-14",
                    line = "- 10:15 Alex: Ship the release today\n  with dark mode verified",
                ),
            ),
        )
        val map = inboxOfRows(listOf(inboxItem))
        assertEquals("in-9", map[messageRowKey("2026-12-14", days[0].messages[0])]?.id)
        assertNull(map[messageRowKey("2026-12-14", days[0].messages[1])])
        assertEquals(ChatInboxDisplayTier.Action, effectiveInboxTier(inboxItem))
    }

    // ── ViewModel tests ──────────────────────────────────────────────────────

    @Test fun confirmedFactsPreservesDraftOnFailureAndSupportsRefreshRetry() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Projects, "weather", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()
        assertEquals("Initial fact", vm.page.value.detail?.confirmedFactsValue)

        // Start edit & fail save -> draft stays, error shown
        vm.startEditConfirmedFacts()
        vm.updateConfirmedFactsDraft("Updated fact")
        repo.failNextUpdate = IOException("offline")
        vm.saveConfirmedFacts()
        advanceUntilIdle()
        assertTrue(vm.confirmedFacts.value.editing)
        assertEquals("Updated fact", vm.confirmedFacts.value.draft)
        assertEquals(ConfirmedFactsPhase.Edit, vm.confirmedFacts.value.phase)
        assertNotNull(vm.confirmedFacts.value.error)

        // Retry save succeeds, but readback fails -> RefreshError
        repo.failNextEntry = IOException("timeout")
        vm.saveConfirmedFacts()
        advanceUntilIdle()
        assertEquals(ConfirmedFactsPhase.RefreshError, vm.confirmedFacts.value.phase)
        assertEquals("Updated fact", repo.pinned)

        // Retry refresh succeeds -> closes editor and updates page
        vm.retryConfirmedFactsRefresh()
        advanceUntilIdle()
        assertFalse(vm.confirmedFacts.value.editing)
        assertEquals("Updated fact", vm.page.value.detail?.confirmedFactsValue)
        collectJob.cancel()
    }

    @Test fun relationshipRemovalLockVerificationAndAllowAgainWorkEndToEnd() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Projects, "weather", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()

        val detail = vm.page.value.detail!!
        val alex = detail.links!!.single()
        val removal = relationshipRemoval(detail, "Weather App", alex)!!

        vm.startRemoveRelationship(removal)
        vm.setRelationshipLockLists(true)
        vm.confirmRemoveRelationship()
        advanceUntilIdle()

        assertNull(vm.relationshipRemoval.value)
        assertEquals(RelationshipConfirmation.Locked, vm.relationshipConfirmed.value)
        assertTrue(vm.page.value.detail?.links.orEmpty().isEmpty())
        assertEquals(listOf("alex"), vm.page.value.detail?.removed.orEmpty().map { it.id })

        // Allow again removes from detail.removed
        val updatedDetail = vm.page.value.detail!!
        val removedAlex = updatedDetail.removed!!.single()
        val allowance = relationshipAllowance(updatedDetail, removedAlex)!!
        vm.allowRemovedLink(removedAlex, allowance)
        advanceUntilIdle()
        assertNull(vm.allowFailure.value)
        assertTrue(vm.page.value.detail?.removed.orEmpty().isEmpty())
        collectJob.cancel()
    }

    @Test fun projectLessonsEditDeleteAnd409ConflictReconciliation() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Projects, "weather", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()

        assertEquals(1, vm.projectLessons.value.list?.lessons?.size)
        val lesson = vm.projectLessons.value.list!!.lessons.single()

        // Validation: > 200 chars blocks save
        vm.openEditLesson(lesson)
        vm.updateEditLessonDraft("a".repeat(LESSON_TEXT_MAX + 1))
        assertTrue(vm.projectLessons.value.editOverLimit)
        assertFalse(vm.projectLessons.value.canSaveEdit)

        // 409 conflict replaces list with latest and sets notice
        repo.nextLessonConflict = ProjectLessonsList(
            enabled = true,
            lessons = listOf(lesson.copy(id = "l2", text = "Updated on desktop", edited = true)),
        )
        vm.updateEditLessonDraft("Local correction")
        assertTrue(vm.projectLessons.value.canSaveEdit)
        vm.saveEditLesson()
        advanceUntilIdle()
        assertNull(vm.projectLessons.value.editing)
        assertEquals("Updated on desktop", vm.projectLessons.value.list?.lessons?.single()?.text)
        assertNotNull(vm.projectLessons.value.notice)

        // Delete removes lesson
        val latest = vm.projectLessons.value.list!!.lessons.single()
        vm.openDeleteLesson(latest)
        vm.confirmDeleteLesson()
        advanceUntilIdle()
        assertNull(vm.projectLessons.value.deleting)
        assertTrue(vm.projectLessons.value.list?.lessons.orEmpty().isEmpty())
        collectJob.cancel()
    }

    @Test fun projectTreeMoveUndoRenameAndMilestoneEditingWork() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Projects, "weather", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()

        vm.loadProjectMoveTargets()
        advanceUntilIdle()
        assertEquals(2, vm.projectTreeWork.value.projects.size)

        vm.moveProject("mobile", "Mobile")
        advanceUntilIdle()
        assertEquals("mobile", vm.page.value.tree?.parent?.id)
        assertNotNull(vm.projectTreeWork.value.undo)

        vm.undoProjectTree()
        advanceUntilIdle()
        assertNull(vm.page.value.tree?.parent)
        assertNull(vm.projectTreeWork.value.undo)

        var renamed = false
        vm.renameProject("Weather Suite") { renamed = true }
        advanceUntilIdle()
        assertTrue(renamed)
        assertEquals("Weather Suite", vm.page.value.detail?.entry()?.name)

        vm.saveMilestone(
            KnowledgeMilestoneEdit(title = "Beta release", target = "2026-12-28", state = KnowledgeMilestoneState.Open),
            R.string.knowledge_ui_tree_milestone_added,
        )
        advanceUntilIdle()
        assertEquals(1, vm.page.value.tree?.milestones?.size)
        assertNotNull(vm.projectTreeWork.value.undo)

        vm.undoProjectTree()
        advanceUntilIdle()
        assertTrue(vm.page.value.tree?.milestones.orEmpty().isEmpty())
        collectJob.cancel()
    }

    @Test fun detailQueryForwardsQParameterAndExposesMatchesAndChatInbox() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Chats, "team-chat", conn, DummySender, query = "release")
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()

        assertEquals("release", repo.lastQuery)
        assertEquals("release", vm.page.value.query)
        assertEquals(1, vm.page.value.matches?.size)
        assertEquals(2, vm.page.value.inbox.size)
        collectJob.cancel()
    }

    @Test fun refreshAfterWriteReadBackShowsLoadingAndFailureAndDropsClearedInbox() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Chats, "team-chat", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()
        assertEquals(2, vm.page.value.inbox.size)

        // The last In Inbox item goes away; the write's read-back omits `inbox` entirely.
        repo.chatInbox = null
        vm.startEditConfirmedFacts()
        vm.updateConfirmedFactsDraft("Release owner: Alex")
        vm.saveConfirmedFacts()
        advanceUntilIdle()
        assertFalse(vm.confirmedFacts.value.editing)
        assertTrue(vm.page.value.inbox.isEmpty())

        // A pull-to-refresh that fails still says so instead of being masked by the read-back snapshot.
        repo.entryGate = kotlinx.coroutines.CompletableDeferred()
        repo.failNextEntry = IOException("offline")
        vm.refresh()
        advanceUntilIdle()
        assertTrue(vm.page.value.loading)
        assertNotNull(vm.page.value.detail)
        repo.entryGate!!.complete(Unit)
        advanceUntilIdle()
        assertFalse(vm.page.value.loading)
        assertEquals(R.string.knowledge_ui_unreachable, vm.page.value.message)
        assertNotNull(vm.page.value.detail)
        assertTrue(vm.page.value.inbox.isEmpty())
        collectJob.cancel()
    }

    @Test fun moveTargetsLoadFailureKeepsErrorAndRetryRestoresList() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Projects, "weather", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()

        repo.failNextList = IOException("offline")
        vm.loadProjectMoveTargets()
        advanceUntilIdle()
        assertFalse(vm.projectTreeWork.value.loadingTargets)
        assertNotNull(vm.projectTreeWork.value.error)
        assertEquals(persona.core.designsystem.UiText.Res(R.string.knowledge_ui_unreachable), vm.projectTreeWork.value.error)
        assertTrue(vm.projectTreeWork.value.projects.isEmpty())

        vm.loadProjectMoveTargets()
        advanceUntilIdle()
        assertNull(vm.projectTreeWork.value.error)
        assertEquals(2, vm.projectTreeWork.value.projects.size)
        collectJob.cancel()
    }

    @Test fun projectLessonsKeepListOnPassingFailureAndHideOnNotFoundOrForbidden() = runTest(mainDispatcher) {
        val repo = EditingFakeRepo()
        val conn = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(repo) }
        val vm = KnowledgeDetailViewModel(KnowledgeKind.Projects, "weather", conn, DummySender)
        val collectJob = launch { vm.page.collect {} }
        advanceUntilIdle()
        assertEquals(1, vm.projectLessons.value.list?.lessons?.size)

        // Network outage, timeout or a 500 keep what is shown.
        for (failure in listOf(IOException("offline"), EditingHubFailure(500), EditingHubFailure(504))) {
            repo.failNextLessons = failure
            vm.refresh()
            advanceUntilIdle()
            assertEquals(1, vm.projectLessons.value.list?.lessons?.size)
            assertTrue(vm.projectLessons.value.loaded)
        }

        // A hub without the route (404) or without access (403) hides the section.
        for (status in listOf(404, 403)) {
            vm.refreshProjectLessons()
            advanceUntilIdle()
            assertNotNull(vm.projectLessons.value.list)
            repo.failNextLessons = EditingHubFailure(status)
            vm.refreshProjectLessons()
            advanceUntilIdle()
            assertNull(vm.projectLessons.value.list)
            assertTrue(vm.projectLessons.value.loaded)
        }

        // Nothing loaded yet and a passing failure: nothing to keep, the section stays hidden.
        val fresh = EditingFakeRepo().apply { failNextLessons = IOException("offline") }
        val freshVm = KnowledgeDetailViewModel(
            KnowledgeKind.Projects,
            "weather",
            object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(fresh) },
            DummySender,
        )
        val freshJob = launch { freshVm.page.collect {} }
        advanceUntilIdle()
        assertNull(freshVm.projectLessons.value.list)
        assertTrue(freshVm.projectLessons.value.loaded)
        freshJob.cancel()
        collectJob.cancel()
    }
}

private class EditingHubFailure(override val status: Int?, override val code: String? = null) :
    Exception("hub answered $status"), HubCodedFailure

private object DummySender : MainConversationSender {
    override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
    override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
}

private class EditingFakeRepo : KnowledgeRepository {
    override val scope = HubScope("demo", "editing")
    var pinned = "Initial fact"
    var name = "Weather App"
    var parentId: String? = null
    var milestones: List<KnowledgeMilestone> = emptyList()
    var alexLinked = true
    var alexExcluded = false
    var peopleLocked = false
    var alexProjectsLocked = false
    var failNextUpdate: Exception? = null
    var failNextEntry: Exception? = null
    var lastQuery: String? = null
    var nextLessonConflict: ProjectLessonsList? = null
    var failNextList: Exception? = null
    var failNextLessons: Exception? = null
    var entryGate: kotlinx.coroutines.CompletableDeferred<Unit>? = null
    var chatInbox: List<KnowledgeChatInboxItem>? = listOf(
        KnowledgeChatInboxItem("in-1", "Approve release", KnowledgeChatInboxTier.Action, KnowledgeChatInboxStatus.Action, updatedAt = "2026-12-14T10:16:00Z"),
        KnowledgeChatInboxItem("in-2", "Older note", KnowledgeChatInboxTier.Fyi, updatedAt = "2026-12-12T08:00:00Z", doneAt = "2026-12-12T09:00:00Z"),
    )
    var lessons = ProjectLessonsList(
        enabled = true,
        lessons = listOf(
            ProjectLesson(
                id = "l1",
                kind = ProjectLessonKind.RepeatedMistake,
                text = "Check 360dp width in dark mode",
                seen = 2,
                lastSeenAt = "2026-12-14T10:00:00Z",
                sources = listOf(ProjectLessonSource("t1", "Audit layout")),
            ),
        ),
    )

    override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList {
        failNextList?.let { err -> failNextList = null; throw err }
        return projectList()
    }

    private fun projectList() = KnowledgeList(
        items = listOf(
            KnowledgeEntry("projects", "weather", name, extra = "short · active", parent = parentId),
            KnowledgeEntry("projects", "mobile", "Mobile", extra = "long · active"),
        ),
    )

    override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = entryWithQuery(kind, id, null).detail

    override suspend fun entry(kind: KnowledgeKind, id: String): KnowledgeDetailResponse = entryWithQuery(kind, id, null)

    override suspend fun entryWithQuery(kind: KnowledgeKind, id: String, query: String?): KnowledgeDetailResponse {
        entryGate?.let { gate -> gate.await(); entryGate = null }
        failNextEntry?.let { err -> failNextEntry = null; throw err }
        lastQuery = query
        if (kind == KnowledgeKind.People && id == "alex") {
            return KnowledgeDetailResponse(
                detail = KnowledgeDetail(
                    kind = "people",
                    id = "alex",
                    path = "data/people/alex",
                    meta = buildJsonObject {
                        put("id", "alex")
                        put("name", "Alex")
                        if (alexLinked) put("projects", buildJsonArray { add("weather") })
                        if (alexExcluded) put("excluded", buildJsonObject { put("projects", buildJsonArray { add("weather") }) })
                        if (alexProjectsLocked) put("locked_fields", buildJsonArray { add("projects") })
                    },
                ),
            )
        }
        if (kind == KnowledgeKind.Chats) {
            return KnowledgeDetailResponse(
                detail = KnowledgeDetail(
                    kind = "chats",
                    id = id,
                    path = "data/chats/$id",
                    meta = buildJsonObject { put("id", id); put("name", "Release Team"); put("pinned", pinned) },
                    recent = "## 2026-12-14\n- 10:15 Alex: Ship the release",
                ),
                matches = if (!query.isNullOrBlank()) listOf(
                    KnowledgeMatch("chats/$id/messages/2026-12-14.md", 2, "10:15 Alex: Ship the release", day = "2026-12-14"),
                ) else null,
                inbox = chatInbox,
            )
        }
        val alexEntry = KnowledgeEntry("people", "alex", "Alex", "Designer")
        return KnowledgeDetailResponse(
            detail = KnowledgeDetail(
                kind = "projects",
                id = id,
                path = "data/projects/$id",
                meta = buildJsonObject {
                    put("id", id)
                    put("name", name)
                    put("pinned", pinned)
                    if (alexLinked) put("people", buildJsonArray { add("alex") })
                    if (alexExcluded) put("excluded", buildJsonObject { put("people", buildJsonArray { add("alex") }) })
                    if (peopleLocked) put("locked_fields", buildJsonArray { add("people") })
                },
                links = if (alexLinked) listOf(alexEntry) else emptyList(),
                removed = if (alexExcluded) listOf(alexEntry) else emptyList(),
            ),
            tree = KnowledgeProjectTree(
                parent = parentId?.let { KnowledgeProjectRef(it, "Mobile") },
                ancestors = parentId?.let { listOf(KnowledgeProjectRef(it, "Mobile")) } ?: emptyList(),
                children = emptyList(),
                milestones = milestones,
                parentLocked = parentId != null,
                depth = if (parentId != null) 2 else 1,
            ),
        )
    }

    override suspend fun updateEntry(kind: KnowledgeKind, id: String, update: KnowledgeUpdate): KnowledgeUpdateResponse {
        failNextUpdate?.let { err -> failNextUpdate = null; throw err }
        update.pinned?.let { pinned = it }
        update.name?.let { name = it }
        if (update.removePeople?.contains("alex") == true) {
            alexLinked = false
            alexExcluded = true
            if (update.lockLists == true) {
                peopleLocked = true
                alexProjectsLocked = true
            }
        }
        if (update.allowPeople?.contains("alex") == true) {
            alexExcluded = false
        }
        var undoParent: String? = null
        var undoMilestones: List<KnowledgeMilestone>? = null
        update.parent?.let { nextParent ->
            undoParent = parentId.orEmpty()
            parentId = nextParent.takeIf { it.isNotBlank() }
        }
        update.milestones?.let { replacement ->
            undoMilestones = milestones
            milestones = replacement
        }
        update.milestone?.let { edit ->
            undoMilestones = milestones
            milestones = when {
                edit.remove == true -> milestones.filterNot { it.id == edit.id }
                edit.id == null -> milestones + KnowledgeMilestone("m${milestones.size + 1}", edit.title, edit.target, edit.state)
                else -> milestones.map { if (it.id == edit.id) it.copy(title = edit.title ?: it.title, target = edit.target ?: it.target, state = edit.state ?: it.state) else it }
            }
        }
        return KnowledgeUpdateResponse(
            id = id,
            undo = if (undoParent != null || undoMilestones != null) KnowledgeProjectTreeUndo(undoParent, undoMilestones) else null,
        )
    }

    override suspend fun projectLessons(projectId: String): ProjectLessonsList {
        failNextLessons?.let { err -> failNextLessons = null; throw err }
        return lessons
    }

    override suspend fun editProjectLesson(projectId: String, lessonId: String, text: String): ProjectLessonMutationResult {
        nextLessonConflict?.let { conflict ->
            nextLessonConflict = null
            lessons = conflict
            return ProjectLessonMutationResult.ChangedElsewhere(conflict)
        }
        lessons = lessons.copy(lessons = lessons.lessons.map { if (it.id == lessonId) it.copy(text = text, edited = true) else it })
        return ProjectLessonMutationResult.Updated(lessons)
    }

    override suspend fun deleteProjectLesson(projectId: String, lessonId: String): ProjectLessonMutationResult {
        lessons = lessons.copy(lessons = lessons.lessons.filterNot { it.id == lessonId })
        return ProjectLessonMutationResult.Updated(lessons)
    }

    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
}
