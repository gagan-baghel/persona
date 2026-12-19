package persona.feature.settings

import android.content.res.Resources
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesErrorCodes
import persona.core.contracts.api.hubCodedFailure
import persona.core.domain.externalsources.ExternalReferenceDraft
import persona.core.domain.externalsources.ExternalSourcesDraft
import persona.core.hub.HubFailure

internal object ExternalSourcesText {
    fun providerLabel(res: Resources, provider: String): String = when (ExternalSourcesDraft.providerOf(provider)) {
        "lark" -> res.getString(R.string.settings_ext_src_provider_lark)
        "github" -> res.getString(R.string.settings_ext_src_provider_github)
        "mail" -> res.getString(R.string.settings_ext_src_provider_mail)
        "subscription" -> res.getString(R.string.settings_ext_src_provider_subscription)
        else -> provider
    }

    fun nodeLabel(res: Resources, kind: String): String = when (kind.trim().lowercase()) {
        "chat" -> res.getString(R.string.settings_ext_src_node_chat)
        "repository" -> res.getString(R.string.settings_ext_src_node_repository)
        "mailbox" -> res.getString(R.string.settings_ext_src_node_mailbox)
        "label" -> res.getString(R.string.settings_ext_src_node_label)
        "thread" -> res.getString(R.string.settings_ext_src_node_thread)
        "pull_request" -> res.getString(R.string.settings_ext_src_node_pull_request)
        "issue" -> res.getString(R.string.settings_ext_src_node_issue)
        "source" -> res.getString(R.string.settings_ext_src_node_source)
        "item" -> res.getString(R.string.settings_ext_src_node_item)
        else -> kind
    }

    fun externalRefLabel(res: Resources, ref: ExternalRef): String {
        val root = listOfNotNull(
            providerLabel(res, ref.provider).takeIf { it.isNotBlank() },
            ref.channel?.takeIf { it.isNotBlank() },
        ).joinToString(" · ")
        if (ref.container == null && ref.item == null) return root
        return listOfNotNull(
            root.takeIf { it.isNotBlank() },
            ref.container?.id?.takeIf { it.isNotBlank() },
            ref.item?.let { "${nodeLabel(res, it.kind)} ${it.id}".trim() }?.takeIf { it.isNotBlank() },
        ).joinToString(" · ")
    }

    fun containerScopeLabel(res: Resources, draft: ExternalReferenceDraft): String = when (draft.container.kind) {
        "chat" -> res.getString(R.string.settings_ext_src_scope_chat)
        "repository" -> res.getString(R.string.settings_ext_src_scope_repository)
        "mailbox", "label" -> res.getString(R.string.settings_ext_src_scope_mailbox)
        else -> res.getString(R.string.settings_ext_src_scope_container)
    }

    fun itemScopeLabel(res: Resources, draft: ExternalReferenceDraft): String = when (draft.item.kind) {
        "thread" -> res.getString(R.string.settings_ext_src_scope_thread)
        "pull_request" -> res.getString(R.string.settings_ext_src_scope_pull_request)
        "issue" -> res.getString(R.string.settings_ext_src_scope_issue)
        else -> res.getString(R.string.settings_ext_src_scope_item)
    }

    fun policyOptionLabel(res: Resources, value: String): String = when (value) {
        "off" -> res.getString(R.string.settings_ext_src_option_off)
        "realtime" -> res.getString(R.string.settings_ext_src_option_realtime)
        "digest" -> res.getString(R.string.settings_ext_src_option_digest)
        "on_demand" -> res.getString(R.string.settings_ext_src_option_on_demand)
        "owner" -> res.getString(R.string.settings_ext_src_option_owner)
        "fyi" -> res.getString(R.string.settings_ext_src_option_fyi)
        "ask_owner" -> res.getString(R.string.settings_ext_src_option_ask_owner)
        "auto_todo" -> res.getString(R.string.settings_ext_src_option_auto_todo)
        else -> value
    }

    fun policyOriginLabel(res: Resources, source: String): String = when (source) {
        "default" -> res.getString(R.string.settings_ext_src_from_default)
        "channel" -> res.getString(R.string.settings_ext_src_from_channel)
        "container" -> res.getString(R.string.settings_ext_src_from_container)
        "item" -> res.getString(R.string.settings_ext_src_from_item)
        "binding" -> res.getString(R.string.settings_ext_src_from_binding)
        else -> source
    }

    fun filterFieldLabel(res: Resources, field: String): String = when (field) {
        "keywords" -> res.getString(R.string.settings_ext_src_keywords)
        "senders" -> res.getString(R.string.settings_ext_src_senders)
        "mentions" -> res.getString(R.string.settings_ext_src_mentions)
        else -> field
    }

    /** Formats a channel-level policy into a concise plain-language summary (aligned with `formatPolicySummary`). */
    fun formatPolicySummary(res: Resources, policy: ExternalPolicy?): String {
        if (policy == null) return res.getString(R.string.settings_ext_src_summary_inherit_default)
        val parts = mutableListOf<String>()
        val mode = policy.mode
        val minutes = policy.digestIntervalMinutes
        if (!mode.isNullOrBlank()) {
            if (mode == "digest" && minutes != null && minutes > 0) {
                parts.add(res.getString(R.string.settings_ext_src_summary_digest_interval, minutes))
            } else {
                parts.add(policyOptionLabel(res, mode))
            }
        } else if (minutes != null && minutes > 0) {
            parts.add(res.getString(R.string.settings_ext_src_summary_digest_interval, minutes))
        }
        policy.actionRole?.takeIf { it.isNotBlank() }?.let { parts.add(policyOptionLabel(res, it)) }
        policy.newItemPolicy?.takeIf { it.isNotBlank() }?.let { parts.add(policyOptionLabel(res, it)) }
        policy.preFilter?.let { filter ->
            parts.add(
                res.getString(
                    if (filter.hasTerms()) R.string.settings_ext_src_summary_custom_filter
                    else R.string.settings_ext_src_no_filter,
                ),
            )
        }
        return if (parts.isNotEmpty()) parts.joinToString(" · ")
        else res.getString(R.string.settings_ext_src_summary_inherit_default)
    }

    /** Maps known external-sources hub write errors into localized messages (aligned with `useExternalWrite.ts`). */
    fun writeErrorText(res: Resources, error: Throwable): String {
        when (hubCodedFailure(error)?.code) {
            ExternalSourcesErrorCodes.BINDING_EXISTS -> return res.getString(R.string.settings_ext_src_duplicate)
            ExternalSourcesErrorCodes.TARGET_NOT_FOUND -> return res.getString(R.string.settings_ext_src_target_gone)
            ExternalSourcesErrorCodes.BINDING_NOT_FOUND -> return res.getString(R.string.settings_ext_src_binding_gone)
            ExternalSourcesErrorCodes.INVALID_POLICY -> return res.getString(R.string.settings_ext_src_invalid_policy)
        }
        val hub = error as? HubFailure
        return hub?.userMessage?.takeIf { it.isNotBlank() }
            ?: hub?.detail?.takeIf { it.isNotBlank() }
            ?: error.message?.takeIf { it.isNotBlank() }
            ?: res.getString(R.string.settings_ext_src_load_failed)
    }
}
