package persona.feature.agents.taskskernel

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.DecisionReview
import persona.core.contracts.TaskBrief
import persona.core.contracts.TodoAsk
import persona.core.contracts.TodoImage
import persona.core.contracts.api.CoreTaskContent
import persona.core.contracts.api.CoreTaskLink
import persona.core.contracts.api.CoreTaskLinkRole
import persona.core.contracts.api.CoreTaskStartFailure
import persona.core.contracts.api.HandoffDeliveryStatus
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskExternalRunStatus
import persona.core.contracts.generated.TodoActor
import persona.core.contracts.generated.TodoActorKind
import persona.core.contracts.generated.TodoChangeState
import persona.core.contracts.generated.TodoEntryType
import persona.core.contracts.generated.TodoRecap
import persona.core.contracts.generated.TodoResult
import persona.core.contracts.generated.TodoResultKind
import persona.core.contracts.generated.TodoRound
import persona.core.contracts.generated.TodoRoundKind
import persona.core.contracts.generated.TodoRunRef
import persona.core.contracts.generated.TodoTimelineEntry
import persona.core.designsystem.Status
import persona.core.designsystem.Tone
import persona.core.domain.tasks.StartCause
import persona.core.domain.tasks.StartFailurePlain
import persona.feature.agents.R
import persona.feature.agents.TodoStage

class CoreTaskDetailFormattingTest {

    @Test
    fun visibleStageMapsKnownStagesAndHidesGeneralOrUnknown() {
        assertEquals(TodoStage.Plan, CoreTaskDetailFormat.visibleStage("plan", "code"))
        assertEquals(TodoStage.Review, CoreTaskDetailFormat.visibleStage("review", null))
        assertEquals(TodoStage.Verify, CoreTaskDetailFormat.visibleStage("verify", ""))
        assertNull(CoreTaskDetailFormat.visibleStage("develop", "general"))
        assertNull(CoreTaskDetailFormat.visibleStage("unknown_stage", "code"))
        assertNull(CoreTaskDetailFormat.visibleStage(null, "code"))
    }

    @Test
    fun startFailureHelpersClassifyRetryLaunchersAndSignedInAgain() {
        val base = CoreTaskContent(
            notes = "",
            createdAt = "2026-12-10T10:00:00Z",
            quiet = false,
            startError = "rpc: connection reset by peer",
            startFailure = CoreTaskStartFailure(
                code = "codex_not_logged_in",
                args = mapOf("launcher" to "codex"),
                machine = "workstation",
                retry = true,
            ),
            retryWith = listOf(" claude ", "pi", "claude", ""),
        )
        assertTrue(CoreTaskDetailFormat.hasStartFailure(base, terminal = false))
        assertFalse(CoreTaskDetailFormat.hasStartFailure(base, terminal = true))
        assertTrue(CoreTaskDetailFormat.isSignedInAgain(base.startFailure))
        assertEquals("Codex", CoreTaskDetailFormat.signedOutAgentName("codex_not_logged_in"))
        assertEquals("Claude Code", CoreTaskDetailFormat.signedOutAgentName("claude_not_logged_in"))
        assertEquals(listOf("claude", "pi"), CoreTaskDetailFormat.retryLaunchers(base.retryWith))
        assertTrue(CoreTaskDetailFormat.canPlainRetry(base.startFailure))
        assertFalse(
            CoreTaskDetailFormat.canPlainRetry(
                CoreTaskStartFailure(code = "directory_missing", retry = false),
            ),
        )
        assertTrue(CoreTaskDetailFormat.canPlainRetry(null))
        assertEquals(
            StartFailurePlain.Known(StartCause.ConnectionLost),
            CoreTaskDetailFormat.plainStartError("rpc: connection reset by peer"),
        )
        assertEquals(
            R.string.agents_tasks_kernel_start_cause_offline,
            CoreTaskDetailFormat.startCauseLabelRes(StartCause.Offline),
        )
    }

    @Test
    fun briefViewSuppressesRedundantGoalAndUsesFallbackCriteriaOnlyWhenEmpty() {
        val redundant = TaskBrief(
            goal = "  Ship   Core Task   detail ",
            expectMinutes = 30,
            outOfBounds = listOf("Do not touch main list", "  "),
            reason = "Close parity gap with web",
            request = TaskBrief.Request(text = "Render all decoded fields", at = "2026-12-10T09:00:00Z"),
            handover = "Check 360dp wrapping",
            doneWhen = listOf("All sections render"),
            reconstructed = true,
        )
        val withCriteria = CoreTaskDetailFormat.briefView(
            brief = redundant,
            taskTitle = "Ship Core Task detail",
            hasDetailCriteria = true,
        )
        assertNotNull(withCriteria)
        assertNull(withCriteria!!.goal)
        assertEquals(30, withCriteria.expectMinutes)
        assertTrue(withCriteria.reconstructed)
        assertEquals(listOf("Do not touch main list"), withCriteria.constraints)
        assertEquals("Close parity gap with web", withCriteria.reason)
        assertEquals("Render all decoded fields", withCriteria.requestText)
        assertEquals("Check 360dp wrapping", withCriteria.handover)
        assertTrue(withCriteria.fallbackCriteria.isEmpty())

        val withoutCriteria = CoreTaskDetailFormat.briefView(
            brief = redundant.copy(goal = "Render every decoded section on Android"),
            taskTitle = "Ship Core Task detail",
            hasDetailCriteria = false,
        )
        assertEquals("Render every decoded section on Android", withoutCriteria!!.goal)
        assertEquals(listOf("All sections render"), withoutCriteria.fallbackCriteria)

        assertNull(CoreTaskDetailFormat.briefView(TaskBrief(), "Title", hasDetailCriteria = true))
        assertNull(CoreTaskDetailFormat.briefView(null, "Title", hasDetailCriteria = false))
    }

    @Test
    fun recapAndResultsHelpersOrderCountsAndValidateUrls() {
        val recap = TodoRecap(
            since = "2026-12-10T08:00:00Z",
            round = "r-2",
            counts = mapOf("result" to 1, "review" to 3, "parked" to 0, "decision" to 2),
        )
        assertTrue(CoreTaskDetailFormat.hasRecapContent(recap))
        assertFalse(CoreTaskDetailFormat.hasRecapContent(TodoRecap(since = "", counts = mapOf("review" to 0))))
        assertEquals(
            listOf(
                TodoEntryType.Review to 3,
                TodoEntryType.Decision to 2,
                TodoEntryType.Result to 1,
            ),
            CoreTaskDetailFormat.sortedRecapCounts(recap),
        )

        val prResult = TodoResult(
            id = "res-1",
            kind = TodoResultKind.CHANGE,
            url = "https://github.com/nwverse/persona/pull/31386",
            state = TodoChangeState.MERGED,
        )
        assertEquals("nwverse/persona#31386", CoreTaskDetailFormat.resultPrimaryText(prResult))
        assertEquals(Tone.Positive, CoreTaskDetailFormat.changeStateTone(TodoChangeState.MERGED))
        assertEquals(Tone.Caution, CoreTaskDetailFormat.changeStateTone(TodoChangeState.OPEN))
        assertEquals(R.string.agents_tasks_kernel_change_state_draft, CoreTaskDetailFormat.changeStateLabelRes(TodoChangeState.DRAFT))
        assertNull(CoreTaskDetailFormat.safeExternalUrl("javascript:alert(1)"))
        assertNull(CoreTaskDetailFormat.safeExternalUrl("https://user:pass@example.com/run"))
        assertEquals("https://example.com/run/42", CoreTaskDetailFormat.safeExternalUrl("https://example.com/run/42"))
    }

    @Test
    fun roundsDecisionsExternalRunAndHandoffsHelpersMapKnownValues() {
        val entry = TodoTimelineEntry(
            id = "e-1",
            type = TodoEntryType.Review,
            actor = TodoActor(kind = TodoActorKind.PERSONA),
            text = "Checked all criteria",
            run = TodoRunRef(MachineID("m1"), SessionID("s1"), title = "Agent A"),
        )
        val round = TodoRound(
            id = "r-1",
            kind = TodoRoundKind.OWNER,
            at = "2026-12-10T10:00:00Z",
            header = entry,
            entries = listOf(entry.copy(id = "e-2", text = null)),
        )
        assertEquals(2, CoreTaskDetailFormat.roundItemCount(round))
        assertEquals("Checked all criteria", CoreTaskDetailFormat.entryBodyText(entry))
        assertEquals("Agent A", CoreTaskDetailFormat.entryBodyText(entry.copy(text = null)))
        assertEquals(R.string.agents_tasks_kernel_round_kind_owner, CoreTaskDetailFormat.roundKindLabelRes(TodoRoundKind.OWNER))
        assertEquals(R.string.agents_tasks_kernel_actor_persona, CoreTaskDetailFormat.actorKindLabelRes(TodoActorKind.PERSONA))

        assertEquals(R.string.agents_tasks_kernel_decision_source_card, CoreTaskDetailFormat.decisionSourceLabelRes("card"))
        assertEquals(R.string.agents_tasks_kernel_decision_source_manual, CoreTaskDetailFormat.decisionSourceLabelRes("other"))

        assertEquals(Status.Working, CoreTaskDetailFormat.externalRunStatusTone(TaskExternalRunStatus.Running))
        assertEquals(Status.Error, CoreTaskDetailFormat.externalRunStatusTone(TaskExternalRunStatus.Failed))
        assertNull(CoreTaskDetailFormat.externalRunStatusTone(TaskExternalRunStatus.Done))
        assertEquals(
            R.string.agents_tasks_kernel_external_run_unknown,
            CoreTaskDetailFormat.externalRunStatusLabelRes(TaskExternalRunStatus.Unknown("queued_custom")),
        )

        val handoff = TodoContextHandoff(
            id = "h-1",
            summary = "Continued on second model",
            sourceTier = "@fast",
            sourceModel = "claude-sonnet",
            targetTier = "@pro",
            targetModel = "codex-5",
            deliveryStatusWire = "accepted",
        )
        assertEquals("fast · claude-sonnet → pro · codex-5", CoreTaskDetailFormat.handoffRouteLabel(handoff))
        assertEquals(
            R.string.agents_tasks_kernel_handoff_status_accepted,
            CoreTaskDetailFormat.handoffStatusLabelRes(HandoffDeliveryStatus.Accepted),
        )
    }

    @Test
    fun validTaskImagePathAcceptsManagerTaskAndLegacyTodoRoutesAndRejectsExternalUrls() {
        val taskImg = TodoImage(
            id = "img-1",
            url = "/api/v1/tasks/task-1/images/img-1?manager=assistant",
            mime = "image/png",
        )
        assertEquals("/api/v1/tasks/task-1/images/img-1", CoreTaskDetailFormat.validTaskImagePath("task-1", taskImg))

        val legacyTodoImg = TodoImage(
            id = "img-2",
            url = "/api/v1/todos/task-1/images/img-2",
            mime = "image/png",
        )
        assertEquals("/api/v1/todos/task-1/images/img-2", CoreTaskDetailFormat.validTaskImagePath("task-1", legacyTodoImg))

        val blankUrlImg = TodoImage(id = "img-3", url = "")
        assertEquals("/api/v1/tasks/task-1/images/img-3", CoreTaskDetailFormat.validTaskImagePath("task-1", blankUrlImg))

        val evilImg = TodoImage(id = "img-4", url = "https://evil.example/api/v1/tasks/task-1/images/img-4")
        assertNull(CoreTaskDetailFormat.validTaskImagePath("task-1", evilImg))

        val wrongTaskImg = TodoImage(id = "img-5", url = "/api/v1/tasks/other-task/images/img-5")
        assertNull(CoreTaskDetailFormat.validTaskImagePath("task-1", wrongTaskImg))

        val emptyId = TodoImage(id = "", url = "/api/v1/tasks/task-1/images/")
        assertNull(CoreTaskDetailFormat.validTaskImagePath("task-1", emptyId))
    }

    @Test
    fun decisionAskIdAndReviewAtFollowServerConventions() {
        val ask = TodoAsk(outcome = "decide", askedAt = "2026-12-12T08:00:00Z")
        assertEquals("todo:decision@2026-12-12T08:00:00Z", CoreTaskDetailFormat.decisionAskId(ask))
        assertNull(CoreTaskDetailFormat.decisionAskId(TodoAsk(askedAt = "   ")))
        assertEquals(
            "2026-12-12T09:00:00Z",
            CoreTaskDetailFormat.effectiveReviewAt(DecisionReview(reviewAt = "2026-12-12T09:00:00Z"), ask),
        )
        assertEquals("2026-12-12T08:00:00Z", CoreTaskDetailFormat.effectiveReviewAt(null, ask))
    }

    @Test
    fun unsupportedRouteErrorDistinguishesOlderHubsFromCodedDomainErrors() {
        fun coded(status: Int?, code: String?) = object : Exception("err"), HubCodedFailure {
            override val status: Int? = status
            override val code: String? = code
            override val delivered: String? = null
        }
        assertTrue(CoreTaskDetailFormat.isUnsupportedRouteError(UnsupportedOperationException("unsupported")))
        assertTrue(CoreTaskDetailFormat.isUnsupportedRouteError(coded(404, null)))
        assertTrue(CoreTaskDetailFormat.isUnsupportedRouteError(coded(405, null)))
        assertTrue(CoreTaskDetailFormat.isUnsupportedRouteError(coded(501, null)))
        assertFalse(CoreTaskDetailFormat.isUnsupportedRouteError(coded(404, "task_not_found")))
        assertFalse(CoreTaskDetailFormat.isUnsupportedRouteError(coded(409, "ask_stale")))
        assertFalse(CoreTaskDetailFormat.isUnsupportedRouteError(IllegalStateException("network")))
    }

    @Test
    fun parseTaskLinkUrlDetectsCodeDocsAndWebAndRejectsUnsafeSchemes() {
        val ghPr = CoreTaskDetailFormat.parseTaskLinkUrl("https://github.com/nwverse/persona/pull/31403/files")
        assertEquals("github_pr", ghPr?.kind)
        assertEquals("nwverse/persona#31403", ghPr?.externalRef)
        assertEquals(CoreTaskLinkRole.Delivery, ghPr?.role)
        assertEquals("https://github.com/nwverse/persona/pull/31403", ghPr?.url)

        val ghIssue = CoreTaskDetailFormat.parseTaskLinkUrl("https://github.com/nwverse/persona/issues/31386")
        assertEquals("github_issue", ghIssue?.kind)
        assertEquals("nwverse/persona#31386", ghIssue?.externalRef)
        assertEquals(CoreTaskLinkRole.Reference, ghIssue?.role)

        val glMr = CoreTaskDetailFormat.parseTaskLinkUrl("https://gitlab.com/team/app/-/merge_requests/42")
        assertEquals("gitlab_mr", glMr?.kind)
        assertEquals("team/app!42", glMr?.externalRef)
        assertEquals(CoreTaskLinkRole.Delivery, glMr?.role)

        val doc = CoreTaskDetailFormat.parseTaskLinkUrl("https://docs.google.com/document/d/abc123")
        assertEquals("doc", doc?.kind)
        assertEquals(CoreTaskLinkRole.Reference, doc?.role)

        val web = CoreTaskDetailFormat.parseTaskLinkUrl("https://example.com/spec")
        assertEquals("web", web?.kind)
        assertEquals("https://example.com/spec", web?.externalRef)

        assertNull(CoreTaskDetailFormat.parseTaskLinkUrl("javascript:alert(1)"))
        assertNull(CoreTaskDetailFormat.parseTaskLinkUrl("file:///etc/passwd"))
        assertNull(CoreTaskDetailFormat.parseTaskLinkUrl("https://user:pass@example.com/secret"))
        assertNull(CoreTaskDetailFormat.parseTaskLinkUrl("not-a-url"))
    }

    @Test
    fun isManagedLinkProtectsWorkflowOwnedLinks() {
        assertTrue(CoreTaskDetailFormat.isManagedLink(CoreTaskLink("l1", "inbox_item", "context")))
        assertTrue(CoreTaskDetailFormat.isManagedLink(CoreTaskLink("l2", "personal_todo", "reference")))
        assertTrue(CoreTaskDetailFormat.isManagedLink(CoreTaskLink("l3", "web", "context", externalRef = "inbox:123")))
        assertTrue(CoreTaskDetailFormat.isManagedLink(CoreTaskLink("l4", "web", "context", externalRef = "binding:456")))
        assertFalse(CoreTaskDetailFormat.isManagedLink(CoreTaskLink("l5", "github_pr", "delivery", externalRef = "nwverse/persona#31403")))
    }
}
