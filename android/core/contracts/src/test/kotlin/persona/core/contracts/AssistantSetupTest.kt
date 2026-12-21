package persona.core.contracts

import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlinx.serialization.json.int
import persona.core.contracts.api.ASSISTANT_CONFIGURATION_CONFLICT_CODE
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantRefused
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AutoCompactBounds
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.isAssistantConfigurationConflict
import persona.core.contracts.api.AutoSupervisionMode
import persona.core.contracts.api.OrchestrationPolicy
import persona.core.contracts.api.ConversationTagFilters
import persona.core.contracts.api.StandingMemoryBytes

class AssistantSetupTest {
    @Test fun recentTaskChatsIsOptionalAndWritesOnlyItself() {
        assertNull(JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { }).recentTaskChats)
        val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { put("recent_task_chats", true) })
        assertEquals(true, read.recentTaskChats)
        val written = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(recentTaskChats = true)).jsonObject
        assertEquals(setOf("recent_task_chats"), written.keys)
        assertEquals(true, written.getValue("recent_task_chats").jsonPrimitive.boolean)
    }

    @Test fun interjectBackgroundIsOptionalAndWritesOnlyItself() {
        assertNull(JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { }).interjectBackground)
        val queued = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { put("interject_background", false) })
        assertEquals(false, queued.interjectBackground)
        val immediate = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { put("interject_background", true) })
        assertEquals(true, immediate.interjectBackground)
        val written = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(interjectBackground = true)).jsonObject
        assertEquals(setOf("interject_background"), written.keys)
        assertEquals(true, written.getValue("interject_background").jsonPrimitive.boolean)
    }

    @Test fun conversationOrderDistinguishesUnchangedResetAndSavedIds() {
        assertNull(JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { }).conversationOrder)
        val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(
            JsonCodec.parseToJsonElement("""{"conversation_order":["b","unknown","a"]}"""),
        )
        assertEquals(listOf("b", "unknown", "a"), read.conversationOrder)
        assertTrue("null is omitted and leaves the setting unchanged",
            "conversation_order" !in JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject)
        val reset = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(conversationOrder = emptyList())).jsonObject
        assertEquals(setOf("conversation_order"), reset.keys)
        assertEquals(emptyList<Nothing>(), reset.getValue("conversation_order").jsonArray)
        val written = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(conversationOrder = listOf("b", "unknown", "a")),
        ).jsonObject.getValue("conversation_order").jsonArray
        assertEquals(listOf("b", "unknown", "a"), written.map { it.jsonPrimitive.content })
    }

    @Test fun conversationTagFiltersDistinguishAbsentNullEmptyAndOrderedArrays() {
        val absent = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { }).conversationTagFilters
        assertFalse(absent.supported)
        assertNull(absent.entries)

        val automatic = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("conversation_tag_filters", JsonNull)
        }).conversationTagFilters
        assertTrue(automatic.supported)
        assertNull(automatic.entries)

        val empty = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("conversation_tag_filters", buildJsonArray { })
        }).conversationTagFilters
        assertEquals(ConversationTagFilters(emptyList()), empty)
        assertTrue(empty.customized)

        val ordered = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("conversation_tag_filters", buildJsonArray {
                add(kotlinx.serialization.json.JsonPrimitive("second"))
                add(kotlinx.serialization.json.JsonPrimitive("first"))
            })
        }).conversationTagFilters
        assertEquals(listOf("second", "first"), ordered.entries)
    }

    @Test fun conversationTagFilterUpdatesWriteExactNullEmptyAndOrderedBodies() {
        assertFalse(JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
            .containsKey("conversation_tag_filters"))
        assertEquals(JsonNull, JsonCodec.encodeToJsonElement(AssistantConfigUpdate(
            conversationTagFilters = ConversationTagFilters(null),
        )).jsonObject.getValue("conversation_tag_filters"))
        assertEquals("""{"conversation_tag_filters":[]}""", JsonCodec.encodeToString(
            AssistantConfigUpdate(conversationTagFilters = ConversationTagFilters(emptyList())),
        ))
        assertEquals("""{"conversation_tag_filters":["second","first"]}""", JsonCodec.encodeToString(
            AssistantConfigUpdate(conversationTagFilters = ConversationTagFilters(listOf("second", "first"))),
        ))
    }

    @Test fun autoSupervisionModeDecodesAllOutcomesOffUnknownLegacyAndAbsent() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.autoSupervisionMode)
        assertNull(older.autoSupervisionMessages)
        assertNull(older.effectiveSupervisionMode)
        assertFalse(older.supportsSupervisionOutcomes)

        val legacyOn = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("auto_supervision_messages", true)
        })
        assertNull(legacyOn.autoSupervisionMode)
        assertEquals(true, legacyOn.autoSupervisionMessages)
        assertEquals(AutoSupervisionMode.All, legacyOn.effectiveSupervisionMode)
        assertFalse(legacyOn.supportsSupervisionOutcomes)
        assertEquals(AutoSupervisionMode.LEGACY_MODES, legacyOn.supervisionModeChoices)

        val legacyOff = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("auto_supervision_messages", false)
        })
        assertEquals(AutoSupervisionMode.Off, legacyOff.effectiveSupervisionMode)

        for ((wire, expected) in listOf(
            "all" to AutoSupervisionMode.All,
            "outcomes" to AutoSupervisionMode.Outcomes,
            "off" to AutoSupervisionMode.Off,
            "digest_only" to AutoSupervisionMode.Unknown("digest_only"),
        )) {
            val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
                put("auto_supervision_mode", wire)
                put("auto_supervision_messages", wire != "off")
            })
            assertEquals(expected, read.autoSupervisionMode)
            assertEquals(expected, read.effectiveSupervisionMode)
            assertTrue(read.supportsSupervisionOutcomes)
            assertEquals(AutoSupervisionMode.ALL_MODES, read.supervisionModeChoices)
        }

        val blankFallsBack = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("auto_supervision_mode", "")
            put("auto_supervision_messages", false)
        })
        assertEquals(AutoSupervisionMode.Off, blankFallsBack.effectiveSupervisionMode)
        assertFalse(blankFallsBack.supportsSupervisionOutcomes)

        val modeUpdate = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(autoSupervisionMode = AutoSupervisionMode.Outcomes),
        ).jsonObject
        assertEquals(setOf("auto_supervision_mode"), modeUpdate.keys)
        assertEquals("outcomes", modeUpdate.getValue("auto_supervision_mode").jsonPrimitive.content)

        val legacyUpdate = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(autoSupervisionMessages = false),
        ).jsonObject
        assertEquals(setOf("auto_supervision_messages"), legacyUpdate.keys)
        assertEquals(false, legacyUpdate.getValue("auto_supervision_messages").jsonPrimitive.boolean)

        val emptyUpdate = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("auto_supervision_mode" in emptyUpdate)
        assertFalse("auto_supervision_messages" in emptyUpdate)
    }

    @Test fun supervisionDigestFieldsDecodeOnlyWhenPresentAndWriteSparseUpdates() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.supervisionDigestEnabled)
        assertNull(older.supervisionBatchMinutes)
        assertNull(older.supervisionTodoIntervalMinutes)
        assertNull(older.supervisionDedupWindowMinutes)

        val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("supervision_digest_enabled", true)
            put("supervision_batch_minutes", 15)
            put("supervision_todo_interval_minutes", 7)
            put("supervision_dedup_window_minutes", 9)
        })
        assertEquals(true, read.supervisionDigestEnabled)
        assertEquals(15, read.supervisionBatchMinutes)
        assertEquals(7, read.supervisionTodoIntervalMinutes)
        assertEquals(9, read.supervisionDedupWindowMinutes)

        val update = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(supervisionDigestEnabled = true, supervisionBatchMinutes = 15),
        ).jsonObject
        assertEquals(setOf("supervision_digest_enabled", "supervision_batch_minutes"), update.keys)
        assertEquals(true, update.getValue("supervision_digest_enabled").jsonPrimitive.boolean)
        assertEquals(15, update.getValue("supervision_batch_minutes").jsonPrimitive.int)
        assertFalse("supervision_todo_interval_minutes" in update)
    }

    @Test fun standingMemoryBytesDecodesKnownUnknownAbsentAndWritesExactBytes() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.memoryExtensionStandingBytes)

        for ((wire, expected) in listOf(
            4096 to StandingMemoryBytes.Kb4,
            8192 to StandingMemoryBytes.Kb8,
            16384 to StandingMemoryBytes.Kb16,
            32768 to StandingMemoryBytes.Unknown(32768),
        )) {
            val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
                put("memory_extension_standing_bytes", wire)
            })
            assertEquals(expected, read.memoryExtensionStandingBytes)
            assertEquals(wire, read.memoryExtensionStandingBytes?.bytes)
        }

        val update = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(memoryExtensionStandingBytes = StandingMemoryBytes.Kb8),
        ).jsonObject
        assertEquals(setOf("memory_extension_standing_bytes"), update.keys)
        assertEquals(8192, update.getValue("memory_extension_standing_bytes").jsonPrimitive.int)

        val emptyUpdate = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("memory_extension_standing_bytes" in emptyUpdate)
    }

    @Test fun memoryDreamingDecodesBooleanOrAbsentAndWritesSparseUpdate() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.memoryDreaming)
        val explicitNull = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("memory_dreaming", kotlinx.serialization.json.JsonNull)
        })
        assertNull(explicitNull.memoryDreaming)

        for (value in listOf(false, true)) {
            val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
                put("memory_dreaming", value)
            })
            assertEquals(value, read.memoryDreaming)

            val update = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(memoryDreaming = value)).jsonObject
            assertEquals(setOf("memory_dreaming"), update.keys)
            assertEquals(value, update.getValue("memory_dreaming").jsonPrimitive.boolean)
        }

        val emptyUpdate = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("memory_dreaming" in emptyUpdate)
    }

    @Test fun waitUntilDecodesBooleanOrAbsentAndWritesSparseUpdate() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.waitUntil)
        val explicitNull = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("wait_until", kotlinx.serialization.json.JsonNull)
        })
        assertNull(explicitNull.waitUntil)

        for (value in listOf(false, true)) {
            val read = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
                put("wait_until", value)
            })
            assertEquals(value, read.waitUntil)

            val update = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(waitUntil = value)).jsonObject
            assertEquals(setOf("wait_until"), update.keys)
            assertEquals(value, update.getValue("wait_until").jsonPrimitive.boolean)
        }

        val emptyUpdate = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("wait_until" in emptyUpdate)
    }

    @Test fun orchestrationPolicyDecodesKnownUnknownAbsentAndWritesSparseUpdate() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.orchestrationPolicy)
        assertNull(older.effectiveOrchestrationPolicy)

        val blank = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "")
        })
        assertEquals(OrchestrationPolicy.Unknown(""), blank.orchestrationPolicy)
        assertNull(blank.effectiveOrchestrationPolicy)

        val guided = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "guided")
        })
        assertEquals(OrchestrationPolicy.Guided, guided.orchestrationPolicy)
        assertEquals(OrchestrationPolicy.Guided, guided.effectiveOrchestrationPolicy)

        // An older hub can still report the retired model_led: it parses (never offered, never written by this app).
        val modelLed = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "model_led")
        })
        @Suppress("DEPRECATION")
        assertEquals(OrchestrationPolicy.ModelLed, modelLed.orchestrationPolicy)
        assertEquals("model_led", modelLed.effectiveOrchestrationPolicy?.wire)
        assertEquals(listOf(OrchestrationPolicy.Guided, OrchestrationPolicy.Autonomous), OrchestrationPolicy.OPTIONS)
        assertNull(guided.orchestrationPolicyNotice)
        val migrated = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "guided")
            put("orchestration_policy_notice", "model_led_retired")
        })
        assertEquals(OrchestrationPolicy.Guided, migrated.effectiveOrchestrationPolicy)
        assertEquals("model_led_retired", migrated.orchestrationPolicyNotice)

        val autonomous = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "autonomous")
        })
        assertEquals(OrchestrationPolicy.Autonomous, autonomous.orchestrationPolicy)
        assertEquals(OrchestrationPolicy.Autonomous, autonomous.effectiveOrchestrationPolicy)

        val future = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "custom_future")
        })
        assertEquals(OrchestrationPolicy.Unknown("custom_future"), future.orchestrationPolicy)
        assertEquals(OrchestrationPolicy.Unknown("custom_future"), future.effectiveOrchestrationPolicy)

        for (policy in OrchestrationPolicy.OPTIONS) {
            val update = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(orchestrationPolicy = policy)).jsonObject
            assertEquals(setOf("orchestration_policy"), update.keys)
            assertEquals(policy.wire, update.getValue("orchestration_policy").jsonPrimitive.content)
        }

        val confirmedAutonomous = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Autonomous, confirmAutonomous = true),
        ).jsonObject
        assertEquals(setOf("orchestration_policy", "confirm_autonomous"), confirmedAutonomous.keys)
        assertEquals("autonomous", confirmedAutonomous.getValue("orchestration_policy").jsonPrimitive.content)
        assertEquals("true", confirmedAutonomous.getValue("confirm_autonomous").jsonPrimitive.content)

        val emptyUpdate = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("orchestration_policy" in emptyUpdate)
        assertFalse("confirm_autonomous" in emptyUpdate)
    }

    @Test fun promptSlimSwitchesDecodeOrAbsentAndWriteSparseUpdates() {
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { put("orchestration_policy", "guided") })
        assertNull(older.promptRuntimeSlim)
        assertNull(older.promptContextDedup)
        assertNull(older.promptWorkerSlim)
        assertNull(older.scheduleConclusionRelay)
        assertNull(older.scheduleLauncherFallback)

        val modern = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("orchestration_policy", "guided")
            put("prompt_runtime_slim", true)
            put("prompt_context_dedup", false)
            put("prompt_worker_slim", true)
            put("schedule_conclusion_relay", true)
            put("schedule_launcher_fallback", true)
        })
        assertEquals(true, modern.scheduleConclusionRelay)
        assertEquals(true, modern.scheduleLauncherFallback)
        assertEquals(true, modern.promptRuntimeSlim)
        assertEquals(false, modern.promptContextDedup)
        assertEquals(true, modern.promptWorkerSlim)

        for ((update, key) in listOf(
            AssistantConfigUpdate(promptRuntimeSlim = true) to "prompt_runtime_slim",
            AssistantConfigUpdate(promptContextDedup = false) to "prompt_context_dedup",
            AssistantConfigUpdate(promptWorkerSlim = true) to "prompt_worker_slim",
            AssistantConfigUpdate(scheduleConclusionRelay = true) to "schedule_conclusion_relay",
            AssistantConfigUpdate(scheduleLauncherFallback = true) to "schedule_launcher_fallback",
        )) {
            val body = JsonCodec.encodeToJsonElement(update).jsonObject
            assertEquals(setOf(key), body.keys)
        }
        assertEquals("""{"prompt_context_dedup":false}""", JsonCodec.encodeToString(AssistantConfigUpdate(promptContextDedup = false)))

        // A policy switch never carries the prompt slimming switches.
        val policy = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Autonomous, confirmAutonomous = true),
        ).jsonObject
        assertEquals(setOf("orchestration_policy", "confirm_autonomous"), policy.keys)
        val empty = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("prompt_runtime_slim" in empty || "prompt_context_dedup" in empty || "prompt_worker_slim" in empty)
        assertFalse("schedule_conclusion_relay" in empty)
        assertFalse("schedule_launcher_fallback" in empty)
    }

    @Test fun assistantConfigIgnoresRetiredIntegrationsAndTodosV2FlagsWhileKeepingAttentionPrefs() {
        val withFlags = JsonCodec.decodeFromString<AssistantConfig>(
            """{"manager":"work","timezone":"UTC","integrations_v2":true,"todos_v2":true,"todos_v2_auto_seen":"subtasks","todos_v2_pending_review_sla_hours":12,"todos_v2_can_wait_sla_hours":72,"todos_v2_fold_children":false,"todos_v2_quiet_hours":"23:00-07:00","todos_v2_digest_window_minutes":30}""",
        )
        val withoutFlags = JsonCodec.decodeFromString<AssistantConfig>(
            """{"manager":"work","timezone":"UTC","todos_v2_auto_seen":"subtasks","todos_v2_pending_review_sla_hours":12,"todos_v2_can_wait_sla_hours":72,"todos_v2_fold_children":false,"todos_v2_quiet_hours":"23:00-07:00","todos_v2_digest_window_minutes":30}""",
        )
        assertEquals(withFlags, withoutFlags)
        assertEquals("subtasks", withoutFlags.todosV2AutoSeen)
        assertEquals(12, withoutFlags.todosV2PendingReviewSlaHours)
        assertEquals(72, withoutFlags.todosV2CanWaitSlaHours)
        assertEquals(false, withoutFlags.todosV2FoldChildren)
        assertEquals("23:00-07:00", withoutFlags.todosV2QuietHours)
        assertEquals(30, withoutFlags.todosV2DigestWindowMinutes)
    }

    @Test fun labsFlagsAndExpectedCasFieldsDecodeStrictlyAndSerializeSparsely() {
        val olderHub = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(olderHub.timelineHighlights)
        assertNull(olderHub.agentsHighlights)
        assertFalse(olderHub.timelineHighlightsEnabled)
        assertFalse(olderHub.agentsHighlightsEnabled)

        // Malformed non-boolean values degrade safely to null rather than crashing config reads.
        val malformed = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("todos_v2", 1)
            put("timeline_highlights", buildJsonObject { })
            put("agents_highlights", JsonNull)
        })
        assertNull(malformed.timelineHighlights)
        assertNull(malformed.agentsHighlights)

        val modern = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("timeline_highlights", true)
            put("agents_highlights", false)
        })
        assertEquals(true, modern.timelineHighlights)
        assertEquals(false, modern.agentsHighlights)
        assertTrue(modern.timelineHighlightsEnabled)
        assertFalse(modern.agentsHighlightsEnabled)

        val timelineCas = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(timelineHighlights = true, expectedTimelineHighlights = false),
        ).jsonObject
        assertEquals(setOf("timeline_highlights", "expected_timeline_highlights"), timelineCas.keys)
        assertEquals(true, timelineCas.getValue("timeline_highlights").jsonPrimitive.boolean)
        assertEquals(false, timelineCas.getValue("expected_timeline_highlights").jsonPrimitive.boolean)

        val agentsCas = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(agentsHighlights = true, expectedAgentsHighlights = false),
        ).jsonObject
        assertEquals(setOf("agents_highlights", "expected_agents_highlights"), agentsCas.keys)
        assertEquals(true, agentsCas.getValue("agents_highlights").jsonPrimitive.boolean)
        assertEquals(false, agentsCas.getValue("expected_agents_highlights").jsonPrimitive.boolean)

        val empty = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertTrue(empty.isEmpty())

        val snapshot = AssistantSnapshot(
            timelineHighlights = false,
            agentsHighlights = true,
        )
        assertFalse(snapshot.timelineHighlightsEnabled)
        assertTrue(snapshot.agentsHighlightsEnabled)

        val codedConflict = object : Exception("changed"), HubCodedFailure {
            override val status: Int = 409
            override val code: String = ASSISTANT_CONFIGURATION_CONFLICT_CODE
        }
        val other409 = object : Exception("busy"), HubCodedFailure {
            override val status: Int = 409
            override val code: String = "busy"
        }
        assertTrue(isAssistantConfigurationConflict(codedConflict))
        assertTrue(isAssistantConfigurationConflict(AssistantRefused(ASSISTANT_CONFIGURATION_CONFLICT_CODE, "changed")))
        assertFalse(isAssistantConfigurationConflict(other409))
        assertFalse(isAssistantConfigurationConflict(IllegalStateException("network")))
    }

    @Test fun autoCompactFieldsDecodeBoundsAndSerializeSparselyIncludingZero() {
        // Older hub omits all 8 fields safely.
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { put("manager", "assistant") })
        assertNull(older.mainCompactWindow)
        assertNull(older.idleAutoCompact)
        assertNull(older.idleAutoCompactMinutes)
        assertNull(older.idleAutoCompactTokens)
        assertNull(older.agyIdleAutoCompact)
        assertNull(older.agyIdleAutoCompactMinutes)
        assertNull(older.agyIdleAutoCompactTokens)
        assertNull(older.idleReleaseMinutes)
        assertFalse(older.hasAutoCompactSettings)

        // Current hub with main_compact_window unset omits it while returning the other 7 effective fields.
        val unsetMain = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("manager", "assistant")
            put("idle_auto_compact", true)
            put("idle_auto_compact_minutes", 30)
            put("idle_auto_compact_tokens", 300_000)
            put("agy_idle_auto_compact", true)
            put("agy_idle_auto_compact_minutes", 10)
            put("agy_idle_auto_compact_tokens", 200_000)
            put("idle_release_minutes", 20)
        })
        assertNull(unsetMain.mainCompactWindow)
        assertTrue(unsetMain.hasAutoCompactSettings)
        assertEquals(true, unsetMain.idleAutoCompact)
        assertEquals(30, unsetMain.idleAutoCompactMinutes)
        assertEquals(300_000, unsetMain.idleAutoCompactTokens)
        assertEquals(true, unsetMain.agyIdleAutoCompact)
        assertEquals(10, unsetMain.agyIdleAutoCompactMinutes)
        assertEquals(200_000, unsetMain.agyIdleAutoCompactTokens)
        assertEquals(20, unsetMain.idleReleaseMinutes)

        // Full payload including explicit main_compact_window = 0.
        val full = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject {
            put("main_compact_window", 0)
            put("idle_auto_compact", false)
            put("idle_auto_compact_minutes", 45)
            put("idle_auto_compact_tokens", 500_000)
            put("agy_idle_auto_compact", false)
            put("agy_idle_auto_compact_minutes", 15)
            put("agy_idle_auto_compact_tokens", 250_000)
            put("idle_release_minutes", 35)
        })
        assertEquals(0, full.mainCompactWindow)
        assertEquals(false, full.idleAutoCompact)
        assertEquals(45, full.idleAutoCompactMinutes)
        assertEquals(500_000, full.idleAutoCompactTokens)
        assertEquals(false, full.agyIdleAutoCompact)
        assertEquals(15, full.agyIdleAutoCompactMinutes)
        assertEquals(250_000, full.agyIdleAutoCompactTokens)
        assertEquals(35, full.idleReleaseMinutes)

        // Bounds match server validation.
        assertEquals(400_000, AutoCompactBounds.DEFAULT_MAIN_COMPACT_WINDOW)
        assertTrue(AutoCompactBounds.isValidMainCompactWindow(0))
        assertFalse(AutoCompactBounds.isValidMainCompactWindow(99_999))
        assertTrue(AutoCompactBounds.isValidMainCompactWindow(100_000))
        assertTrue(AutoCompactBounds.isValidMainCompactWindow(10_000_000))
        assertFalse(AutoCompactBounds.isValidMainCompactWindow(10_000_001))

        assertEquals(30, AutoCompactBounds.DEFAULT_IDLE_AUTO_COMPACT_MINUTES)
        assertEquals(10, AutoCompactBounds.DEFAULT_AGY_IDLE_AUTO_COMPACT_MINUTES)
        assertFalse(AutoCompactBounds.isValidIdleMinutes(0))
        assertTrue(AutoCompactBounds.isValidIdleMinutes(1))
        assertTrue(AutoCompactBounds.isValidIdleMinutes(1_440))
        assertFalse(AutoCompactBounds.isValidIdleMinutes(1_441))
        assertTrue(AutoCompactBounds.isValidAgyIdleMinutes(1))
        assertTrue(AutoCompactBounds.isValidAgyIdleMinutes(1_440))
        assertFalse(AutoCompactBounds.isValidAgyIdleMinutes(0))

        assertEquals(300_000, AutoCompactBounds.DEFAULT_IDLE_AUTO_COMPACT_TOKENS)
        assertEquals(200_000, AutoCompactBounds.DEFAULT_AGY_IDLE_AUTO_COMPACT_TOKENS)
        assertFalse(AutoCompactBounds.isValidIdleTokens(9_999))
        assertTrue(AutoCompactBounds.isValidIdleTokens(10_000))
        assertTrue(AutoCompactBounds.isValidIdleTokens(10_000_000))
        assertFalse(AutoCompactBounds.isValidIdleTokens(10_000_001))
        assertTrue(AutoCompactBounds.isValidAgyIdleTokens(10_000))
        assertTrue(AutoCompactBounds.isValidAgyIdleTokens(10_000_000))
        assertFalse(AutoCompactBounds.isValidAgyIdleTokens(9_999))

        assertEquals(20, AutoCompactBounds.DEFAULT_IDLE_RELEASE_MINUTES)
        assertFalse(AutoCompactBounds.isValidIdleReleaseMinutes(4))
        assertTrue(AutoCompactBounds.isValidIdleReleaseMinutes(5))
        assertTrue(AutoCompactBounds.isValidIdleReleaseMinutes(55))
        assertFalse(AutoCompactBounds.isValidIdleReleaseMinutes(56))

        // Sparse updates omit null fields and explicitly serialize main_compact_window = 0.
        assertTrue(JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject.isEmpty())
        val zeroReset = JsonCodec.encodeToJsonElement(AssistantConfigUpdate(mainCompactWindow = 0)).jsonObject
        assertEquals(setOf("main_compact_window"), zeroReset.keys)
        assertEquals(0, zeroReset.getValue("main_compact_window").jsonPrimitive.int)
        assertEquals("""{"main_compact_window":0}""", JsonCodec.encodeToString(AssistantConfigUpdate(mainCompactWindow = 0)))

        val sparse = JsonCodec.encodeToJsonElement(
            AssistantConfigUpdate(
                idleAutoCompact = false,
                agyIdleAutoCompactMinutes = 25,
                idleReleaseMinutes = 30,
            ),
        ).jsonObject
        assertEquals(setOf("idle_auto_compact", "agy_idle_auto_compact_minutes", "idle_release_minutes"), sparse.keys)
        assertEquals(false, sparse.getValue("idle_auto_compact").jsonPrimitive.boolean)
        assertEquals(25, sparse.getValue("agy_idle_auto_compact_minutes").jsonPrimitive.int)
        assertEquals(30, sparse.getValue("idle_release_minutes").jsonPrimitive.int)
    }

    @Test fun acceptLandingGuardsDecodeStrictlyDefaultOffAndWriteSparseUpdates() {
        // Older hub omitting all three fields decodes safely to null with effective default false.
        val older = JsonCodec.decodeFromJsonElement<AssistantConfig>(buildJsonObject { })
        assertNull(older.acceptGoalLandingCheck)
        assertNull(older.acceptUnlandedFollowupRequired)
        assertNull(older.handoffRequiresStructure)
        assertFalse(older.acceptGoalLandingCheckEnabled)
        assertFalse(older.acceptUnlandedFollowupRequiredEnabled)
        assertFalse(older.handoffRequiresStructureEnabled)

        // Explicit nulls and malformed non-boolean payloads degrade cleanly to null / false.
        val malformed = JsonCodec.decodeFromJsonElement<AssistantConfig>(
            buildJsonObject {
                put("accept_goal_landing_check", kotlinx.serialization.json.JsonNull)
                put("accept_unlanded_followup_required", "true")
                put("handoff_requires_structure", 1)
            },
        )
        assertNull(malformed.acceptGoalLandingCheck)
        assertNull(malformed.acceptUnlandedFollowupRequired)
        assertNull(malformed.handoffRequiresStructure)
        assertFalse(malformed.acceptGoalLandingCheckEnabled)
        assertFalse(malformed.acceptUnlandedFollowupRequiredEnabled)
        assertFalse(malformed.handoffRequiresStructureEnabled)

        // Supporting hub reporting explicit false/true decodes each switch independently.
        val modern = JsonCodec.decodeFromJsonElement<AssistantConfig>(
            buildJsonObject {
                put("accept_goal_landing_check", true)
                put("accept_unlanded_followup_required", false)
                put("handoff_requires_structure", true)
            },
        )
        assertEquals(true, modern.acceptGoalLandingCheck)
        assertEquals(false, modern.acceptUnlandedFollowupRequired)
        assertEquals(true, modern.handoffRequiresStructure)
        assertTrue(modern.acceptGoalLandingCheckEnabled)
        assertFalse(modern.acceptUnlandedFollowupRequiredEnabled)
        assertTrue(modern.handoffRequiresStructureEnabled)

        // Each update writes only its own JSON key (sparse update, never clears sibling fields).
        for ((update, key, expected) in listOf(
            Triple(AssistantConfigUpdate(acceptGoalLandingCheck = true), "accept_goal_landing_check", true),
            Triple(AssistantConfigUpdate(acceptGoalLandingCheck = false), "accept_goal_landing_check", false),
            Triple(AssistantConfigUpdate(acceptUnlandedFollowupRequired = true), "accept_unlanded_followup_required", true),
            Triple(AssistantConfigUpdate(acceptUnlandedFollowupRequired = false), "accept_unlanded_followup_required", false),
            Triple(AssistantConfigUpdate(handoffRequiresStructure = true), "handoff_requires_structure", true),
            Triple(AssistantConfigUpdate(handoffRequiresStructure = false), "handoff_requires_structure", false),
        )) {
            val encoded = JsonCodec.encodeToJsonElement(update).jsonObject
            assertEquals(setOf(key), encoded.keys)
            assertEquals(expected, encoded.getValue(key).jsonPrimitive.boolean)
        }

        val empty = JsonCodec.encodeToJsonElement(AssistantConfigUpdate()).jsonObject
        assertFalse("accept_goal_landing_check" in empty)
        assertFalse("accept_unlanded_followup_required" in empty)
        assertFalse("handoff_requires_structure" in empty)
    }
}
