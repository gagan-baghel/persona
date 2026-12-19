package persona.core.domain.rewind

import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ConversationBranch
import persona.core.contracts.FeedItem
import persona.core.contracts.Item
import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.TailBranch
import persona.core.domain.FixtureReader

/** Replays every shared contract case in `spec/fixtures/rewind-edit/` (#18238). */
class RewindEditFixturesTest {
    @Test fun eligibilityFixturesMatchContract() {
        fun FixtureReader.Case.name() = value.getValue("name").jsonPrimitive.content
        val base = FixtureReader.read("rewind-edit").filter { it.file == "eligibility.json" }
        // Replace matching cases and append new ones, as the web runner does for #22457.
        val overlay = FixtureReader.read("rewind-edit/assistant-offline").filter { it.file == "eligibility.json" }
        assertTrue("Expected Assistant offline overlay cases", overlay.isNotEmpty())
        val replacements = overlay.associateBy { it.name() }
        val baseNames = base.map { it.name() }.toSet()
        val cases = base.map { replacements[it.name()] ?: it } + overlay.filter { it.name() !in baseNames }
        assertTrue("Expected eligibility fixture cases", cases.isNotEmpty())
        for (entry in cases) {
            val name = entry.name()
            val inputObj = entry.value.getValue("input").jsonObject
            val sessionObj = inputObj.getValue("session").jsonObject
            val itemObj = inputObj.getValue("item").jsonObject
            val capsElement = sessionObj["capabilities"]
            val caps = if (capsElement == null || capsElement is JsonNull) null
                else JsonCodec.decodeFromJsonElement<SessionCapabilities>(capsElement)
            val input = RewindEligibilityInput(
                viewerRole = inputObj.getValue("viewer_role").jsonPrimitive.content,
                sessionId = sessionObj.getValue("session_id").jsonPrimitive.content,
                assistant = sessionObj.getValue("assistant").jsonPrimitive.boolean,
                agent = sessionObj["agent"]?.takeUnless { it is JsonNull }?.jsonPrimitive?.contentOrNull,
                sourceKind = sessionObj["source_kind"]?.takeUnless { it is JsonNull }?.jsonPrimitive?.contentOrNull,
                isSubagent = sessionObj.getValue("is_subagent").jsonPrimitive.boolean,
                guest = sessionObj.getValue("guest").jsonPrimitive.boolean,
                archived = sessionObj.getValue("archived").jsonPrimitive.boolean,
                readOnly = sessionObj.getValue("read_only").jsonPrimitive.boolean,
                state = sessionObj.getValue("state").jsonPrimitive.content,
                starting = sessionObj.getValue("starting").jsonPrimitive.boolean,
                pendingInteractions = sessionObj.getValue("pending_interactions").jsonPrimitive.int,
                hasQueuedMessages = sessionObj.getValue("has_queued_messages").jsonPrimitive.boolean,
                hasPendingInput = sessionObj.getValue("has_pending_input").jsonPrimitive.boolean,
                switching = sessionObj.getValue("switching").jsonPrimitive.boolean,
                localSending = sessionObj.getValue("local_sending").jsonPrimitive.boolean,
                capabilities = caps,
                itemRole = itemObj.getValue("role").jsonPrimitive.content,
                itemKind = itemObj.getValue("kind").jsonPrimitive.content,
                itemHasImages = itemObj.getValue("has_images").jsonPrimitive.boolean,
                itemImageOnly = itemObj.getValue("image_only").jsonPrimitive.boolean,
                itemQueued = itemObj.getValue("queued").jsonPrimitive.boolean,
                itemWake = itemObj.getValue("wake").jsonPrimitive.boolean,
                itemFrom = itemObj.getValue("from").jsonPrimitive.content,
                itemInjected = itemObj.getValue("injected").jsonPrimitive.boolean,
                itemSourceKind = itemObj.getValue("source_kind").jsonPrimitive.content,
                itemBeforeCompact = itemObj.getValue("before_compact").jsonPrimitive.boolean,
                itemRetiredSegment = itemObj.getValue("retired_segment").jsonPrimitive.boolean,
            )
            val got = Rewind.evaluate(input)
            val expected = entry.value.getValue("expected").jsonObject
            assertEquals("$name: show_edit_action", expected.getValue("show_edit_action").jsonPrimitive.boolean, got.showEditAction)
            assertEquals("$name: action_label", expected.getValue("action_label").jsonPrimitive.content, got.actionLabel.wire)
            assertEquals("$name: can_edit_in_place", expected.getValue("can_edit_in_place").jsonPrimitive.boolean, got.canEditInPlace)
            assertEquals("$name: can_rewind", expected.getValue("can_rewind").jsonPrimitive.boolean, got.canRewind)
            assertEquals("$name: can_rewind_code", expected.getValue("can_rewind_code").jsonPrimitive.boolean, got.canRewindCode)
            assertEquals(
                "$name: block_reason",
                expected["block_reason"]?.takeUnless { it is JsonNull }?.jsonPrimitive?.contentOrNull,
                got.blockReason?.wire,
            )
            assertEquals(
                "$name: confirm_notice",
                expected["confirm_notice"]?.takeUnless { it is JsonNull }?.jsonPrimitive?.contentOrNull,
                got.confirmNotice?.wire,
            )
        }
    }

    @Test fun branchViewFixturesMatchContract() {
        val cases = FixtureReader.read("rewind-edit").filter { it.file == "branch_view.json" }
        assertTrue("Expected branch_view fixture cases", cases.isNotEmpty())
        for (entry in cases) {
            val name = entry.value.getValue("name").jsonPrimitive.content
            val inputObj = entry.value.getValue("input").jsonObject
            val activeItems = JsonCodec.decodeFromJsonElement<List<Item>>(inputObj.getValue("active_items"))
            val activeFeed = JsonCodec.decodeFromJsonElement<List<FeedItem>>(inputObj.getValue("active_feed"))
            val tailBranches = JsonCodec.decodeFromJsonElement<List<TailBranch>>(inputObj.getValue("tail_branches"))
            val payloads = inputObj.getValue("branch_payloads").jsonObject.mapValues { (_, value) ->
                JsonCodec.decodeFromJsonElement<ConversationBranch>(value)
            }
            val selectedObj = inputObj["selected_branch"]?.takeUnless { it is JsonNull }?.jsonObject
            val selected = selectedObj?.let {
                SelectedBranch(
                    groupId = it.getValue("group_id").jsonPrimitive.content,
                    branchId = it.getValue("branch_id").jsonPrimitive.content,
                )
            }
            val got = BranchView.resolve(
                activeItems = activeItems,
                activeFeed = activeFeed,
                tailBranches = tailBranches,
                branchPayloads = payloads,
                selectedBranch = selected,
            )
            val expected = entry.value.getValue("expected").jsonObject
            assertEquals("$name: viewing_history", expected.getValue("viewing_history").jsonPrimitive.boolean, got.viewingHistory)
            assertEquals("$name: composer_read_only", expected.getValue("composer_read_only").jsonPrimitive.boolean, got.composerReadOnly)
            assertEquals(
                "$name: visible_item_ids",
                expected.getValue("visible_item_ids").jsonArray.map { it.jsonPrimitive.content },
                got.visibleItems.map { it.id },
            )
            assertEquals(
                "$name: visible_feed_ids",
                expected.getValue("visible_feed_ids").jsonArray.map { it.jsonPrimitive.content },
                got.visibleFeed.map { it.id },
            )
            val expectedBanner = expected["banner"]?.takeUnless { it is JsonNull }?.jsonObject?.let {
                BranchBanner(
                    versionIndex = it.getValue("version_index").jsonPrimitive.int,
                    total = it.getValue("total").jsonPrimitive.int,
                    returnVersionIndex = it.getValue("return_version_index").jsonPrimitive.int,
                )
            }
            assertEquals("$name: banner", expectedBanner, got.banner)
            val expectedSwitchers = expected.getValue("switchers").jsonObject.mapValues { (_, value) ->
                val obj = value as JsonObject
                BranchSwitcher(
                    groupId = obj.getValue("group_id").jsonPrimitive.content,
                    currentIndex = obj.getValue("current_index").jsonPrimitive.int,
                    total = obj.getValue("total").jsonPrimitive.int,
                    canPrev = obj.getValue("can_prev").jsonPrimitive.boolean,
                    canNext = obj.getValue("can_next").jsonPrimitive.boolean,
                )
            }
            assertEquals("$name: switchers", expectedSwitchers, got.switchers)
            val expectedDisclosure = expected["tail_disclosure"]?.takeUnless { it is JsonNull }?.jsonObject?.let {
                TailDisclosure(
                    count = it.getValue("count").jsonPrimitive.int,
                    branchIds = it.getValue("branch_ids").jsonArray.map { id -> id.jsonPrimitive.content },
                )
            }
            assertEquals("$name: tail_disclosure", expectedDisclosure, got.tailDisclosure)
        }
    }
}
