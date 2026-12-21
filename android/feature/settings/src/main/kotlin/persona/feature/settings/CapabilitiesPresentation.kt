package persona.feature.settings

import android.content.res.Resources
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.asSharedFlow
import persona.core.contracts.api.CapabilityScopeUnverifiedException
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.generated.CapabilityAvailability
import persona.core.contracts.generated.CapabilityAvailabilityReason
import persona.core.contracts.generated.CapabilityKind
import persona.core.contracts.generated.CapabilityModuleLifecycle
import persona.core.contracts.generated.CapabilityOrigin
import persona.core.contracts.generated.CapabilityRef
import persona.core.contracts.generated.CapabilityRelationshipIssue
import persona.core.contracts.generated.CapabilityState
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon

/** In-process invalidation signal emitted after a built-in module toggle or manager restart. */
internal object CapabilityChanges {
    private val mutable = MutableSharedFlow<String>(extraBufferCapacity = 8)
    val updates = mutable.asSharedFlow()

    fun notify(managerId: String) {
        mutable.tryEmit(managerId)
    }
}

internal data class BuiltinModuleCopy(
    val title: String,
    val description: String,
)

private data class BuiltinModuleMeta(
    val titleRes: Int,
    val descRes: Int,
    val icon: () -> PhIcon,
)

/** Localized titles, descriptions, and icons for all 22 built-in server modules (aligned with Web). */
private val BUILTIN_MODULE_META: Map<String, BuiltinModuleMeta> = mapOf(
    "briefing" to BuiltinModuleMeta(R.string.settings_cap_module_briefing_title, R.string.settings_cap_module_briefing_desc, { PersonaIcons.today }),
    "cache-monitor" to BuiltinModuleMeta(R.string.settings_cap_module_cache_monitor_title, R.string.settings_cap_module_cache_monitor_desc, { PersonaIcons.diagnostics }),
    "computer-use" to BuiltinModuleMeta(R.string.settings_cap_module_computer_use_title, R.string.settings_cap_module_computer_use_desc, { PersonaIcons.machine }),
    "engines-extra" to BuiltinModuleMeta(R.string.settings_cap_module_engines_extra_title, R.string.settings_cap_module_engines_extra_desc, { PersonaIcons.terminal }),
    "execution-pools" to BuiltinModuleMeta(R.string.settings_cap_module_execution_pools_title, R.string.settings_cap_module_execution_pools_desc, { PersonaIcons.server }),
    "github" to BuiltinModuleMeta(R.string.settings_cap_module_github_title, R.string.settings_cap_module_github_desc, { PersonaIcons.gitBranch }),
    "health" to BuiltinModuleMeta(R.string.settings_cap_module_health_title, R.string.settings_cap_module_health_desc, { PersonaIcons.health }),
    "imessage" to BuiltinModuleMeta(R.string.settings_cap_module_imessage_title, R.string.settings_cap_module_imessage_desc, { PersonaIcons.message }),
    "knowledge-history" to BuiltinModuleMeta(R.string.settings_cap_module_knowledge_history_title, R.string.settings_cap_module_knowledge_history_desc, { PersonaIcons.knowledge }),
    "lark" to BuiltinModuleMeta(R.string.settings_cap_module_lark_title, R.string.settings_cap_module_lark_desc, { PersonaIcons.sendMail }),
    "mail" to BuiltinModuleMeta(R.string.settings_cap_module_mail_title, R.string.settings_cap_module_mail_desc, { PersonaIcons.mail }),
    "office" to BuiltinModuleMeta(R.string.settings_cap_module_office_title, R.string.settings_cap_module_office_desc, { PersonaIcons.document }),
    "personal-todos" to BuiltinModuleMeta(R.string.settings_cap_module_personal_todos_title, R.string.settings_cap_module_personal_todos_desc, { PersonaIcons.todo }),
    "phone-extra" to BuiltinModuleMeta(R.string.settings_cap_module_phone_extra_title, R.string.settings_cap_module_phone_extra_desc, { PersonaIcons.phone }),
    "recording" to BuiltinModuleMeta(R.string.settings_cap_module_recording_title, R.string.settings_cap_module_recording_desc, { PersonaIcons.recording }),
    "screen-share" to BuiltinModuleMeta(R.string.settings_cap_module_screen_share_title, R.string.settings_cap_module_screen_share_desc, { PersonaIcons.screen }),
    "second-opinion" to BuiltinModuleMeta(R.string.settings_cap_module_second_opinion_title, R.string.settings_cap_module_second_opinion_desc, { PersonaIcons.ai }),
    "task-workspace" to BuiltinModuleMeta(R.string.settings_cap_module_task_workspace_title, R.string.settings_cap_module_task_workspace_desc, { PersonaIcons.space }),
    "voice" to BuiltinModuleMeta(R.string.settings_cap_module_voice_title, R.string.settings_cap_module_voice_desc, { PersonaIcons.voiceChannel }),
    "volc" to BuiltinModuleMeta(R.string.settings_cap_module_volc_title, R.string.settings_cap_module_volc_desc, { PersonaIcons.voiceSpeaking }),
    "web-publishing" to BuiltinModuleMeta(R.string.settings_cap_module_web_publishing_title, R.string.settings_cap_module_web_publishing_desc, { PersonaIcons.servedPage }),
    "weekly-review" to BuiltinModuleMeta(R.string.settings_cap_module_weekly_review_title, R.string.settings_cap_module_weekly_review_desc, { PersonaIcons.calendarView }),
)

internal val KNOWN_BUILTIN_MODULE_IDS: Set<String> = BUILTIN_MODULE_META.keys

internal fun builtinModuleCopy(res: Resources, moduleId: String?): BuiltinModuleCopy? {
    val meta = moduleId?.let(BUILTIN_MODULE_META::get) ?: return null
    return BuiltinModuleCopy(
        title = res.getString(meta.titleRes),
        description = res.getString(meta.descRes),
    )
}

/**
 * Maps server-provided semantic category icon tokens to [PersonaIcons], gracefully falling back
 * to a generic icon for unknown or omitted tokens so future server categories need zero app releases.
 */
internal fun resolveCategoryIcon(icon: String?): PhIcon = when (icon?.trim()) {
    "channels" -> PersonaIcons.channels
    "archive" -> PersonaIcons.archive
    "byApp" -> PersonaIcons.byApp
    "skills" -> PersonaIcons.skills
    "recording" -> PersonaIcons.recording
    "model" -> PersonaIcons.model
    "lightMode" -> PersonaIcons.lightMode
    "machine" -> PersonaIcons.machine
    "diagnostics" -> PersonaIcons.diagnostics
    else -> PersonaIcons.plugins
}

internal fun capabilityItemIcon(
    ref: CapabilityRef,
    moduleId: String?,
    categoryIcon: String?,
): PhIcon {
    moduleId?.let(BUILTIN_MODULE_META::get)?.let { return it.icon() }
    BUILTIN_MODULE_META[ref.id.raw]?.let { return it.icon() }
    return when {
        ref.id.raw == "feishu-bot" || ref.id.raw == "feishu" -> PersonaIcons.sendMail
        ref.id.raw == "iphone" -> PersonaIcons.phone
        ref.id.raw == "apps" && ref.kind == CapabilityKind.Channel -> PersonaIcons.thisDevice
        categoryIcon != null -> resolveCategoryIcon(categoryIcon)
        ref.kind == CapabilityKind.Channel -> PersonaIcons.channels
        ref.kind == CapabilityKind.Connector -> PersonaIcons.plugins
        ref.kind == CapabilityKind.PushSource || ref.kind == CapabilityKind.Subscription -> PersonaIcons.inProgress
        ref.kind == CapabilityKind.Extension -> PersonaIcons.skills
        else -> PersonaIcons.plugins
    }
}

internal fun isPersonaAppCapability(ref: CapabilityRef): Boolean =
    ref.kind == CapabilityKind.Channel && ref.id.raw == "apps"

internal fun isBuiltinCapabilityOrigin(
    origin: CapabilityOrigin,
    ref: CapabilityRef,
    lifecycle: CapabilityModuleLifecycle?,
): Boolean = when (origin) {
    CapabilityOrigin.BuiltinModule,
    CapabilityOrigin.BuiltinService,
    CapabilityOrigin.BuiltinExtension,
    -> true
    CapabilityOrigin.StandaloneConnector -> lifecycle?.compiled == true
    else -> isPersonaAppCapability(ref)
}

internal fun isInstalledCapabilityOrigin(origin: CapabilityOrigin): Boolean =
    origin == CapabilityOrigin.InstalledExtension || origin == CapabilityOrigin.ConfiguredExtension

internal fun capabilityOriginLabel(res: Resources, origin: CapabilityOrigin): String = when (origin) {
    CapabilityOrigin.BuiltinModule,
    CapabilityOrigin.BuiltinService,
    CapabilityOrigin.BuiltinExtension,
    -> res.getString(R.string.settings_cap_origin_builtin)
    CapabilityOrigin.InstalledExtension -> res.getString(R.string.settings_cap_origin_installed)
    CapabilityOrigin.ConfiguredExtension -> res.getString(R.string.settings_cap_origin_configured)
    CapabilityOrigin.StandaloneChannel -> res.getString(R.string.settings_cap_origin_channel)
    CapabilityOrigin.StandaloneConnector -> res.getString(R.string.settings_cap_origin_connector)
    CapabilityOrigin.StandalonePushSource -> res.getString(R.string.settings_cap_origin_push_source)
    CapabilityOrigin.StandaloneSubscription -> res.getString(R.string.settings_cap_origin_subscription)
    is CapabilityOrigin.Unknown -> origin.raw.replace('_', ' ').ifBlank { res.getString(R.string.settings_cap_origin_installed) }
}

internal data class CapabilityStatusDisplay(
    val text: String,
    val tone: IntegrationStatusTone,
    val group: IntegrationGroup,
)

internal fun capabilityStatusDisplay(
    res: Resources,
    availability: CapabilityAvailability,
    ref: CapabilityRef,
    lifecycle: CapabilityModuleLifecycle?,
    relationshipIssue: CapabilityRelationshipIssue?,
): CapabilityStatusDisplay {
    val effectiveRestartRequired = lifecycle?.compiled == true && lifecycle.restartRequired
    if (effectiveRestartRequired) {
        return CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_module_restart_pending),
            tone = IntegrationStatusTone.Attention,
            group = IntegrationGroup.Attention,
        )
    }
    if (isPersonaAppCapability(ref) &&
        (availability.state == CapabilityState.ReadOnly || availability.state == CapabilityState.Available)
    ) {
        return CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_default_available),
            tone = IntegrationStatusTone.Active,
            group = IntegrationGroup.Available,
        )
    }
    val base = when (availability.state) {
        CapabilityState.Available -> CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_available),
            tone = IntegrationStatusTone.Active,
            group = IntegrationGroup.InUse,
        )
        CapabilityState.NeedsSetup -> CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_not_configured),
            tone = IntegrationStatusTone.Neutral,
            group = IntegrationGroup.Available,
        )
        CapabilityState.Disabled -> CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_off),
            tone = IntegrationStatusTone.Neutral,
            group = IntegrationGroup.Available,
        )
        CapabilityState.ModuleOff -> CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_module_off),
            tone = IntegrationStatusTone.Neutral,
            group = IntegrationGroup.Available,
        )
        CapabilityState.ReadOnly -> CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_read_only),
            tone = IntegrationStatusTone.Neutral,
            group = IntegrationGroup.Available,
        )
        CapabilityState.Unavailable -> when (availability.reason) {
            CapabilityAvailabilityReason.RateLimited -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_rate_limited),
                tone = IntegrationStatusTone.Attention,
                group = IntegrationGroup.Attention,
            )
            CapabilityAvailabilityReason.NotConnected -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_not_connected),
                tone = IntegrationStatusTone.Attention,
                group = IntegrationGroup.Attention,
            )
            CapabilityAvailabilityReason.SignedOut -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_signed_out),
                tone = IntegrationStatusTone.Attention,
                group = IntegrationGroup.Attention,
            )
            CapabilityAvailabilityReason.NoPermission -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_no_permission),
                tone = IntegrationStatusTone.Attention,
                group = IntegrationGroup.Attention,
            )
            CapabilityAvailabilityReason.Incompatible -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_incompatible),
                tone = IntegrationStatusTone.Error,
                group = IntegrationGroup.Attention,
            )
            CapabilityAvailabilityReason.RuntimeError -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_error),
                tone = IntegrationStatusTone.Error,
                group = IntegrationGroup.Attention,
            )
            else -> CapabilityStatusDisplay(
                text = res.getString(R.string.settings_cap_status_unavailable),
                tone = IntegrationStatusTone.Error,
                group = IntegrationGroup.Attention,
            )
        }
        is CapabilityState.Unknown -> CapabilityStatusDisplay(
            text = res.getString(R.string.settings_cap_status_available),
            tone = IntegrationStatusTone.Neutral,
            group = IntegrationGroup.Available,
        )
    }
    if (relationshipIssue != null && base.group != IntegrationGroup.Attention) {
        return base.copy(tone = IntegrationStatusTone.Attention, group = IntegrationGroup.Attention)
    }
    return base
}

internal fun capabilityRelationshipIssueText(res: Resources, issue: CapabilityRelationshipIssue): String = when (issue) {
    CapabilityRelationshipIssue.AmbiguousOwner -> res.getString(R.string.settings_cap_rel_ambiguous_owner)
    CapabilityRelationshipIssue.OwnerConflict -> res.getString(R.string.settings_cap_rel_owner_conflict)
    CapabilityRelationshipIssue.OwnerMissing -> res.getString(R.string.settings_cap_rel_owner_missing)
    CapabilityRelationshipIssue.OwnerUnavailable -> res.getString(R.string.settings_cap_rel_owner_unavailable)
    is CapabilityRelationshipIssue.Unknown -> issue.raw.replace('_', ' ')
}

internal data class ContributionPointDisplay(
    val icon: PhIcon,
    val label: String,
)

private val CONTRIBUTION_POINTS: Map<String, Pair<() -> PhIcon, Int>> = mapOf(
    "mcp_tools" to ({ PersonaIcons.ai } to R.string.settings_cap_contrib_mcp_tools),
    "tools" to ({ PersonaIcons.ai } to R.string.settings_cap_contrib_tools),
    "hub_routes" to ({ PersonaIcons.link } to R.string.settings_cap_contrib_hub_routes),
    "api" to ({ PersonaIcons.link } to R.string.settings_cap_contrib_api),
    "shell_places" to ({ PersonaIcons.byApp } to R.string.settings_cap_contrib_shell_places),
    "ui" to ({ PersonaIcons.space } to R.string.settings_cap_contrib_ui),
    "background_jobs" to ({ PersonaIcons.inProgress } to R.string.settings_cap_contrib_background_jobs),
    "schedules" to ({ PersonaIcons.schedule } to R.string.settings_cap_contrib_schedules),
    "skills" to ({ PersonaIcons.skills } to R.string.settings_cap_contrib_skills),
    "settings" to ({ PersonaIcons.settings } to R.string.settings_cap_contrib_settings),
    "prompt_sections" to ({ PersonaIcons.knowledge } to R.string.settings_cap_contrib_prompt_sections),
    "chat_card_kinds" to ({ PersonaIcons.space } to R.string.settings_cap_contrib_chat_card_kinds),
    "composer_actions" to ({ PersonaIcons.add } to R.string.settings_cap_contrib_composer_actions),
    "chat_accessories" to ({ PersonaIcons.conversation } to R.string.settings_cap_contrib_chat_accessories),
    "channel" to ({ PersonaIcons.channels } to R.string.settings_cap_contrib_channels),
    "channel_kinds" to ({ PersonaIcons.channels } to R.string.settings_cap_contrib_channels),
    "connectors" to ({ PersonaIcons.plugins } to R.string.settings_cap_contrib_connectors),
    "node_programs" to ({ PersonaIcons.machine } to R.string.settings_cap_contrib_node_programs),
    "push_categories" to ({ PersonaIcons.notifications } to R.string.settings_cap_contrib_notifications),
    "notification_categories" to ({ PersonaIcons.notifications } to R.string.settings_cap_contrib_notifications),
    "db_migrations" to ({ PersonaIcons.archive } to R.string.settings_cap_contrib_storage),
    "i18n_namespaces" to ({ PersonaIcons.servedPage } to R.string.settings_cap_contrib_i18n),
    "frame_handlers" to ({ PersonaIcons.diagnostics } to R.string.settings_cap_contrib_realtime),
    "transcription" to ({ PersonaIcons.dictate } to R.string.settings_cap_contrib_transcription),
    "tts" to ({ PersonaIcons.voiceSpeaking } to R.string.settings_cap_contrib_tts),
    "voice" to ({ PersonaIcons.voiceChannel } to R.string.settings_cap_contrib_voice),
    "theme" to ({ PersonaIcons.lightMode } to R.string.settings_cap_contrib_themes),
    "themes" to ({ PersonaIcons.lightMode } to R.string.settings_cap_contrib_themes),
)

internal fun contributionPointDisplay(res: Resources, point: String): ContributionPointDisplay {
    val known = CONTRIBUTION_POINTS[point]
    if (known != null) {
        return ContributionPointDisplay(known.first(), res.getString(known.second))
    }
    val readable = point.replace('_', ' ').replace('-', ' ').trim()
    val label = readable.replaceFirstChar { if (it.isLowerCase()) it.titlecase(java.util.Locale.ROOT) else it.toString() }
        .ifBlank { point }
    return ContributionPointDisplay(PersonaIcons.plugins, label)
}

internal fun capabilityErrorMessage(res: Resources, error: Throwable, detail: Boolean = false): String {
    if (error is CapabilityScopeUnverifiedException) {
        return res.getString(R.string.settings_cap_scope_unverified)
    }
    val coded = error as? HubCodedFailure
    return when (coded?.status) {
        403 -> res.getString(R.string.settings_cap_forbidden)
        404 -> if (detail) res.getString(R.string.settings_cap_not_found) else res.getString(R.string.settings_cap_load_failed)
        503 -> res.getString(R.string.settings_cap_unavailable)
        else -> {
            val detailMsg = error.message?.trim().orEmpty()
            if (detailMsg.isNotEmpty()) {
                res.getString(if (detail) R.string.settings_cap_detail_error else R.string.settings_cap_load_error, detailMsg)
            } else {
                res.getString(R.string.settings_cap_load_failed)
            }
        }
    }
}

internal fun managerRestartErrorMessage(res: Resources, error: Throwable): String {
    val coded = hubCodedFailure(error)
    return when {
        coded?.code == "not_supervised" -> res.getString(R.string.settings_cap_restart_err_not_supervised)
        coded?.code == "restart_unsupported" -> res.getString(R.string.settings_cap_restart_err_unsupported)
        coded?.code == "manager_quiesced" -> res.getString(R.string.settings_cap_restart_err_quiesced)
        coded?.code == "assistant_offline" -> res.getString(R.string.settings_cap_restart_err_offline)
        coded?.status == 404 && coded.code.isNullOrBlank() -> res.getString(R.string.settings_cap_restart_err_unsupported)
        else -> error.message?.takeIf(String::isNotBlank) ?: res.getString(R.string.settings_cap_restart_err_unsupported)
    }
}
