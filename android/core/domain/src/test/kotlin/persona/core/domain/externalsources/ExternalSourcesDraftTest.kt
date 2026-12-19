package persona.core.domain.externalsources

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.DirectionFiledSession
import persona.core.contracts.api.ExternalBindingMatch
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalPreFilter
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryPage
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import java.time.Instant
import persona.core.contracts.api.ExternalTargetStatus
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.ExternalTodoView

class ExternalSourcesDraftTest {
    @Test fun usesExactInboxReferenceAtEachSelectedLevel() {
        val ref = ExternalRef(
            provider = "lark",
            channel = "2",
            container = ExternalNode("chat", "oc_example"),
            item = ExternalNode("thread", "topic/AbC"),
        )
        val draft = ExternalSourcesDraft.referenceDraft(ref)
        assertEquals(ref, ExternalSourcesDraft.referenceInput(draft))
        assertEquals(
            ExternalRef(provider = "lark", channel = "2", container = ref.container),
            ExternalSourcesDraft.referenceInput(draft.copy(scope = ExternalReferenceScope.Container)),
        )
        assertEquals(
            ExternalRef(provider = "lark", channel = "2"),
            ExternalSourcesDraft.referenceInput(draft.copy(scope = ExternalReferenceScope.Channel)),
        )
    }

    @Test fun keepsMailAccountWideThreadsAndRequiresAccountAndValidNodes() {
        val ref = ExternalRef(provider = "mail", channel = "mail-1", item = ExternalNode("thread", "Conversation/42"))
        assertEquals(ref, ExternalSourcesDraft.referenceInput(ExternalSourcesDraft.referenceDraft(ref)))
        assertNull(ExternalSourcesDraft.referenceInput(ExternalSourcesDraft.referenceDraft(ref.copy(channel = ""))))
        assertNull(ExternalSourcesDraft.referenceInput(ExternalSourcesDraft.referenceDraft(ref.copy(provider = "lark"))))
        assertNull(
            ExternalSourcesDraft.referenceInput(
                ExternalSourcesDraft.referenceDraft(ExternalRef(provider = "github", item = ExternalNode("issue", "17"))),
            ),
        )
    }

    @Test fun omitsInheritedFieldsAndPreservesExplicitEmptyFilter() {
        assertEquals(ExternalPolicy(), ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT))
        assertEquals(
            ExternalPolicy(preFilter = ExternalPreFilter()),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(filter = ExternalPolicyFilterMode.Replace)),
        )
        val full = ExternalSourcesDraft.policyInput(
            ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(
                mode = "digest",
                interval = "30",
                role = "owner",
                newItem = "auto_todo",
                filter = ExternalPolicyFilterMode.Replace,
                keywords = " release\n \nrelease\nreview ",
                mentions = "team",
                senders = "sender",
            ),
        )
        assertEquals(
            ExternalPolicy(
                mode = "digest",
                digestIntervalMinutes = 30,
                actionRole = "owner",
                newItemPolicy = "auto_todo",
                preFilter = ExternalPreFilter(
                    keywords = listOf("release", "review"),
                    mentions = listOf("team"),
                    senders = listOf("sender"),
                ),
            ),
            full,
        )
    }

    @Test fun supportsIntervalOverrideOnInheritedModeAndRejectsInvalidValues() {
        assertEquals(
            ExternalPolicy(digestIntervalMinutes = 60),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(interval = "60")),
        )
        assertEquals(
            ExternalPolicy(mode = "realtime"),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "realtime", interval = "60")),
        )
        assertNull(ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "525601")))
        assertNull(ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "0")))
        assertNull(ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "3.5")))
        // 86 * 3 UTF-8 bytes = 258 > 256
        assertNull(
            ExternalSourcesDraft.policyInput(
                ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(
                    filter = ExternalPolicyFilterMode.Replace,
                    keywords = "経".repeat(86),
                ),
            ),
        )
        // > 32 unique terms rejected
        assertNull(
            ExternalSourcesDraft.policyInput(
                ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(
                    filter = ExternalPolicyFilterMode.Replace,
                    keywords = (1..33).joinToString("\n") { "k$it" },
                ),
            ),
        )
    }

    @Test fun trimsBlankIntervalsAndRejectsNonDecimalIntervalLiterals() {
        assertEquals(ExternalPolicy(), ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(interval = "   ")))
        assertEquals(
            ExternalPolicy(mode = "digest"),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "   ")),
        )
        assertEquals(
            ExternalPolicy(mode = "digest", digestIntervalMinutes = 45),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = " 45 ")),
        )
        listOf("0x10", "1e2", "10.0", "+10", "0b11", "-5").forEach { bad ->
            assertNull(
                "Expected $bad to be rejected",
                ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = bad)),
            )
        }
    }

    @Test fun normalizesAliasedAndMixedCaseProvidersInReferenceDraftAndRefKey() {
        val feishu = ExternalSourcesDraft.referenceDraft(ExternalRef(provider = "feishu", channel = "2"))
        assertEquals("lark", feishu.provider)
        assertEquals("chat", feishu.container.kind)
        assertEquals("thread", feishu.item.kind)
        assertEquals(
            ExternalRef(provider = "lark", channel = "2", container = ExternalNode("chat", "oc_1")),
            ExternalSourcesDraft.referenceInput(
                feishu.copy(scope = ExternalReferenceScope.Container, container = feishu.container.copy(id = "oc_1")),
            ),
        )

        val email = ExternalSourcesDraft.referenceDraft(ExternalRef(provider = "email", channel = "mail-1"))
        assertEquals("mail", email.provider)
        assertEquals("mailbox", email.container.kind)
        assertEquals("thread", email.item.kind)

        val upper = ExternalSourcesDraft.referenceDraft(
            ExternalRef(
                provider = " GitHub ",
                container = ExternalNode(" Repository ", "example/web"),
                item = ExternalNode(" Pull_Request ", "7"),
            ),
        )
        assertEquals("github", upper.provider)
        assertEquals("repository", upper.container.kind)
        assertEquals("pull_request", upper.item.kind)

        assertEquals(
            ExternalSourcesDraft.refKey(ExternalRef("feishu", "2")),
            ExternalSourcesDraft.refKey(ExternalRef("lark", " 2 ")),
        )
        assertEquals(
            ExternalSourcesDraft.refKey(ExternalRef("email", "acct", container = ExternalNode("Mailbox", " INBOX "))),
            ExternalSourcesDraft.refKey(ExternalRef("mail", "acct", container = ExternalNode("mailbox", "INBOX"))),
        )
        assertEquals(
            ExternalSourcesDraft.refKey(ExternalRef("lark", "2", container = ExternalNode("chat", "   "))),
            ExternalSourcesDraft.refKey(ExternalRef("lark", "2")),
        )
        assertEquals("lark", ExternalSourcesDraft.externalProviderForConnector("feishu-bot"))
        assertEquals("lark", ExternalSourcesDraft.externalProviderForConnector("larkcli"))
        assertEquals("mail", ExternalSourcesDraft.externalProviderForConnector("email"))
    }

    @Test fun dedupesSummaryPreferringDeliveryRepoLinksAndFallsBackOnOlderHubs() = runBlocking {
        val repoRef = ExternalRef("github", container = ExternalNode("repository", "example/web"), item = ExternalNode("pull_request", "7"))
        val summary = ExternalBindingSummary(
            bindings = listOf(
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "repository_link", repositoryRole = "reference", targetTitle = "PR 7", targetStatus = "open"),
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "repository_link", repositoryRole = "delivery", targetTitle = ""),
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "explicit", bindingId = "b-1", targetStatus = "open"),
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "explicit", bindingId = "b-1", targetStatus = "open"),
            ),
            omittedDoneCount = 2,
            totalCount = 2,
            doneOnlySupported = false,
        )
        val normalized = ExternalSourcesDraft.normalizeExternalBindingSummary(summary)
        assertEquals(2, normalized.bindings.size)
        assertEquals("delivery", normalized.bindings[0].repositoryRole)
        assertEquals("PR 7", normalized.bindings[0].targetTitle)
        assertEquals("open", normalized.bindings[0].targetStatus)
        assertEquals(2, normalized.omittedDoneCount)
        assertFalse(normalized.doneOnlySupported)

        val stubApi = object : ExternalSourcesApi {
            val requestedRanges = mutableListOf<ExternalSummaryRange>()
            override suspend fun listBindings(targetKind: String?, targetId: String?, provider: String?, externalRef: ExternalRef?): List<ExternalBinding> = emptyList()
            override suspend fun saveBinding(input: ExternalBindingInput, id: String?): ExternalBinding = error("unused")
            override suspend fun deleteBinding(id: String) = Unit
            override suspend fun lookupBindings(externalRef: ExternalRef): ExternalBindingLookup = ExternalBindingLookup()
            override suspend fun bindingSummary(provider: String?, channel: String?, range: ExternalSummaryRange, window: ExternalSummaryWindow?): ExternalBindingSummary {
                requestedRanges.add(range)
                return when (range) {
                    ExternalSummaryRange.Finished -> ExternalBindingSummary(doneOnlySupported = false)
                    ExternalSummaryRange.All -> ExternalBindingSummary(
                        bindings = listOf(
                            ExternalBindingMatch(repoRef, "todo", "t-open", source = "explicit", bindingId = "b-open", targetStatus = "open"),
                            ExternalBindingMatch(repoRef, "todo", "t-done", source = "explicit", bindingId = "b-done", targetStatus = "completed"),
                            ExternalBindingMatch(repoRef, "todo", "t-cancel", source = "explicit", bindingId = "b-cancel", targetStatus = "cancelled"),
                        ),
                    )
                    else -> ExternalBindingSummary()
                }
            }
            override suspend fun readPolicy(externalRef: ExternalRef): ExternalScopedPolicy = ExternalScopedPolicy(externalRef)
            override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>): ExternalPolicyBatchReadResponse = ExternalPolicyBatchReadResponse()
            override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy): ExternalScopedPolicy = ExternalScopedPolicy(externalRef, policy)
            override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?): ExternalEffectivePolicy = ExternalEffectivePolicy(externalRef)
            override suspend fun directions(): List<ExternalDirectionInfo> = emptyList()
        }

        val finished = ExternalSourcesDraft.fetchFinishedBindingSummary(stubApi, provider = "github", channel = null, doneOnlySupported = true, window = ExternalSummaryWindow(5, 0))
        assertEquals(listOf(ExternalSummaryRange.Finished, ExternalSummaryRange.All), stubApi.requestedRanges)
        assertEquals(listOf("t-done", "t-cancel"), finished.bindings.map { it.targetId })
        assertEquals(ExternalTargetStatus.Completed, ExternalSourcesDraft.externalTargetStatus(finished.bindings[0]))
        assertEquals(ExternalTargetStatus.Cancelled, ExternalSourcesDraft.externalTargetStatus(finished.bindings[1]))
    }

    @Test fun channelChoicesDeduplicatesAccountsProvidersAndBindingRefs() {
        val choices = ExternalSourcesDraft.channelChoices(
            provider = "mail",
            accounts = listOf("acct-1" to "Work Mail"),
            refs = listOf(ExternalRef("mail", "acct-1"), ExternalRef("mail", "acct-2")),
            labelFor = { "${it.provider}:${it.channel.orEmpty()}" },
        )
        assertEquals(2, choices.size)
        assertEquals("Work Mail", choices[0].label)
        assertEquals("acct-2", choices[1].ref.channel)

        val defaultChoices = ExternalSourcesDraft.channelChoices(
            provider = null,
            accounts = emptyList(),
            refs = listOf(ExternalRef("lark", "2")),
            labelFor = { it.provider + (it.channel?.let { ch -> " · $ch" } ?: "") },
        )
        // mail without channel is excluded by channelInput; lark, github, subscription + lark · 2
        assertTrue(defaultChoices.any { it.ref.provider == "lark" && it.ref.channel == null })
        assertTrue(defaultChoices.any { it.ref.provider == "github" })
        assertTrue(defaultChoices.any { it.ref.provider == "subscription" })
        assertTrue(defaultChoices.any { it.ref.provider == "lark" && it.ref.channel == "2" })
        assertFalse(defaultChoices.any { it.ref.provider == "mail" && it.ref.channel == null })
    }

    @Test fun larkAccountChannelMapsDefaultToEmptyAndDeduplicatesChoices() {
        assertEquals("", ExternalSourcesDraft.larkAccountChannel("1"))
        assertEquals("", ExternalSourcesDraft.larkAccountChannel("0"))
        assertEquals("", ExternalSourcesDraft.larkAccountChannel("-1"))
        assertEquals("", ExternalSourcesDraft.larkAccountChannel(""))
        assertEquals("", ExternalSourcesDraft.larkAccountChannel(null))
        assertEquals("", ExternalSourcesDraft.larkAccountChannel("not-a-number"))
        assertEquals("2", ExternalSourcesDraft.larkAccountChannel("2"))
        assertEquals("12", ExternalSourcesDraft.larkAccountChannel(" 12 "))

        val deduped = ExternalSourcesDraft.larkAccountChannels(
            listOf("1" to "Primary", "0" to "Zero", "" to "Blank", "2" to "Secondary", "2" to "Dup Secondary"),
        )
        assertEquals(listOf("" to "Primary", "2" to "Secondary"), deduped)

        val singleDefaultChoices = ExternalSourcesDraft.channelChoices(
            provider = "lark",
            accounts = ExternalSourcesDraft.larkAccountChannels(listOf("1" to "Work Lark")),
            refs = emptyList(),
            labelFor = { if (it.channel.isNullOrBlank()) "Lark" else "Lark · ${it.channel}" },
        )
        assertEquals(1, singleDefaultChoices.size)
        assertEquals(ExternalRef("lark", null), singleDefaultChoices[0].ref)
        assertEquals("Work Lark", singleDefaultChoices[0].label)

        val multiChoices = ExternalSourcesDraft.channelChoices(
            provider = "lark",
            accounts = ExternalSourcesDraft.larkAccountChannels(listOf("1" to "Work Lark", "2" to "Ops Lark")),
            refs = emptyList(),
            labelFor = { if (it.channel.isNullOrBlank()) "Lark" else "Lark · ${it.channel}" },
        )
        assertEquals(listOf(ExternalRef("lark", null), ExternalRef("lark", "2")), multiChoices.map { it.ref })
        assertEquals(listOf("Work Lark", "Ops Lark"), multiChoices.map { it.label })
    }

    @Test fun activeTodosForDirectionExcludesSomedaySectionAndFutureSomedayUntil() {
        val now = Instant.parse("2026-12-03T12:00:00Z").toEpochMilli()
        val todos = listOf(
            ExternalTodoInfo(id = "open", title = "Open", directionId = "dir-1"),
            ExternalTodoInfo(id = "past-until", title = "Past", directionId = "dir-1", somedayUntil = "2026-12-03T11:59:59Z"),
            ExternalTodoInfo(id = "equal-until", title = "Now", directionId = "dir-1", somedayUntil = "2026-12-03T12:00:00Z"),
            ExternalTodoInfo(id = "bad-date", title = "Invalid", directionId = "dir-1", somedayUntil = "not-a-date"),
            ExternalTodoInfo(id = "needs-you", title = "Needs you", directionId = "dir-1", view = ExternalTodoView(section = "needs_you")),
            ExternalTodoInfo(id = "future-z", title = "Future UTC", directionId = "dir-1", somedayUntil = "2026-12-03T12:00:01Z"),
            ExternalTodoInfo(id = "future-offset", title = "Future +08", directionId = "dir-1", somedayUntil = "2026-12-03T21:00:00+08:00"),
            ExternalTodoInfo(id = "future-date", title = "Future date", directionId = "dir-1", somedayUntil = "2026-12-04"),
            ExternalTodoInfo(id = "section-someday", title = "Section Someday", directionId = "dir-1", view = ExternalTodoView(section = "someday")),
            ExternalTodoInfo(id = "section-someday-past", title = "Section Someday past", directionId = "dir-1", somedayUntil = "2026-12-01T00:00:00Z", view = ExternalTodoView(section = "someday")),
            ExternalTodoInfo(id = "done", title = "Done", directionId = "dir-1", doneAt = "2026-12-02T00:00:00Z"),
            ExternalTodoInfo(id = "cancelled", title = "Cancelled", directionId = "dir-1", status = "cancelled"),
            ExternalTodoInfo(id = "other-dir", title = "Other", directionId = "dir-2"),
        )
        val active = ExternalSourcesDraft.activeTodosForDirection(todos, "dir-1", nowMillis = now)
        assertEquals(listOf("open", "past-until", "equal-until", "bad-date", "needs-you"), active.map { it.id })
    }

    @Test fun completedTodosAndFiledSessionOrderingAndNameValidation() {
        val todos = listOf(
            ExternalTodoInfo(id = "open", title = "Open", directionId = "dir-1"),
            ExternalTodoInfo(id = "done-old", title = "Old done", directionId = "dir-1", doneAt = "2026-12-01T10:00:00Z"),
            ExternalTodoInfo(id = "done-new", title = "New done", directionId = "dir-1", doneAt = "2026-12-03T10:00:00Z"),
            ExternalTodoInfo(id = "cancelled", title = "Cancelled", directionId = "dir-1", status = "cancelled", cancelledAt = "2026-12-02T10:00:00Z"),
            ExternalTodoInfo(id = "other", title = "Other dir", directionId = "dir-2", doneAt = "2026-12-04T10:00:00Z"),
        )
        val completed = ExternalSourcesDraft.completedTodosForDirection(todos, "dir-1")
        assertEquals(listOf("done-new", "cancelled", "done-old"), completed.map { it.id })
        assertTrue(completed[1].isCancelled)

        val sessions = listOf(
            DirectionFiledSession(machineId = "m1", sessionId = "idle-1", state = "idle", at = "2026-12-10T12:00:00Z"),
            DirectionFiledSession(machineId = "m1", sessionId = "work-old", state = "working", at = "2026-12-10T10:00:00Z"),
            DirectionFiledSession(machineId = "m1", sessionId = "work-new", state = "working", at = "2026-12-10T11:00:00Z"),
            DirectionFiledSession(machineId = "m1", sessionId = "needs-1", state = "needs_you", at = "2026-12-10T09:00:00Z"),
        )
        val ordered = ExternalSourcesDraft.orderFiledSessions(sessions)
        assertEquals(listOf("needs-1", "work-new", "work-old", "idle-1"), ordered.map { it.sessionId })

        assertEquals("Product launch", ExternalSourcesDraft.normalizeDirectionName("  Product\n  launch "))
        assertFalse(ExternalSourcesDraft.isValidDirectionName("   "))
        assertTrue(ExternalSourcesDraft.isValidDirectionName("a".repeat(40)))
        assertFalse(ExternalSourcesDraft.isValidDirectionName("a".repeat(41)))
    }
}
