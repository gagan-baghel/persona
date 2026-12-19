package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.MachineComputer
import persona.core.contracts.parseTime
import persona.core.contracts.pushManager
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.HubLauncher
import persona.core.contracts.api.ExtensionConfigRejected
import persona.core.contracts.api.ExtensionSettingsMoved
import persona.core.contracts.api.ExtensionAuth
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionHasDependents
import persona.core.contracts.api.ExtensionFailedMember
import persona.core.contracts.api.ExtensionPartialUninstall
import persona.core.contracts.api.ExtensionRemoval
import persona.core.contracts.api.ExtensionManagement
import persona.core.contracts.api.unpinned
import persona.core.contracts.api.ExtensionNodeState
import persona.core.contracts.api.ExtensionPermission
import persona.core.contracts.api.ExtensionUpgrade
import persona.core.contracts.api.ExtensionUpgradeNote
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.generated.ExtensionScheduleState
import persona.core.contracts.generated.ExtensionScheduleView
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.Status
import persona.core.designsystem.failureReasonText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import java.time.ZoneId
import java.util.Locale

// Settings › Extensions (docs/extensions/extensions.md "App: Settings › Extensions"): the words, the draft of an extension's configuration, and the two
// pages' models. The pages are in ExtensionsScreen.kt.

/** What an extension is called and says in the settings. */
internal object ExtensionText {
    /** Running or idle until something needs it (stopped) is all one to the user: it is on. */
    fun state(res: Resources, p: HubExtension): String =
        nodeStatusNote(res, p) ?: when (p.status) {
            "running", "stopped" -> res.getString(R.string.settings_ext_state_on)
            "starting" -> res.getString(R.string.settings_ext_state_starting)
            "needs_setup" -> res.getString(R.string.settings_ext_state_needs_setup)
            "disabled" -> res.getString(R.string.settings_ext_state_off)
            "incompatible" -> res.getString(R.string.settings_ext_state_incompatible)
            "error" -> res.getString(R.string.settings_ext_state_error)
            else -> res.getString(R.string.settings_ext_state_unknown)
        }

    /**
     * One line for an extension whose work happens on computers, from the hub's aggregate: "Running on 2 machines",
     * with the abnormal or offline count when there is one. Null without a node summary, so the hub-process wording stands.
     * The hub ships node_status only while the aggregate drives status, so each headline count is non-zero.
     */
    fun nodeStatusNote(res: Resources, p: HubExtension): String? {
        val s = p.nodeStatus ?: return null
        if (s.total == 0) return null
        fun q(plural: Int, count: Int) = res.getQuantityString(plural, count, count)
        fun offline() = if (s.offline > 0) " · " + q(R.plurals.settings_ext_node_offline, s.offline) else ""
        return when (p.status) {
            "running" -> buildList {
                add(q(R.plurals.settings_ext_node_running, s.running))
                if (s.abnormal > 0) add(q(R.plurals.settings_ext_node_abnormal, s.abnormal))
                if (s.offline > 0) add(q(R.plurals.settings_ext_node_offline, s.offline))
            }.joinToString(" · ")
            "error" -> buildList {
                add(q(R.plurals.settings_ext_node_abnormal, s.abnormal))
                if (s.offline > 0) add(q(R.plurals.settings_ext_node_offline, s.offline))
            }.joinToString(" · ")
            "starting" -> q(R.plurals.settings_ext_node_starting, s.starting) + offline()
            "stopped" ->
                // All offline: no machine is merely stopped, so the offline count is the headline rather than "Stopped on 0".
                if (s.stopped == 0 && s.offline > 0) {
                    q(R.plurals.settings_ext_node_offline, s.offline)
                } else {
                    q(R.plurals.settings_ext_node_stopped, s.stopped) + offline()
                }
            else -> null
        }
    }

    /** Whether an enabled extension's program runs right now (the detail page's small print); null for any other state. */
    fun runNote(res: Resources, p: HubExtension, packMembersFollow: Boolean = false): String? = when {
        p.nodeStatus != null -> null // the node status line already says where it runs
        p.kind == "extension_pack" -> res.getString(if (packMembersFollow) R.string.settings_ext_run_pack_members_follow else R.string.settings_ext_run_pack)
        p.status == "running" -> res.getString(R.string.settings_ext_run_running)
        p.status == "stopped" -> res.getString(R.string.settings_ext_run_idle)
        else -> null
    }

    /** The Enabled switch's explanation, matching the web's pack decisions and the older-hub fallback. */
    fun enabledFooter(res: Resources, detail: ExtensionDetail, memberNames: Map<String, String> = emptyMap()): String {
        if (detail.extensionPack.isEmpty()) return res.getString(R.string.settings_extension_enabled_note)
        if (!detail.packMembersFollow) return res.getString(R.string.settings_ext_enable_footer_pack_alone)
        if (detail.extension.enabled == false && detail.packOff.isNotEmpty()) {
            val names = detail.packOff.joinToString(res.getString(R.string.settings_ext_list_separator)) { id ->
                memberNames[id]?.takeIf { it.isNotBlank() } ?: id
            }
            return res.getString(R.string.settings_ext_enable_footer_pack_off, names)
        }
        return res.getString(R.string.settings_ext_enable_footer_pack)
    }

    /** Broken: drawn in the danger colour, not as a status dot. */
    fun isProblem(p: HubExtension): Boolean = p.status == "error" || p.status == "incompatible"

    /** The dot beside the state: green on (running or idle), amber waiting on the user, blue starting, grey otherwise. */
    fun status(p: HubExtension): Status = when (p.status) {
        "running", "stopped" -> Status.Unread
        "needs_setup" -> Status.NeedsYou
        "starting" -> Status.Working
        else -> Status.Offline
    }

    /** What asking before switching off [name]'s dependents with it says (#5192); unnamed when only an operation's error_code said so (#5611). */
    /**
     * What an uninstall says when it is done (#1154): with its members, how many went with it as the hub counted them
     * ([removal]); null after an operation, which ends only once every member is gone; none from a hub that doesn't say.
     */
    fun uninstalled(res: Resources, name: String, members: Boolean, removal: ExtensionRemoval? = null, stepped: Boolean = false): String {
        if (!members) return res.getString(R.string.settings_ext_uninstalled, name)
        if (stepped) return res.getString(R.string.settings_ext_uninstalled_with_members, name)
        val removed = removal?.removedMembers ?: return res.getString(R.string.settings_ext_uninstalled_members_unknown, name)
        return res.getQuantityString(R.plurals.settings_ext_uninstalled_members, removed.size, name, removed.size)
    }

    /**
     * The partial-uninstall dialog's lines: what went, what didn't (with the hub's reason) and what wasn't tried, each
     * member by its name in [names] (its id when the name isn't known).
     */
    fun partial(res: Resources, partial: PackPartial, name: String, names: Map<String, String> = emptyMap()): String {
        val separator = res.getString(R.string.settings_ext_list_separator)
        fun named(id: String) = names[id] ?: id
        return buildList {
            add(res.getString(R.string.settings_ext_partial_text, name))
            if (partial.removed.isNotEmpty()) add(res.getString(R.string.settings_ext_partial_removed, partial.removed.joinToString(separator, transform = ::named)))
            if (partial.failed.isNotEmpty()) add(res.getString(R.string.settings_ext_partial_failed,
                partial.failed.joinToString(separator) { f -> if (f.error.isBlank()) named(f.id) else res.getString(R.string.settings_ext_partial_failed_item, named(f.id), f.error) }))
            if (partial.remaining.isNotEmpty()) add(res.getString(R.string.settings_ext_partial_remaining, partial.remaining.joinToString(separator, transform = ::named)))
        }.joinToString("\n\n")
    }

    fun cascade(res: Resources, ask: ExtensionCascade, name: String): String =
        if (ask.names.isEmpty()) res.getString(R.string.settings_ext_dependents_unnamed, name)
        else res.getString(R.string.settings_ext_dependents_text, ask.names.joinToString(res.getString(R.string.settings_ext_list_separator)), name)

    fun source(res: Resources, s: String?): String? = when (s) {
        "builtin" -> res.getString(R.string.settings_ext_source_builtin)
        "hub.json" -> "manager.json"
        "installed" -> res.getString(R.string.settings_ext_source_installed)
        else -> null
    }

    fun point(res: Resources, name: String): String = when (name) {
        "connectors" -> res.getString(R.string.settings_ext_point_connectors)
        "channel" -> res.getString(R.string.settings_ext_point_channel)
        "voice" -> res.getString(R.string.settings_ext_point_voice)
        "ui" -> res.getString(R.string.settings_ext_point_ui)
        "quota" -> res.getString(R.string.settings_ext_point_quota)
        "providers" -> res.getString(R.string.settings_ext_point_providers)
        "events" -> res.getString(R.string.settings_ext_point_events)
        "assistant" -> res.getString(R.string.settings_ext_point_assistant)
        "api" -> res.getString(R.string.settings_ext_point_api)
        "skills" -> res.getString(R.string.settings_ext_point_skills)
        "prompts" -> res.getString(R.string.settings_ext_point_prompts)
        "themes" -> res.getString(R.string.settings_ext_point_themes)
        "triage_templates" -> res.getString(R.string.settings_ext_point_triage_templates)
        "agent_filters" -> res.getString(R.string.settings_ext_point_agent_filters)
        "computer" -> res.getString(R.string.settings_ext_point_computer)
        "browser" -> res.getString(R.string.settings_ext_point_browser)
        "widgets" -> res.getString(R.string.settings_ext_point_widgets)
        "shortcuts" -> res.getString(R.string.settings_ext_point_shortcuts)
        "schedules" -> res.getString(R.string.settings_ext_point_schedules)
        "notification_categories" -> res.getString(R.string.settings_ext_point_notification_categories)
        else -> name
    }

    /** The detail's state line: the state, the version, where it came from. */
    fun stateLine(res: Resources, p: HubExtension): String =
        listOfNotNull(state(res, p), p.version?.takeIf { it.isNotBlank() }, source(res, p.source)).joinToString(" · ")

    /** Settings' row: how many, and how many need the user; null before the list is in. */
    fun listSummary(res: Resources, list: List<HubExtension>?): String? {
        list ?: return null
        if (list.isEmpty()) return res.getString(R.string.settings_ext_summary_none)
        val attention = list.count { it.status == "needs_setup" || isProblem(it) }
        val count = res.getQuantityString(R.plurals.settings_ext_summary_count, list.size, list.size)
        return if (attention > 0) res.getString(R.string.settings_ext_summary_attention, count,
            res.getQuantityString(R.plurals.settings_ext_summary_to_handle, attention, attention)) else count
    }

    /** A field's title, marked when it must be filled and has no default. */
    fun fieldTitle(res: Resources, field: persona.core.contracts.api.ExtensionField): String =
        if (field.required == true && field.fallback == null) res.getString(R.string.settings_ext_field_required, field.label) else field.label

    /** What an empty field shows: the default it falls back to, or "Not set". */
    fun placeholder(res: Resources, field: persona.core.contracts.api.ExtensionField): String {
        val fallback = field.fallback ?: return res.getString(R.string.settings_ext_not_set)
        val text = field.enum?.firstOrNull { it.value == fallback }?.label ?: (fallback as? JsonPrimitive)?.content
        return if (text.isNullOrEmpty()) res.getString(R.string.settings_ext_not_set) else res.getString(R.string.settings_ext_default_value, text)
    }

    fun secretState(res: Resources, secret: persona.core.contracts.api.ExtensionSecret): String {
        secret.reference?.let { reference ->
            if (reference.providerLabel.isNotBlank()) return res.getString(
                R.string.settings_ext_secret_from_provider, reference.providerLabel, reference.reference)
            return reference.title?.takeIf { it.isNotBlank() } ?: reference.reference
        }
        return when {
            secret.set -> secret.hint?.takeIf { it.isNotBlank() }
                ?.let { res.getString(R.string.settings_ext_secret_set_hint, it) }
                ?: res.getString(R.string.settings_ext_secret_set)
            secret.required == true -> res.getString(R.string.settings_ext_secret_required)
            else -> res.getString(R.string.settings_ext_not_set)
        }
    }

    /** An entry card's title: its `name`, else its first nonempty text field, else a localized numbered label. */
    fun entryTitle(res: Resources, list: ExtensionField, entry: JsonObject, index: Int): String {
        val fields = list.items?.fields.orEmpty()
        for (preferred in listOf(true, false)) {
            for (field in fields) {
                if (preferred && field.name != "name") continue
                val value = (entry[field.name] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim()
                if (!value.isNullOrEmpty()) return value
            }
        }
        return res.getString(R.string.settings_ext_entry_untitled, index + 1)
    }

    /** A plain object-list card's title: prefers `prefix` or `name`, else its first nonempty text field, else Entry N. */
    fun objectEntryTitle(res: Resources, list: ExtensionField, entry: JsonObject, index: Int): String {
        val fields = list.items?.fields.orEmpty()
        for (preferred in listOf(true, false)) {
            for (field in fields) {
                if (preferred && field.name != "prefix" && field.name != "name") continue
                val value = (entry[field.name] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim()
                if (!value.isNullOrEmpty()) return value
            }
        }
        return res.getString(R.string.settings_ext_entry_untitled, index + 1)
    }

    /** Compact summary line for a plain object-list item card (`target · launcher · model · effort`). */
    fun objectEntrySummary(res: Resources, entry: JsonObject): String? {
        fun str(name: String) = (entry[name] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim()?.takeIf { it.isNotEmpty() }
        val parts = listOfNotNull(
            str("target"),
            str("launcher"),
            str("model"),
            str("effort")?.let { effortDisplayLabel(res, it) },
        )
        return parts.takeIf { it.isNotEmpty() }?.joinToString(res.getString(R.string.settings_ext_dot_separator))
    }

    /** The secret sheet's title: both entry and secret for a dynamic entry secret, or the secret's own label. */
    fun secretSheetTitle(secret: persona.core.contracts.api.ExtensionSecret, fallbackEntryTitle: String? = null): String {
        if (!secret.isEntrySecret) return secret.label
        val entry = secret.entryTitle?.takeIf { it.isNotBlank() } ?: fallbackEntryTitle?.takeIf { it.isNotBlank() }
        return if (entry != null) "$entry · ${secret.label}" else secret.label
    }

    /** The provider-described item beneath a saved reference, or its raw reference when the provider is gone. */
    fun secretReferenceDetail(secret: persona.core.contracts.api.ExtensionSecret): String? {
        val reference = secret.reference ?: return null
        return if (reference.providerLabel.isNotBlank()) reference.title?.takeIf { it.isNotBlank() }
        else reference.reference.takeIf { reference.title?.isNotBlank() == true && it != reference.title }
    }

    /**
     * The list's line: its state, that a newer version waits for the user's yes (it asks for more), and that it is not
     * signed in (#4507).
     */
    fun listLine(res: Resources, p: HubExtension): String = listOfNotNull(
        state(res, p),
        res.getString(R.string.settings_ext_upgrade_pending).takeIf { p.upgrade?.state == "needs_permission" },
        res.getString(R.string.settings_ext_auth_signed_out).takeIf { p.auth?.needsSignIn == true },
    ).joinToString(res.getString(R.string.settings_ext_dot_separator))

    /** The "Upgrades" group's line under a newer version: what happens to it (the web's upgradeDetail). */
    fun upgradeDetail(res: Resources, u: ExtensionUpgrade): String = when (u.state) {
        // A rename is confirmed for the ID change, not for permissions (#2511).
        "needs_permission" -> if (u.renameTo != null) u.detail?.takeIf { it.isNotBlank() } ?: res.getString(R.string.settings_ext_upgrade_rename, u.id, u.renameTo)
            else morePermissions(res, u.addedPermissions.orEmpty())
        "waiting_idle" -> res.getString(R.string.settings_ext_upgrade_waiting_idle)
        "available" -> res.getString(R.string.settings_ext_upgrade_available)
        "off" -> res.getString(R.string.settings_ext_upgrade_off)
        "skipped" -> res.getString(
            if (u.skippedBy == "user") R.string.settings_ext_upgrade_skipped_user else R.string.settings_ext_upgrade_skipped,
            u.from,
        )
        "failed" -> u.detail?.takeIf { it.isNotBlank() }?.let { res.getString(R.string.settings_ext_upgrade_failed_detail, it) } ?: res.getString(R.string.settings_ext_upgrade_failed)
        "incompatible" -> u.detail?.takeIf { it.isNotBlank() }?.let { res.getString(R.string.settings_ext_upgrade_incompatible_detail, it) } ?: res.getString(R.string.settings_ext_upgrade_incompatible)
        else -> ""
    }

    /** The persisted preference is distinct from the reason automatic upgrades are paused. */
    fun autoUpgradeShown(e: HubExtension): Boolean = e.autoUpgrade ?: false

    /**
     * The Auto-upgrade footer: why the switch does not apply now, by the hub's `auto_upgrade_paused` (docs/extensions/extensions.md);
     * a reason this app does not know says only that it is paused, not that the extension is off (#1895).
     */
    @androidx.annotation.StringRes
    fun upgradeFooter(e: HubExtension): Int = when (e.autoUpgradePaused) {
        null -> R.string.settings_ext_upgrade_footer
        "disabled" -> R.string.settings_ext_upgrade_paused_footer
        "market_removed" -> R.string.settings_ext_upgrade_market_removed_footer
        else -> R.string.settings_ext_upgrade_paused_other_footer
    }

    /** When the line asks something of the user, what its button says (it opens the upgrade in the market); null otherwise. */
    fun upgradeAction(res: Resources, u: ExtensionUpgrade): String? = when (u.state) {
        "needs_permission" -> res.getString(R.string.settings_ext_upgrade_review)
        "off", "skipped", "failed" -> res.getString(R.string.settings_ext_upgrade_go)
        else -> null
    }

    /** Whether the line is drawn as needing attention. */
    fun upgradeAttention(u: ExtensionUpgrade): Boolean = u.state == "needs_permission" || u.state == "skipped"

    /** What a newer version asks for beyond what the user agreed to. */
    fun morePermissions(res: Resources, added: List<ExtensionPermission>): String {
        if (added.isEmpty()) return res.getString(R.string.settings_ext_upgrade_permissions_changed)
        val list = added.joinToString(res.getString(R.string.settings_ext_list_separator)) { p ->
            p.detail?.takeIf { it.isNotBlank() }?.let { res.getString(R.string.settings_ext_upgrade_permission_detail, p.title, it) } ?: p.title
        }
        return res.getQuantityString(R.plurals.settings_ext_upgrade_more_permissions, added.size, added.size, list)
    }

    /** The last upgrade, when it is news of its own (asking and failing are the newer version's line). */
    fun upgradeNote(res: Resources, n: ExtensionUpgradeNote): String? = when (n.kind) {
        "upgraded" -> res.getString(R.string.settings_ext_upgraded_note, n.to, n.from)
        "rolled_back" -> res.getString(R.string.settings_ext_rolled_back_note, n.to, n.from)
        else -> null
    }

    /**
     * A machine of a machine list (format machine): online or not; for the field picking where the program runs, how it
     * is there; otherwise, for an extension that operates computers ([computers]), how Cua Driver is there once its node
     * has said (the web's machineStatus).
     */
    fun machineStatus(
        res: Resources, online: Boolean, program: ExtensionNodeState?, picksProgram: Boolean, on: Boolean,
        computer: MachineComputer? = null, computers: Boolean = false,
    ): String {
        val presence = res.getString(if (online) R.string.settings_ext_machine_online else R.string.settings_ext_machine_offline)
        val separator = res.getString(R.string.settings_ext_dot_separator)
        if (picksProgram && on) return listOf(presence, programStatus(res, program)).joinToString(separator)
        val cua = computer?.takeIf { computers && online && (it.ready || !it.note.isNullOrBlank()) }?.let { cuaStatus(res, it) }
        return listOfNotNull(presence, cua).joinToString(separator)
    }

    /** How Cua Driver is on a Mac, the first thing missing first. */
    fun cuaStatus(res: Resources, c: MachineComputer): String = res.getString(when {
        !c.installed -> R.string.settings_ext_cua_missing
        !c.daemon -> R.string.settings_ext_cua_not_running
        c.accessibility == "missing" || c.screenRecording == "missing" -> R.string.settings_ext_cua_no_permission
        c.desktop == "locked" -> R.string.settings_ext_screen_locked
        c.ready -> R.string.settings_ext_cua_ready
        else -> R.string.settings_ext_cua_installed
    })

    /** How an extension's program is on a machine switched on for it. */
    fun programStatus(res: Resources, s: ExtensionNodeState?): String {
        s ?: return res.getString(R.string.settings_ext_program_waiting)
        val error = s.error?.takeIf { it.isNotBlank() }
        return when (s.state) {
            "running" -> s.version?.takeIf { it.isNotBlank() }?.let { res.getString(R.string.settings_ext_program_running_version, it) } ?: res.getString(R.string.settings_ext_program_running)
            "starting" -> res.getString(R.string.settings_ext_program_starting)
            "missing" -> res.getString(R.string.settings_ext_program_sending)
            "offline" -> res.getString(R.string.settings_ext_program_offline)
            "lease_expired" -> res.getString(R.string.settings_ext_program_lease_expired)
            "outdated" -> res.getString(R.string.settings_ext_program_outdated)
            "error" -> error?.let { res.getString(R.string.settings_ext_program_error_detail, it) } ?: res.getString(R.string.settings_ext_program_error)
            else -> listOfNotNull(s.state, error).joinToString(res.getString(R.string.settings_ext_colon))
        }
    }
}

/**
 * The second line of one Automatic runs row on an extension's page (#13402, design sections 8 and 14, and the
 * 2026-12-05 next-text controller change). The server writes the rule words ([ExtensionScheduleView.ruleText]), the
 * state ([ExtensionScheduleState]) and the newest run's status words ([ExtensionScheduleRun.statusText]) in the request
 * language and computes the state; this only composes those server values with the localized Next/Off/Held/Last labels.
 *
 * The next-time segment prefers the server-worded [ExtensionScheduleView.nextText]: a complete owner-facing phrase in the
 * owner's time zone and request language that already carries the "Next:" label and an explicit zone offset (for
 * example `Next: Mon, Dec 7, 07:00 GMT+8`), so the client never derives the owner's time zone. Only when talking to
 * an older hub that sends `next_run` without `next_text` does the builder format the RFC 3339 instant in the DEVICE
 * zone and append an explicit `GMT±h` zone label, so a reader on a device in another zone is never misled. Clients
 * never format the rule, compute the state or map the status enum; absent optional segments are simply left out.
 */
internal object ExtensionScheduleText {
    /** Joins the row's segments with the app's middle-dot separator. [zone] and [locale] parameterize the old-hub
     *  fallback formatting for tests; production passes the device zone and the page locale. */
    fun secondaryLine(
        res: Resources,
        schedule: ExtensionScheduleView,
        zone: ZoneId = ZoneId.systemDefault(),
        locale: Locale = Locale.getDefault(),
    ): String = buildList {
        schedule.ruleText.takeIf { it.isNotBlank() }?.let(::add)
        when (schedule.state) {
            ExtensionScheduleState.Off -> add(res.getString(R.string.settings_ext_schedule_off))
            ExtensionScheduleState.Held -> add(res.getString(R.string.settings_ext_schedule_held))
            else -> nextSegment(res, schedule, zone, locale)?.let(::add)
        }
        schedule.lastRun?.statusText?.takeIf { it.isNotBlank() }?.let { status ->
            add(res.getString(R.string.settings_ext_schedule_last, status))
        }
    }.joinToString(" · ")

    /** The "Next: …" segment, or null when the row has no next run to show (off/held/paused or an unparseable instant). */
    fun nextSegment(
        res: Resources,
        schedule: ExtensionScheduleView,
        zone: ZoneId,
        locale: Locale,
    ): String? {
        // New hub (T13402-10b): the server phrase already includes the localized Next label and the owner-zone label.
        schedule.nextText?.takeIf { it.isNotBlank() }?.let { return it.trim() }
        // Older hub fallback: format the UTC instant in this device's zone and label that zone explicitly.
        val instant = parseTime(schedule.nextRun) ?: return null
        val whenText = LocalizedFormats.format(
            instant, LocalizedFormats.MONTH_DAY_TIME_24, locale, zone,
        )
        return res.getString(R.string.settings_ext_schedule_next, "$whenText ${zoneLabel(instant, zone)}")
    }

    /** The explicit short offset label for the device-zone fallback, in the server's `GMT+8` / `GMT-5:30` style. */
    fun zoneLabel(instant: java.time.Instant, zone: ZoneId): String {
        val totalSeconds = zone.rules.getOffset(instant).totalSeconds
        val sign = if (totalSeconds >= 0) "+" else "-"
        val absolute = kotlin.math.abs(totalSeconds)
        val hours = absolute / 3600
        val minutes = (absolute % 3600) / 60
        return if (minutes == 0) "GMT$sign$hours" else "GMT$sign$hours:%02d".format(minutes)
    }
}

/** A machine as a machine list draws it: only what its row shows, so live metrics do not redraw the page. */
internal data class ExtensionMachine(val id: String, val name: String, val os: String?, val online: Boolean, val computer: MachineComputer? = null)

/** One switch of a machine list: a machine of the systems the field names, or a value naming no machine (still shown, to turn off). */
internal data class MachineSwitch(val id: String, val name: String, val known: Boolean, val online: Boolean, val computer: MachineComputer? = null)

internal object ExtensionMachines {
    fun selected(state: ExtensionState, field: ExtensionField, path: List<String>): List<String> =
        ((state.value(path) ?: field.fallback) as? JsonArray).orEmpty().mapNotNull { (it as? JsonPrimitive)?.contentOrNull }

    fun switches(field: ExtensionField, machines: List<ExtensionMachine>, selected: List<String>): List<MachineSwitch> {
        val os = field.items?.os.orEmpty()
        val shown = machines.filter { os.isEmpty() || it.os in os }
        val unknown = selected.filter { id -> machines.none { it.id == id } }
        return shown.map { MachineSwitch(it.id, it.name.ifBlank { it.id }, known = true, online = it.online, computer = it.computer) } +
            unknown.map { MachineSwitch(it, it, known = false, online = false) }
    }

    /** The list after turning one machine on or off; empty is "not set". */
    fun toggled(selected: List<String>, id: String, on: Boolean): JsonArray? =
        (selected.filter { it != id } + listOfNotNull(id.takeIf { on })).takeIf { it.isNotEmpty() }?.let { JsonArray(it.map(::JsonPrimitive)) }
}

/** One choice of a field picking one machine or launcher (#2448): the value saved, its label, and whether the hub has it. */
internal data class PickerChoice(val value: String, val label: String, val missing: Boolean = false)

/**
 * A string field of format machine or launcher as a choice of the hub's (docs/extensions/extensions.md "Configuration: the
 * form subset"), as iOS and the web draw it: machines of the field's systems by name, launchers not hidden by their name
 * (a display name before it), and a value naming none of them first, marked, to be changed. Null: not such a field, or
 * the launchers are not in (it is typed instead).
 */
internal object ExtensionPickers {
    fun choices(res: Resources, field: ExtensionField, current: String?, machines: List<ExtensionMachine>, launchers: List<HubLauncher>?): List<PickerChoice>? {
        val out = when {
            field.picksMachine -> {
                val os = field.os.orEmpty()
                machines.filter { os.isEmpty() || it.os in os }.map { PickerChoice(it.id, it.name.ifBlank { it.id }) }
            }
            field.picksLauncher -> launchers?.filter { !it.hidden }?.map { l ->
                val shown = l.displayName?.trim().orEmpty()
                PickerChoice(l.name, if (shown.isNotEmpty() && shown != l.name) "$shown (${l.name})" else l.name)
            } ?: return null
            else -> return null
        }
        if (current.isNullOrEmpty() || out.any { it.value == current }) return out
        val missing = res.getString(if (field.picksMachine) R.string.settings_ext_machine_missing else R.string.settings_ext_launcher_missing, current)
        return listOf(PickerChoice(current, missing, missing = true)) + out
    }

    /** A whole number one step down or up from [current] (else the default, else the minimum, else 0), within the field's bounds. */
    fun stepped(field: ExtensionField, current: Long?, up: Boolean): Long {
        val from = current ?: (field.fallback as? JsonPrimitive)?.contentOrNull?.toDoubleOrNull()?.toLong() ?: field.minimum?.let { kotlin.math.ceil(it).toLong() } ?: 0L
        val step = field.step ?: 1L
        var next = if (up) {
            if (from > Long.MAX_VALUE - step) Long.MAX_VALUE else from + step
        } else {
            if (from < Long.MIN_VALUE + step) Long.MIN_VALUE else from - step
        }
        field.minimum?.let { next = maxOf(next, kotlin.math.ceil(it).toLong()) }
        field.maximum?.let { next = minOf(next, kotlin.math.floor(it).toLong()) }
        return next
    }

    /** Whether a step that way is left within the field's bounds. */
    fun canStep(field: ExtensionField, current: Long?, up: Boolean): Boolean {
        val c = current ?: return true
        return if (up) field.maximum?.let { c < it } ?: true else field.minimum?.let { c > it } ?: true
    }
}

/** The configuration being edited, by path ("proxy.host", "accounts[0].address"); an empty group goes with its last value. */
internal object ExtensionDraft {
    private val ArrayIndex = Regex("0|[1-9]\\d*")

    /** Dotted path with entry indexes in the hub's validation-error form: `accounts[0].address`. */
    fun fieldPath(path: List<String>): String = buildString {
        for (part in path) {
            when {
                ArrayIndex.matches(part) -> append('[').append(part).append(']')
                isEmpty() -> append(part)
                else -> append('.').append(part)
            }
        }
    }

    fun entryItems(draft: JsonObject, path: List<String>): List<JsonObject> =
        (value(draft, path) as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }

    /** Items of a plain object list: the saved/edited array (including explicit `[]`), else the schema default array. */
    fun objectListItems(draft: JsonObject, path: List<String>, field: ExtensionField): List<JsonObject> {
        val raw = value(draft, path)
        if (raw is JsonArray) return raw.mapNotNull { it as? JsonObject }
        val fallback = field.fallback
        if (fallback is JsonArray) return fallback.mapNotNull { it as? JsonObject }
        return emptyList()
    }

    /** Field names whose explicit `[]` must be preserved on save (required entry lists or object lists with defaults). */
    fun keepEmptyArrayFields(form: List<ExtensionField>): Set<String> = form.filter { field ->
        (field.isEntryList && field.required == true) ||
            (field.isObjectList && (field.required == true || field.hasNonEmptyDefaultList))
    }.mapTo(mutableSetOf()) { it.name }

    fun entryId(entry: JsonObject): String? =
        (entry["_id"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotBlank() }

    fun value(draft: JsonObject, path: List<String>): JsonElement? {
        var current: JsonElement = draft
        for (key in path) {
            current = when (current) {
                is JsonArray -> {
                    val index = key.takeIf { ArrayIndex.matches(it) }?.toIntOrNull() ?: return null
                    current.getOrNull(index) ?: return null
                }
                is JsonObject -> current[key] ?: return null
                else -> return null
            }
        }
        return current.takeIf { it != JsonNull }
    }

    fun set(draft: JsonObject, path: List<String>, value: JsonElement?): JsonObject =
        (setNested(draft, path, value) as? JsonObject) ?: JsonObject(emptyMap())

    private fun setNested(current: JsonElement?, path: List<String>, value: JsonElement?): JsonElement? {
        val key = path.firstOrNull() ?: return value
        val rest = path.drop(1)
        if (current is JsonArray) {
            val index = key.takeIf { ArrayIndex.matches(it) }?.toIntOrNull() ?: return current
            if (index !in current.indices) return current
            val out = current.toMutableList()
            val next = if (rest.isNotEmpty()) setNested(out[index], rest, value) else value
            // Clearing all fields on an entry returns JsonObject(emptyMap()), never null, so rows stay until explicitly removed.
            if (next == null) out.removeAt(index) else out[index] = next
            return JsonArray(out)
        }
        val out = (current as? JsonObject)?.toMutableMap() ?: mutableMapOf()
        if (rest.isEmpty()) {
            if (value == null) out.remove(key) else out[key] = value
            return JsonObject(out)
        }
        val existing = out[key]
        val next = setNested(existing, rest, value)
        if (existing is JsonArray) {
            if (next != null) out[key] = next
            return JsonObject(out)
        }
        // Only nested object groups (e.g. "proxy") collapse when emptied; entry-list arrays are never pruned here.
        if (next == null || (next is JsonObject && next.isEmpty())) out.remove(key) else out[key] = next
        return JsonObject(out)
    }

    /**
     * Without empty strings and lists the user cleared: "not set" (the schema's default applies). Lists named in
     * [requiredEntryLists] (required entry lists, or plain object lists with non-empty defaults) keep an explicit `[]`
     * so the hub receives "cleared/disabled" instead of restoring defaults.
     */
    fun compact(obj: JsonObject, requiredEntryLists: Set<String> = emptySet()): JsonObject = JsonObject(obj.mapNotNull { (key, value) ->
        when {
            value == JsonNull -> null
            value is JsonPrimitive && value.isString && value.content.isEmpty() -> null
            value is JsonArray && value.isEmpty() && key !in requiredEntryLists -> null
            value is JsonArray -> key to JsonArray(value.map { item -> if (item is JsonObject) compact(item) else item })
            value is JsonObject -> compact(value).takeIf { it.isNotEmpty() }?.let { key to it }
            else -> key to value
        }
    }.toMap())

    /** The validation-error path of every field the form draws (groups, plain fields, entry lists, and plain object lists). */
    fun paths(form: List<persona.core.contracts.api.ExtensionField>, draft: JsonObject = JsonObject(emptyMap())): Set<String> = buildSet {
        for (field in form) {
            when {
                field.type == "object" -> field.fields.orEmpty().forEach { add("${field.name}.${it.name}") }
                field.isEntryList -> {
                    add(field.name)
                    val entries = entryItems(draft, listOf(field.name))
                    val subFields = field.items?.fields.orEmpty()
                    entries.indices.forEach { index ->
                        add("${field.name}[$index]._id")
                        subFields.forEach { sub -> add("${field.name}[$index].${sub.name}") }
                    }
                }
                field.isObjectList -> {
                    add(field.name)
                    val entries = objectListItems(draft, listOf(field.name), field)
                    val subFields = field.items?.fields.orEmpty()
                    entries.indices.forEach { index ->
                        subFields.forEach { sub -> add("${field.name}[$index].${sub.name}") }
                    }
                }
                else -> add(field.name)
            }
        }
    }

    /** A number as typed: its value, or why it is not one (blank is "not set"). */
    fun number(res: Resources, text: String, integer: Boolean): Pair<JsonPrimitive?, String?> {
        val t = text.trim()
        if (t.isEmpty()) return null to null
        val n = t.toDoubleOrNull()?.takeIf { it.isFinite() } ?: return null to res.getString(if (integer) R.string.settings_ext_number_integer else R.string.settings_ext_number_any)
        val whole = n == Math.floor(n) && kotlin.math.abs(n) < 1e15
        if (integer && !whole) return null to res.getString(R.string.settings_ext_number_integer)
        return (if (whole) JsonPrimitive(n.toLong()) else JsonPrimitive(n)) to null
    }

    /**
     * Applies every field edited between [base] and [draft] onto [fresh], keeping user edits intact while
     * picking up unrelated fields updated on another device.
     */
    fun rebase(
        base: JsonObject,
        draft: JsonObject,
        fresh: JsonObject,
        requiredEntryLists: Set<String> = emptySet(),
    ): JsonObject {
        val baseCompact = compact(base, requiredEntryLists)
        val draftCompact = compact(draft, requiredEntryLists)
        if (baseCompact == draftCompact) return fresh
        val edits = mutableListOf<Pair<List<String>, JsonElement?>>()
        fun walk(a: JsonObject, b: JsonObject, at: List<String>) {
            for (k in (a.keys + b.keys)) {
                val x = a[k]
                val y = b[k]
                if ((x is JsonObject || x == null) && (y is JsonObject || y == null)) {
                    walk(x ?: JsonObject(emptyMap()), y ?: JsonObject(emptyMap()), at + k)
                } else if (x != y) {
                    edits += (at + k) to x
                }
            }
        }
        walk(draftCompact, baseCompact, emptyList())
        return edits.fold(fresh) { acc, (path, value) -> set(acc, path, value) }
    }
}

internal data class ExtensionListState(
    val extensions: List<HubExtension>? = null,
    /** The hub has extension markets (`markets: true`): the list opens "Extension market". */
    val markets: Boolean = false,
    val loading: Boolean = false,
    val error: String? = null,
)

/**
 * An extension's page changed something the list shows (removed it, switched it, its auto-upgrade): in a wide window the
 * list stays beside the page, so it reloads on this instead of waiting for a pull. By hub connection, so another hub's
 * page does not reload this one.
 */
internal object ExtensionChanges {
    private val changes = MutableSharedFlow<ExtensionManagement>(extraBufferCapacity = 8)

    fun changed(api: ExtensionManagement) { changes.tryEmit(api.unpinned) }

    fun of(api: ExtensionManagement): Flow<Unit> = changes.filter { it === api.unpinned }.map { }
}

/**
 * Whose an extension, a page or a list's item is: the manager it names, else the default manager (the hub answers what
 * names none from it). Compared with a push's [pushManager] (#1834).
 */
internal object ExtensionOwners {
    fun of(manager: String?): String = manager?.takeIf { it.isNotBlank() } ?: default
    val default: String get() = AssistantManagerChoice.current.value.defaultId.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
}

/** Settings › Extensions: the list. */
internal class ExtensionListModel(private val api: ExtensionManagement, private val res: Resources) {
    private val mutable = MutableStateFlow(ExtensionListState())
    val state = mutable.asStateFlow()

    /** Identity distinguishes every push, even when it repeats the same auth. */
    private class AuthPush(val auth: ExtensionAuth)
    private val authPushes = MutableStateFlow<Map<Pair<String, String>, AuthPush>>(emptyMap())

    suspend fun load() {
        if (state.value.loading) return
        val authAtStart = authPushes.value
        mutable.update { it.copy(loading = true) }
        try {
            val listing = api.listing()
            mutable.update {
                val pushes = authPushes.value
                it.copy(extensions = listing.extensions.map { extension ->
                    val key = extension.id to ExtensionOwners.of(extension.manager)
                    pushes[key]?.takeIf { push -> push !== authAtStart[key] }?.let { push -> extension.copy(auth = push.auth) } ?: extension
                }, markets = listing.markets, error = null)
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { mutable.update { it.copy(error = res.getString(R.string.settings_ext_load_failed, failureReasonText(error).resolve(res))) } }
        finally { mutable.update { it.copy(loading = false) } }
    }

    /** Follows the hub's `extension_auth` pushes while the list is open: each changes its own manager's copy (#1834). */
    suspend fun watchAuth() = api.authUpdates.collect { event ->
        authPushes.update { it + ((event.extension to pushManager(event.manager)) to AuthPush(event.auth)) }
        mutable.update { s ->
            s.copy(extensions = s.extensions?.map {
                if (it.id == event.extension && ExtensionOwners.of(it.manager) == pushManager(event.manager)) it.copy(auth = event.auth) else it
            })
        }
    }
}

internal data class ExtensionSettingsUpdates(
    val checking: Boolean = false,
    val checked: Boolean = false,
    val candidate: persona.core.contracts.api.CatalogExtension? = null,
    val error: String? = null,
    val globalAuto: Boolean? = null,
)

/** Preserved extension settings conflict state after `409 settings_moved`. */
internal data class ExtensionConfigConflict(
    val latestRevision: String? = null,
    val latestConfig: JsonObject? = null,
    val latestLoaded: Boolean = false,
    val immediatePath: List<String>? = null,
    val immediateValue: JsonElement? = null,
)

internal data class ExtensionState(
    val detail: ExtensionDetail? = null,
    /** A failed canonical read retains the page but blocks lifecycle writes until a successful retry. */
    val loadFailed: Boolean = false,
    val updates: ExtensionSettingsUpdates = ExtensionSettingsUpdates(),
    /** The configuration being edited; saved as a whole (PUT replaces it). */
    val draft: JsonObject = JsonObject(emptyMap()),
    /** UI-only stable keys for each entry list's rows (saved entries use `_id`, unsaved ones a local key); never enters JSON. */
    val entryKeys: Map<String, List<String>> = emptyMap(),
    /** What number fields hold as typed, by path, until saved. */
    val numberText: Map<String, String> = emptyMap(),
    /** Number fields typed into that do not read as one, by path. */
    val numberProblems: Map<String, String> = emptyMap(),
    /** The hub's word on a field it refused, by its dotted path. */
    val fieldErrors: Map<String, String> = emptyMap(),
    /** Concurrent edit conflict (`409 settings_moved`): draft stays intact until the user applies or discards it. */
    val configConflict: ExtensionConfigConflict? = null,
    val loading: Boolean = false,
    val saving: Boolean = false,
    /** A switch or secret call is on its way. */
    val busy: Boolean = false,
    val error: String? = null,
    /** The hub would switch others off with it (409 `has_dependents`): asked before going on with `cascade`. */
    val cascade: ExtensionCascade? = null,
    /** A new hub would switch the named pack members off too; nothing is sent before the user confirms. */
    val packOff: Boolean = false,
    /** The pack's members were partly uninstalled (#1154): said in a dialog. */
    val partial: PackPartial? = null,
    /** Cleanup left after a successful uninstall: shown until its OK, before leaving this page. */
    val removalNotice: ExtensionRemovalNotice? = null,
    /** Deduplicated launcher model catalogs keyed by [ExtensionModelFields.modelCatalogKey]. */
    val modelCatalogs: Map<String, ModelCatalogEntry> = emptyMap(),
) {
    val editable: Boolean get() = detail?.readOnly == false
    val requiredEntryLists: Set<String>
        get() = ExtensionDraft.keepEmptyArrayFields(detail?.form.orEmpty())
    val dirty: Boolean
        get() = detail != null && (ExtensionDraft.compact(draft, requiredEntryLists) != ExtensionDraft.compact(detail.config, requiredEntryLists) || numberProblems.isNotEmpty())
    val canSave: Boolean get() = editable && (dirty || configConflict != null) && numberProblems.isEmpty() && !saving && !busy && !loading && !loadFailed && !updates.checking

    fun value(path: List<String>): JsonElement? = ExtensionDraft.value(draft, path)

    fun fieldError(path: List<String>): String? = ExtensionDraft.fieldPath(path).let { fieldErrors[it] ?: numberProblems[it] }

    fun entryKeyFor(listName: String, index: Int, entry: JsonObject): String =
        entryKeys[listName]?.getOrNull(index) ?: ExtensionDraft.entryId(entry) ?: "entry-$index"
}

/** The dependents named by `has_dependents`; [keepData] is the removal asked about, null switching it off. */
internal data class ExtensionCascade(val names: List<String>, val keepData: Boolean? = null, val members: Boolean = false)

/** A pack's uninstall that stopped part way (409 `partial_uninstall`, #1154): the pack is still installed, nothing was put back. */
internal data class PackPartial(val removed: List<String>, val failed: List<ExtensionFailedMember>, val remaining: List<String>) {
    companion object {
        fun of(e: ExtensionPartialUninstall) = PackPartial(e.removed, e.failed, e.remaining)
    }
}

/** Pending interactive launcher-change cascade waiting on the newly selected launcher's model catalog. */
private data class PendingLauncherCascade(
    val scopePath: List<String>,
    val scopeFields: List<ExtensionField>,
    val launcherField: String,
    val newLauncher: String,
    val machine: String,
    val listField: ExtensionField? = null,
)

/** Settings › Extensions › one: its switch, its form (a draft saved as a whole), its secrets. */
internal class ExtensionModel(
    private val api: ExtensionManagement, private val id: String, private val res: Resources,
    /** Whose extension the page shows (several managers); null: the default's. */
    private val manager: String? = null,
    /** Fetches the model catalog for `(launcher, machine)` (for `format: "model"` and `format: "effort"` fields). */
    private val fetchModelCatalog: (suspend (launcher: String, machine: String?) -> LauncherModels?)? = null,
) {
    private val mutable = MutableStateFlow(ExtensionState())
    val state = mutable.asStateFlow()
    private var nextEntryKey = 0
    private val inflightCatalogs = mutableSetOf<String>()
    private val pendingCascades = linkedMapOf<String, PendingLauncherCascade>()

    private fun nextLocalEntryKey(): String = "new-entry-${++nextEntryKey}"

    private fun keysFor(detail: ExtensionDetail, config: JsonObject): Map<String, List<String>> =
        detail.form.filter { it.isEntryList || it.isObjectList }.associate { field ->
            val rows = if (field.isEntryList) {
                ExtensionDraft.entryItems(config, listOf(field.name))
            } else {
                ExtensionDraft.objectListItems(config, listOf(field.name), field)
            }
            field.name to rows.map { entry -> ExtensionDraft.entryId(entry) ?: nextLocalEntryKey() }
        }

    suspend fun load() {
        if (state.value.loading) return
        pendingCascades.clear()
        mutable.update { it.copy(loading = true) }
        try {
            val loaded = run { api.extension(id) }
            mutable.update { it.copy(loadFailed = !loaded) }
            if (loaded && state.value.detail?.let { ExtensionSettingsCapabilities(it).automatic } == true) {
                val global = try { api.autoUpgrades() } catch (cancelled: CancellationException) { throw cancelled } catch (_: Exception) { null }
                mutable.update { it.copy(updates = it.updates.copy(globalAuto = global)) }
            }
        } finally { mutable.update { it.copy(loading = false) } }
    }

    /** Read-only catalog refresh and canonical detail reload; never submits the configuration draft. */
    suspend fun checkForUpdates() {
        val before = state.value
        val detail = before.detail ?: return
        val capabilities = ExtensionSettingsCapabilities(detail)
        val market = capabilities.market ?: return
        if (!capabilities.check || before.busy || before.saving || before.loading || before.loadFailed || before.updates.checking) return
        mutable.update { it.copy(updates = it.updates.copy(checking = true, checked = false, candidate = null, error = null)) }
        try {
            val catalog = api.catalog(market = market, refresh = true)
            val source = catalog.markets.firstOrNull { it.id == market }
            if (source == null || !source.error.isNullOrBlank()) throw IllegalStateException(res.getString(R.string.settings_extension_market_unavailable))
            // A renamed extension is in its market under its new ID (#2511).
            val candidate = catalog.extensions.firstOrNull { it.market == market && it.id == id }
                ?: catalog.extensions.firstOrNull { it.market == market && it.renameFrom == id }
                ?: throw IllegalStateException(res.getString(R.string.settings_extension_market_missing))
            val loaded = run { api.extension(id) }
            mutable.update { it.copy(loadFailed = !loaded) }
            if (!loaded) throw IllegalStateException(state.value.error.orEmpty())
            mutable.update { it.copy(updates = it.updates.copy(checked = true, candidate = candidate)) }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { mutable.update { it.copy(updates = it.updates.copy(error = failureReasonText(error).resolve(res))) } }
        finally { mutable.update { it.copy(updates = it.updates.copy(checking = false)) } }
    }

    suspend fun setEnabled(on: Boolean, cascade: Boolean = false) = busy { run { api.setEnabled(id, on, cascade) } }

    /** A new hub's pack switch asks before taking enabled members off; every other switch writes directly. */
    suspend fun requestEnabled(on: Boolean): Boolean {
        val detail = state.value.detail
        if (!on && detail?.packMembersFollow == true && detail.packOn.isNotEmpty()) {
            mutable.update { it.copy(packOff = true) }
            return false
        }
        mutable.update { it.copy(packOff = false) }
        return setEnabled(on)
    }

    /** Confirms the pack member switch-off; a dependent refusal may still ask its own question. */
    suspend fun confirmPackOff(): Boolean {
        if (!state.value.packOff) return false
        mutable.update { it.copy(packOff = false) }
        return setEnabled(false, cascade = false)
    }

    fun dismissPackOff() = mutable.update { it.copy(packOff = false) }

    /** Asked about the dependents: switches them off with it and goes on with what was refused. */
    suspend fun confirmCascade(): Boolean {
        val ask = state.value.cascade ?: return false
        mutable.update { it.copy(cascade = null) }
        return if (ask.keepData == null) setEnabled(false, cascade = true) else uninstall(ask.keepData, cascade = true, members = ask.members)
    }

    fun dismissPartial() = mutable.update { it.copy(partial = null) }

    fun dismissCascade() = mutable.update { it.copy(cascade = null) }

    /** The cleanup sheet's OK: the page may leave after the warnings have been seen. */
    fun dismissRemovalNotice() {
        removal = null
        mutable.update { it.copy(removalNotice = null) }
    }

    /** Follows the hub's `extension_auth` pushes for this extension while the page is open (#4507), its manager's only (#1834). */
    suspend fun watchAuth() = api.authUpdates.collect { event ->
        if (event.extension == id && ExtensionOwners.of(manager) == pushManager(event.manager)) setAuth(event.auth)
    }

    /** The sign-in as the hub says it is now (a push, signing out). */
    fun setAuth(auth: ExtensionAuth) = mutable.update { s ->
        s.copy(detail = s.detail?.let { d -> d.copy(extension = d.extension.copy(auth = auth)) })
    }

    suspend fun setContribution(item: persona.core.contracts.api.ExtensionContribution, on: Boolean) = busy {
        run { api.setContribution(id, item.point, item.id, on) }
    }

    private fun materializeObjectListIfNeeded(draft: JsonObject, form: List<ExtensionField>, path: List<String>): JsonObject {
        if (path.size < 3) return draft
        val listName = path.first()
        if (ExtensionDraft.value(draft, listOf(listName)) is JsonArray) return draft
        val listField = form.firstOrNull { it.name == listName && it.isObjectList } ?: return draft
        val defaults = ExtensionDraft.objectListItems(draft, listOf(listName), listField)
        return ExtensionDraft.set(draft, listOf(listName), JsonArray(defaults))
    }

    fun edit(path: List<String>, value: JsonElement?) = mutable.update {
        val key = ExtensionDraft.fieldPath(path)
        val base = materializeObjectListIfNeeded(it.draft, it.detail?.form.orEmpty(), path)
        it.copy(draft = ExtensionDraft.set(base, path, value), fieldErrors = it.fieldErrors - key)
    }

    /** Atomically updates multiple sibling fields within [scopePath] (top-level, object group, or object-list row). */
    fun editScope(
        scopePath: List<String>,
        updates: Map<String, JsonElement?>,
        listField: ExtensionField? = null,
    ) {
        if (updates.isEmpty()) return
        mutable.update { prev ->
            var nextDraft = prev.draft
            if (listField != null && scopePath.size >= 2) {
                val listPath = scopePath.dropLast(1)
                val index = scopePath.last().toIntOrNull()
                val rows = ExtensionDraft.objectListItems(nextDraft, listPath, listField)
                if (index != null && index in rows.indices) {
                    val updatedRows = rows.mapIndexed { i, item ->
                        if (i != index) item
                        else JsonObject(item.toMutableMap().apply {
                            for ((k, v) in updates) {
                                if (v == null) remove(k) else put(k, v)
                            }
                        })
                    }
                    val nextValue = if (updatedRows.isNotEmpty() || listField.required == true || listField.hasNonEmptyDefaultList) {
                        JsonArray(updatedRows)
                    } else null
                    nextDraft = ExtensionDraft.set(nextDraft, listPath, nextValue)
                }
            } else {
                for ((k, v) in updates) {
                    nextDraft = ExtensionDraft.set(nextDraft, scopePath + k, v)
                }
            }
            val clearedErrorKeys = updates.keys.map { ExtensionDraft.fieldPath(scopePath + it) }.toSet()
            prev.copy(draft = nextDraft, fieldErrors = prev.fieldErrors - clearedErrorKeys)
        }
    }

    /** Appends an empty unsaved entry to [listName], keeping a stable UI-only key that never enters JSON. */
    fun addEntry(listName: String) = mutable.update {
        val field = it.detail?.form?.firstOrNull { f -> f.name == listName && f.isEntryList } ?: return@update it
        val entries = ExtensionDraft.entryItems(it.draft, listOf(listName))
        val max = field.maxItems ?: DEFAULT_MAX_ENTRIES
        if (entries.size >= max) return@update it
        val existingKeys = it.entryKeys[listName] ?: entries.map { entry -> ExtensionDraft.entryId(entry) ?: nextLocalEntryKey() }
        val nextEntries = JsonArray(entries + JsonObject(emptyMap()))
        it.copy(
            draft = ExtensionDraft.set(it.draft, listOf(listName), nextEntries),
            entryKeys = it.entryKeys + (listName to (existingKeys + nextLocalEntryKey())),
            fieldErrors = it.fieldErrors - listName,
        )
    }

    /** Appends a new empty row to a plain object list [listName], materializing schema defaults if still unset. */
    fun addObjectListItem(listName: String) = mutable.update {
        val field = it.detail?.form?.firstOrNull { f -> f.name == listName && f.isObjectList } ?: return@update it
        val entries = ExtensionDraft.objectListItems(it.draft, listOf(listName), field)
        val max = field.maxItems ?: DEFAULT_MAX_OBJECT_ITEMS
        if (entries.size >= max) return@update it
        val existingKeys = it.entryKeys[listName] ?: entries.map { nextLocalEntryKey() }
        val nextEntries = JsonArray(entries + JsonObject(emptyMap()))
        it.copy(
            draft = ExtensionDraft.set(it.draft, listOf(listName), nextEntries),
            entryKeys = it.entryKeys + (listName to (existingKeys + nextLocalEntryKey())),
            fieldErrors = it.fieldErrors - listName,
        )
    }

    /** Removes the plain object-list row identified by [key]; preserves explicit `[]` when required or defaulted. */
    fun removeObjectListItemByKey(listName: String, key: String) {
        var removed = false
        mutable.update {
            val field = it.detail?.form?.firstOrNull { f -> f.name == listName && f.isObjectList } ?: return@update it
            val entries = ExtensionDraft.objectListItems(it.draft, listOf(listName), field)
            val minItems = field.minItems ?: 0
            if (field.required == true && entries.size <= minItems) return@update it
            val existingKeys = it.entryKeys[listName] ?: entries.mapIndexed { i, entry -> it.entryKeyFor(listName, i, entry) }
            val index = existingKeys.indexOf(key)
            if (index !in entries.indices) return@update it
            val remaining = entries.filterIndexed { i, _ -> i != index }
            val remainingKeys = existingKeys.filterIndexed { i, _ -> i != index }
            val keepEmpty = field.required == true || field.hasNonEmptyDefaultList
            val nextValue = if (remaining.isNotEmpty() || keepEmpty) JsonArray(remaining) else null
            val prefix = "$listName["
            removed = true
            it.copy(
                draft = ExtensionDraft.set(it.draft, listOf(listName), nextValue),
                entryKeys = it.entryKeys + (listName to remainingKeys),
                fieldErrors = it.fieldErrors.filterKeys { k -> k != listName && !k.startsWith(prefix) },
                numberText = it.numberText.filterKeys { k -> !k.startsWith(prefix) },
                numberProblems = it.numberProblems.filterKeys { k -> !k.startsWith(prefix) },
            )
        }
        if (removed) dropPendingCascadesForList(listName)
    }

    /** Resets a plain object list back to its omitted/default state (clearing any explicit `[]`). */
    fun restoreObjectListDefaults(listName: String) {
        var restored = false
        mutable.update {
            val field = it.detail?.form?.firstOrNull { f -> f.name == listName && f.isObjectList } ?: return@update it
            val nextDraft = ExtensionDraft.set(it.draft, listOf(listName), null)
            val defaultRows = ExtensionDraft.objectListItems(nextDraft, listOf(listName), field)
            val prefix = "$listName["
            restored = true
            it.copy(
                draft = nextDraft,
                entryKeys = it.entryKeys + (listName to defaultRows.map { nextLocalEntryKey() }),
                fieldErrors = it.fieldErrors.filterKeys { k -> k != listName && !k.startsWith(prefix) },
                numberText = it.numberText.filterKeys { k -> !k.startsWith(prefix) },
                numberProblems = it.numberProblems.filterKeys { k -> !k.startsWith(prefix) },
            )
        }
        if (restored) dropPendingCascadesForList(listName)
    }

    /** Fetches and caches the model catalog for `(launcher, machine)`, deduplicating in-flight and completed reads. */
    suspend fun ensureModelCatalog(launcher: String, machine: String? = null) {
        val fetch = fetchModelCatalog ?: return
        val l = launcher.trim()
        val m = machine?.trim().orEmpty()
        if (l.isEmpty()) return
        val key = ExtensionModelFields.modelCatalogKey(l, m)
        val existing = state.value.modelCatalogs[key]
        if (key in inflightCatalogs || (existing != null && existing.error == null)) return
        inflightCatalogs += key
        mutable.update { prev ->
            val current = prev.modelCatalogs[key]
            prev.copy(modelCatalogs = prev.modelCatalogs + (key to ModelCatalogEntry(catalog = current?.catalog, loading = true)))
        }
        try {
            val catalog = fetch(l, m.takeIf { it.isNotEmpty() })
            inflightCatalogs -= key
            mutable.update { prev ->
                prev.copy(modelCatalogs = prev.modelCatalogs + (key to ModelCatalogEntry(catalog = catalog, loading = false)))
            }
            applyPendingCascades(key, catalog)
        } catch (cancelled: CancellationException) {
            inflightCatalogs -= key
            mutable.update { prev ->
                val cur = prev.modelCatalogs[key]
                if (cur?.loading == true) prev.copy(modelCatalogs = prev.modelCatalogs - key) else prev
            }
            throw cancelled
        } catch (error: Exception) {
            inflightCatalogs -= key
            val reason = failureReasonText(error).resolve(res)
            mutable.update { prev ->
                prev.copy(modelCatalogs = prev.modelCatalogs + (key to ModelCatalogEntry(catalog = null, loading = false, error = reason)))
            }
            dropPendingCascadesFor(key)
        }
    }

    /** Interactive launcher edit: updates launcher and clears inapplicable sibling model/effort once catalog is loaded. */
    fun editLauncher(
        path: List<String>,
        newLauncher: String?,
        scopeFields: List<ExtensionField>,
        listField: ExtensionField? = null,
    ) {
        val fieldName = path.lastOrNull() ?: return
        val scopePath = path.dropLast(1)
        val nextVal = newLauncher?.trim().orEmpty()
        val cleaned = nextVal.takeIf { it.isNotEmpty() }?.let(::JsonPrimitive)
        val depModelField = scopeFields.firstOrNull { it.format == "model" && it.launcherField == fieldName }
        if (depModelField == null) {
            edit(path, cleaned)
            return
        }
        val rowDraft = rowDraftForScope(state.value.draft, scopePath, listField)
        val rowValues = (if (scopePath.isEmpty()) rowDraft else ExtensionDraft.value(rowDraft, scopePath)) as? JsonObject
            ?: JsonObject(emptyMap())
        val machine = ExtensionModelFields.siblingStringValue(rowDraft, path, depModelField.machineField, scopeFields)
        val catKey = if (nextVal.isNotEmpty()) ExtensionModelFields.modelCatalogKey(nextVal, machine) else ""
        val entry = catKey.takeIf { it.isNotEmpty() }?.let { state.value.modelCatalogs[it] }
        val scopeKey = ExtensionDraft.fieldPath(scopePath)
        val updates = linkedMapOf<String, JsonElement?>(fieldName to cleaned)
        when {
            nextVal.isEmpty() || entry?.catalog != null -> {
                pendingCascades.remove(scopeKey)
                updates.putAll(
                    ExtensionModelFields.cascadeAfterLauncherChange(res, scopeFields, rowValues, fieldName, nextVal, entry?.catalog),
                )
            }
            nextVal.isNotEmpty() && fetchModelCatalog != null -> {
                pendingCascades[scopeKey] = PendingLauncherCascade(
                    scopePath = scopePath,
                    scopeFields = scopeFields,
                    launcherField = fieldName,
                    newLauncher = nextVal,
                    machine = machine,
                    listField = listField,
                )
            }
        }
        editScope(scopePath, updates, listField)
    }

    /** Interactive model edit: updates model and clears sibling effort if no longer supported by the selected model. */
    fun editModel(
        path: List<String>,
        newModel: String?,
        scopeFields: List<ExtensionField>,
        listField: ExtensionField? = null,
    ) {
        val fieldName = path.lastOrNull() ?: return
        val scopePath = path.dropLast(1)
        val nextVal = newModel?.trim().orEmpty()
        val cleaned = nextVal.takeIf { it.isNotEmpty() }?.let(::JsonPrimitive)
        val modelField = scopeFields.firstOrNull { it.name == fieldName }
        val hasEffort = scopeFields.any { it.format == "effort" && it.modelField == fieldName }
        if (!hasEffort || modelField == null) {
            editScope(scopePath, mapOf(fieldName to cleaned), listField)
            return
        }
        val rowDraft = rowDraftForScope(state.value.draft, scopePath, listField)
        val rowValues = (if (scopePath.isEmpty()) rowDraft else ExtensionDraft.value(rowDraft, scopePath)) as? JsonObject
            ?: JsonObject(emptyMap())
        val launcher = ExtensionModelFields.siblingStringValue(rowDraft, path, modelField.launcherField, scopeFields)
        val machine = ExtensionModelFields.siblingStringValue(rowDraft, path, modelField.machineField, scopeFields)
        val catalog = launcher.takeIf { it.isNotEmpty() }
            ?.let { state.value.modelCatalogs[ExtensionModelFields.modelCatalogKey(it, machine)]?.catalog }
        val clears = ExtensionModelFields.cascadeAfterModelChange(res, scopeFields, rowValues, fieldName, launcher, nextVal, catalog)
        editScope(scopePath, mapOf(fieldName to cleaned) + clears, listField)
    }

    private fun rowDraftForScope(draft: JsonObject, scopePath: List<String>, listField: ExtensionField?): JsonObject {
        if (listField == null || scopePath.size < 2) return draft
        val listPath = scopePath.dropLast(1)
        if (ExtensionDraft.value(draft, listPath) is JsonArray) return draft
        val rows = ExtensionDraft.objectListItems(draft, listPath, listField)
        return ExtensionDraft.set(draft, listPath, JsonArray(rows))
    }

    private fun applyPendingCascades(catalogKey: String, catalog: LauncherModels?) {
        val ready = pendingCascades.entries.filter { (_, p) ->
            ExtensionModelFields.modelCatalogKey(p.newLauncher, p.machine) == catalogKey
        }.toList()
        if (ready.isEmpty()) return
        for ((scopeKey, pending) in ready) {
            pendingCascades.remove(scopeKey)
            if (catalog == null) continue
            val rowDraft = rowDraftForScope(state.value.draft, pending.scopePath, pending.listField)
            val row = (if (pending.scopePath.isEmpty()) rowDraft else ExtensionDraft.value(rowDraft, pending.scopePath)) as? JsonObject
                ?: JsonObject(emptyMap())
            val curLauncher = (row[pending.launcherField] as? JsonPrimitive)?.takeIf { it.isString }?.content?.trim().orEmpty()
            if (curLauncher != pending.newLauncher) continue
            val clears = ExtensionModelFields.cascadeAfterLauncherChange(
                res, pending.scopeFields, row, pending.launcherField, pending.newLauncher, catalog,
            )
            if (clears.isNotEmpty()) editScope(pending.scopePath, clears, pending.listField)
        }
    }

    private fun dropPendingCascadesFor(catalogKey: String) {
        val iterator = pendingCascades.entries.iterator()
        while (iterator.hasNext()) {
            val entry = iterator.next()
            if (ExtensionModelFields.modelCatalogKey(entry.value.newLauncher, entry.value.machine) == catalogKey) {
                iterator.remove()
            }
        }
    }

    private fun dropPendingCascadesForList(listName: String) {
        val iterator = pendingCascades.entries.iterator()
        while (iterator.hasNext()) {
            val entry = iterator.next()
            if (entry.value.scopePath.firstOrNull() == listName) {
                iterator.remove()
            }
        }
    }

    /** Removes the entry identified by its stable [key] from [listName] in the draft only (saved on Save). */
    fun removeEntryByKey(listName: String, key: String, required: Boolean) = mutable.update {
        val entries = ExtensionDraft.entryItems(it.draft, listOf(listName))
        val existingKeys = it.entryKeys[listName] ?: entries.mapIndexed { i, entry -> it.entryKeyFor(listName, i, entry) }
        val index = existingKeys.indexOf(key)
        if (index !in entries.indices) return@update it
        val remaining = entries.filterIndexed { i, _ -> i != index }
        val remainingKeys = existingKeys.filterIndexed { i, _ -> i != index }
        val nextValue = if (remaining.isNotEmpty() || required) JsonArray(remaining) else null
        val prefix = "$listName["
        it.copy(
            draft = ExtensionDraft.set(it.draft, listOf(listName), nextValue),
            entryKeys = it.entryKeys + (listName to remainingKeys),
            fieldErrors = it.fieldErrors.filterKeys { k -> k != listName && !k.startsWith(prefix) },
        )
    }

    /** A number field as typed: kept as text, its value put in the draft once it reads as one. */
    fun editNumber(path: List<String>, text: String, integer: Boolean) = mutable.update {
        val key = ExtensionDraft.fieldPath(path)
        val (number, problem) = ExtensionDraft.number(res, text, integer)
        val base = if (problem == null) materializeObjectListIfNeeded(it.draft, it.detail?.form.orEmpty(), path) else it.draft
        it.copy(
            draft = if (problem == null) ExtensionDraft.set(base, path, number) else it.draft,
            numberText = it.numberText + (key to text),
            numberProblems = if (problem == null) it.numberProblems - key else it.numberProblems + (key to problem),
            fieldErrors = it.fieldErrors - key,
        )
    }

    /**
     * Ensures that when resolving a `409 settings_moved` conflict we have both the latest server
     * revision AND latest server configuration before any write, rebasing the user's draft onto
     * the fresh server configuration so unrelated edits made elsewhere are never clobbered.
     */
    private suspend fun refreshConflictBaseIfNeeded(conflict: ExtensionConfigConflict): String? {
        if (conflict.latestLoaded && conflict.latestConfig != null && conflict.latestRevision != null) {
            return conflict.latestRevision
        }
        val fresh = api.extension(id)
        pendingCascades.clear()
        mutable.update { prev ->
            val base = prev.detail?.config ?: JsonObject(emptyMap())
            val rebased = ExtensionDraft.rebase(base, prev.draft, fresh.config, prev.requiredEntryLists)
            prev.copy(
                detail = fresh,
                loadFailed = false,
                draft = rebased,
                entryKeys = keysFor(fresh, rebased),
                configConflict = prev.configConflict?.copy(
                    latestRevision = fresh.revision,
                    latestConfig = fresh.config,
                    latestLoaded = true,
                ),
            )
        }
        return fresh.revision
    }

    /** Saves the whole draft; a field the hub refuses keeps the draft and shows beside that field. */
    suspend fun save(): Boolean {
        if (!state.value.canSave) return false
        mutable.update { it.copy(saving = true, fieldErrors = emptyMap(), error = null) }
        return try {
            val existingConflict = state.value.configConflict
            val expectedRevision = if (existingConflict != null) {
                refreshConflictBaseIfNeeded(existingConflict)
            } else {
                state.value.detail?.revision
            }
            val current = state.value
            val payload = ExtensionDraft.compact(current.draft, current.requiredEntryLists)
            run(saved = true) { api.setConfig(id, payload, expectedRevision) }.also { if (it) ExtensionChanges.changed(api) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = res.getString(R.string.settings_ext_not_changed, failureReasonText(error).resolve(res))) }
            false
        } finally { mutable.update { it.copy(saving = false) } }
    }

    /** Reloads the latest server configuration while keeping the user's unsaved edits intact. */
    suspend fun reloadKeepingDraft(): Boolean {
        if (state.value.loading || state.value.saving || state.value.busy) return false
        mutable.update { it.copy(loading = true, error = null) }
        return try {
            val fresh = api.extension(id)
            pendingCascades.clear()
            mutable.update { prev ->
                val base = prev.detail?.config ?: JsonObject(emptyMap())
                val rebased = ExtensionDraft.rebase(base, prev.draft, fresh.config, prev.requiredEntryLists)
                prev.copy(
                    detail = fresh,
                    loadFailed = false,
                    draft = rebased,
                    entryKeys = keysFor(fresh, rebased),
                    configConflict = (prev.configConflict ?: ExtensionConfigConflict()).copy(
                        latestRevision = fresh.revision,
                        latestConfig = fresh.config,
                        latestLoaded = true,
                    ),
                    error = null,
                )
            }
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = res.getString(R.string.settings_ext_load_failed, failureReasonText(error).resolve(res))) }
            false
        } finally {
            mutable.update { it.copy(loading = false) }
        }
    }

    /** Applies the preserved extension draft onto the latest server revision. */
    suspend fun applyDraftToLatest(): Boolean {
        val conflict = state.value.configConflict ?: return save()
        if (state.value.saving || state.value.busy || state.value.loading || state.value.numberProblems.isNotEmpty()) return false
        mutable.update { it.copy(saving = true, fieldErrors = emptyMap(), error = null) }
        return try {
            val latestRev = refreshConflictBaseIfNeeded(conflict)
            val current = state.value
            val immediatePath = conflict.immediatePath
            val savedDetail = if (immediatePath != null) {
                val base = current.configConflict?.latestConfig ?: current.detail?.config ?: JsonObject(emptyMap())
                val next = ExtensionDraft.compact(ExtensionDraft.set(base, immediatePath, conflict.immediateValue), current.requiredEntryLists)
                api.setConfigPreservingEntries(id, next, latestRev)
            } else {
                val payload = ExtensionDraft.compact(current.draft, current.requiredEntryLists)
                api.setConfig(id, payload, latestRev)
            }
            pendingCascades.clear()
            mutable.update { prev ->
                val keepOtherEdits = immediatePath != null &&
                    ExtensionDraft.compact(ExtensionDraft.set(prev.draft, immediatePath, ExtensionDraft.value(savedDetail.config, immediatePath)), prev.requiredEntryLists) !=
                    ExtensionDraft.compact(savedDetail.config, prev.requiredEntryLists)
                val nextDraft = if (keepOtherEdits) {
                    ExtensionDraft.set(prev.draft, immediatePath, ExtensionDraft.value(savedDetail.config, immediatePath))
                } else savedDetail.config
                prev.copy(
                    detail = savedDetail,
                    loadFailed = false,
                    draft = nextDraft,
                    entryKeys = keysFor(savedDetail, nextDraft),
                    numberText = if (keepOtherEdits) prev.numberText else emptyMap(),
                    numberProblems = if (keepOtherEdits) prev.numberProblems else emptyMap(),
                    fieldErrors = emptyMap(),
                    configConflict = null,
                    error = null,
                )
            }
            ExtensionChanges.changed(api)
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (moved: ExtensionSettingsMoved) {
            applyConfigConflict(moved, conflict.immediatePath, conflict.immediateValue)
            false
        } catch (refused: ExtensionConfigRejected) {
            val reason = refused.message ?: res.getString(R.string.settings_ext_config_wrong)
            val drawn = refused.field in ExtensionDraft.paths(state.value.detail?.form.orEmpty(), state.value.draft)
            mutable.update {
                if (drawn) it.copy(fieldErrors = mapOf(refused.field to reason), error = null)
                else it.copy(fieldErrors = emptyMap(), error = res.getString(R.string.settings_ext_not_saved,
                    listOf(refused.field, reason).filter { f -> f.isNotBlank() }.joinToString(res.getString(R.string.settings_ext_colon))))
            }
            false
        } catch (error: Exception) {
            mutable.update { it.copy(error = res.getString(R.string.settings_ext_not_changed, failureReasonText(error).resolve(res))) }
            false
        } finally {
            mutable.update { it.copy(saving = false) }
        }
    }

    /** Discards the unsaved draft and adopts the latest configuration from the hub. */
    suspend fun discardDraftAndUseLatest(): Boolean {
        if (state.value.loading || state.value.saving || state.value.busy) return false
        mutable.update { it.copy(loading = true, error = null, fieldErrors = emptyMap()) }
        return try {
            val fresh = api.extension(id)
            pendingCascades.clear()
            mutable.update {
                it.copy(
                    detail = fresh,
                    loadFailed = false,
                    draft = fresh.config,
                    entryKeys = keysFor(fresh, fresh.config),
                    numberText = emptyMap(),
                    numberProblems = emptyMap(),
                    fieldErrors = emptyMap(),
                    configConflict = null,
                    error = null,
                )
            }
            true
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(error = res.getString(R.string.settings_ext_load_failed, failureReasonText(error).resolve(res))) }
            false
        } finally {
            mutable.update { it.copy(loading = false) }
        }
    }

    private fun applyConfigConflict(
        moved: ExtensionSettingsMoved,
        immediatePath: List<String>? = null,
        immediateValue: JsonElement? = null,
    ) {
        val remoteConfig = moved.currentConfig
        val remoteRevision = moved.currentRevision
        val latestLoaded = remoteRevision != null && remoteConfig != null
        if (remoteConfig != null) pendingCascades.clear()
        mutable.update { prev ->
            // Keep detail's config and revision paired: only advance detail when the server sent a
            // complete config snapshot; otherwise preserve the pre-conflict base for later rebase.
            val updatedDetail = prev.detail?.let { d ->
                if (remoteConfig != null) {
                    d.copy(
                        config = remoteConfig,
                        revision = remoteRevision ?: d.revision,
                    )
                } else d
            }
            val nextDraft = if (remoteConfig != null && prev.detail != null) {
                ExtensionDraft.rebase(prev.detail.config, prev.draft, remoteConfig, prev.requiredEntryLists)
            } else prev.draft
            prev.copy(
                detail = updatedDetail,
                draft = nextDraft,
                entryKeys = if (updatedDetail != null) keysFor(updatedDetail, nextDraft) else prev.entryKeys,
                fieldErrors = emptyMap(),
                configConflict = ExtensionConfigConflict(
                    latestRevision = remoteRevision,
                    latestConfig = remoteConfig,
                    latestLoaded = latestLoaded,
                    immediatePath = immediatePath,
                    immediateValue = immediateValue,
                ),
                error = null,
            )
        }
    }

    suspend fun setSecret(name: String, value: String): Boolean {
        val trimmed = value.trim()
        if (trimmed.isEmpty()) return false
        return busy { run { api.setSecret(id, name, trimmed) } }
    }

    suspend fun setSecretReference(name: String, reference: String): Boolean {
        val trimmed = reference.trim()
        if (trimmed.isEmpty()) return false
        return busy { run { api.setSecretReference(id, name, trimmed) } }
    }

    suspend fun clearSecret(name: String): Boolean = busy { run { api.clearSecret(id, name) } }

    suspend fun removeHandoffRule(rule: persona.core.contracts.api.HandoffRule): Boolean =
        busy { run { api.removeHandoffRule(id, rule.id) } }

    /** A market extension's own auto-upgrade switch (docs/extensions/extensions.md "Auto-upgrade"). */
    suspend fun setAutoUpgrade(on: Boolean): Boolean = busy {
        run(failed = if (on) R.string.settings_ext_auto_upgrade_on_failed else R.string.settings_ext_auto_upgrade_off_failed) { api.setAutoUpgrade(id, on) }
    }

    /**
     * A switch that takes effect at once (a machine of a machine list): the saved configuration with this one value
     * changed goes to the hub with `preserve_entries=1`, so stale immediate writes never clobber entries added
     * elsewhere; any other edit stays in the draft, unsaved. Refused, the switch goes back.
     */
    suspend fun saveNow(path: List<String>, value: JsonElement?): Boolean {
        val initial = state.value
        if (initial.configConflict?.latestConfig == null && initial.detail?.config == null) return false
        if (initial.busy || initial.saving || initial.loading || initial.loadFailed || initial.updates.checking) return false
        mutable.update { it.copy(busy = true, error = null) }
        var rollbackBase: JsonObject? = null
        return try {
            val existingConflict = state.value.configConflict
            val expectedRevision = if (existingConflict != null) {
                refreshConflictBaseIfNeeded(existingConflict)
            } else {
                state.value.detail?.revision
            }
            val current = state.value
            val saved = current.configConflict?.latestConfig ?: current.detail?.config ?: return false
            val requiredLists = current.requiredEntryLists
            val wasDirty = current.dirty
            rollbackBase = saved
            mutable.update { it.copy(draft = ExtensionDraft.set(it.draft, path, value)) }
            val detail = api.setConfigPreservingEntries(
                id,
                ExtensionDraft.compact(ExtensionDraft.set(saved, path, value), requiredLists),
                expectedRevision,
            )
            if (!wasDirty) pendingCascades.clear()
            mutable.update {
                if (wasDirty) it.copy(detail = detail, configConflict = null, draft = ExtensionDraft.set(it.draft, path, ExtensionDraft.value(detail.config, path)))
                else it.copy(detail = detail, configConflict = null, draft = detail.config, entryKeys = keysFor(detail, detail.config))
            }
            ExtensionChanges.changed(api)
            true
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (moved: ExtensionSettingsMoved) {
            applyConfigConflict(moved, immediatePath = path, immediateValue = value)
            false
        } catch (error: Exception) {
            val reason = (error as? ExtensionConfigRejected)?.message ?: failureReasonText(error).resolve(res)
            val restoreFrom = rollbackBase
            mutable.update {
                it.copy(
                    draft = if (restoreFrom != null) ExtensionDraft.set(it.draft, path, ExtensionDraft.value(restoreFrom, path)) else it.draft,
                    error = res.getString(R.string.settings_ext_not_saved, reason),
                )
            }
            false
        } finally { mutable.update { it.copy(busy = false) } }
    }

    /** What the last uninstall that went through removed (its members, #1154). */
    var removal: ExtensionRemoval? = null
        private set

    /**
     * Removes an extension installed from a market; its data folder stays when [keepData]. [members]: a pack's installed
     * members too (`members=1`, #1154); some gone and some not is said in [ExtensionState.partial].
     */
    suspend fun uninstall(keepData: Boolean, cascade: Boolean = false, members: Boolean = false): Boolean {
        if (state.value.busy || state.value.saving || state.value.loading || state.value.loadFailed || state.value.updates.checking) return false
        removal = null
        mutable.update { it.copy(busy = true, error = null, partial = null, removalNotice = null) }
        return try {
            val completed = api.uninstall(id, keepData, cascade, members)
            removal = completed
            val name = state.value.detail?.extension?.name?.ifBlank { null } ?: id
            val notice = extensionRemovalNotice(res, name, members, completed)
            mutable.update { it.copy(removalNotice = notice) }
            ExtensionChanges.changed(api)
            true
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (refused: ExtensionHasDependents) {
            mutable.update { it.copy(cascade = ExtensionCascade(refused.dependents.map { d -> d.label }, keepData, members)) }
            false
        } catch (partial: ExtensionPartialUninstall) {
            mutable.update { it.copy(partial = PackPartial.of(partial)) }
            ExtensionChanges.changed(api)
            false
        } catch (error: Exception) {
            mutable.update { it.copy(error = res.getString(R.string.settings_ext_not_removed, failureReasonText(error).resolve(res))) }
            false
        } finally { mutable.update { it.copy(busy = false) } }
    }

    private suspend fun busy(block: suspend () -> Boolean): Boolean {
        if (state.value.busy || state.value.saving || state.value.loading || state.value.loadFailed || state.value.updates.checking) return false
        mutable.update { it.copy(busy = true) }
        return try { block().also { if (it) ExtensionChanges.changed(api) } } finally { mutable.update { it.copy(busy = false) } }
    }

    /**
     * Puts the hub's answer in. The draft follows it after a save, or while it holds no edit; an edit the user has
     * not saved survives switching the extension or setting a secret. [failed] words a failure of its own (one argument,
     * the reason) in place of the generic one.
     */
    private suspend fun run(saved: Boolean = false, failed: Int? = null, call: suspend () -> ExtensionDetail): Boolean = try {
        val detail = call()
        var resetPending = false
        mutable.update {
            val follow = saved || (!it.dirty && it.configConflict == null)
            resetPending = follow || it.configConflict != null
            val nextDraft = when {
                follow -> detail.config
                it.configConflict != null && it.detail != null ->
                    ExtensionDraft.rebase(it.detail.config, it.draft, detail.config, it.requiredEntryLists)
                else -> it.draft
            }
            val nextConflict = when {
                saved -> null
                it.configConflict != null -> it.configConflict.copy(
                    latestRevision = detail.revision,
                    latestConfig = detail.config,
                    latestLoaded = true,
                )
                else -> null
            }
            it.copy(
                detail = detail, error = null,
                updates = if (it.detail?.extension?.version != detail.extension.version) it.updates.copy(checked = false, candidate = null) else it.updates,
                draft = nextDraft,
                entryKeys = if (follow || it.configConflict != null) keysFor(detail, nextDraft) else it.entryKeys,
                numberText = if (follow) emptyMap() else it.numberText,
                numberProblems = if (follow) emptyMap() else it.numberProblems,
                configConflict = nextConflict,
            )
        }
        if (resetPending) pendingCascades.clear()
        true
    } catch (cancelled: CancellationException) { throw cancelled }
    catch (moved: ExtensionSettingsMoved) {
        applyConfigConflict(moved)
        false
    } catch (refused: ExtensionConfigRejected) {
        val reason = refused.message ?: res.getString(R.string.settings_ext_config_wrong)
        // A field the form does not draw (an older form, a whole-object rule) has nowhere to show: it goes on top.
        val drawn = refused.field in ExtensionDraft.paths(state.value.detail?.form.orEmpty(), state.value.draft)
        mutable.update {
            if (drawn) it.copy(fieldErrors = mapOf(refused.field to reason), error = null)
            else it.copy(fieldErrors = emptyMap(), error = res.getString(R.string.settings_ext_not_saved,
                listOf(refused.field, reason).filter { f -> f.isNotBlank() }.joinToString(res.getString(R.string.settings_ext_colon))))
        }
        false
    } catch (refused: ExtensionHasDependents) {
        // Only switching it off is refused so; asked, it goes on with cascade.
        mutable.update { it.copy(cascade = ExtensionCascade(refused.dependents.map { d -> d.label }), error = null) }
        false
    } catch (error: Exception) {
        mutable.update { it.copy(error = res.getString(failed ?: if (it.detail == null) R.string.settings_ext_load_failed else R.string.settings_ext_not_changed, failureReasonText(error).resolve(res))) }
        false
    }

    companion object {
        internal const val DEFAULT_MAX_ENTRIES = 32
        internal const val DEFAULT_MAX_OBJECT_ITEMS = 64
    }
}
