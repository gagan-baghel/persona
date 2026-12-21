package persona.android.di

import persona.android.AppText
import persona.android.R
import android.app.Application
import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import persona.android.PersonaApp
import persona.android.platform.parsedPairingLink
import persona.core.contracts.HubScope
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.data.HubCredentials
import persona.core.data.HubDataStore
import persona.core.domain.Pairing
import persona.core.hub.*
import persona.feature.settings.SettingsServices
import java.io.OutputStream
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.*

@Module
@InstallIn(SingletonComponent::class)
object PairingModule {
    @Provides @Singleton fun pairing(service: persona.android.platform.PlatformPairing): PairingService = service
    @Provides @Singleton fun diagnostics(service: persona.android.platform.LockScreenTests): SettingsDiagnostics = service
    @Provides @Singleton fun updates(service: WiredPairingService): AppUpdates = service
    /** The last pairing attempt, in memory, for "Connection diagnostics" before (or without) a working connection. */
    @Provides @Singleton fun attempts(): PairingAttempts = PairingAttempts()

    @Provides @Singleton fun settings(
        pairing: PairingService, connection: HubConnection, sessions: SessionsRepository,
        updates: AppUpdates, diagnostics: SettingsDiagnostics, devices: WiredDeviceSettings, runtime: ConnectionRuntime,
        machines: MachineManagement, models: ModelConfiguration, execution: ExecutionConfig, extensions: ExtensionManagement, providers: ProviderSetup,
        connectors: ConnectorsManagement, channels: ChannelManagement, platform: persona.android.platform.PlatformPairing,
        hubUpdates: HubUpdates, sharingSite: SharingSiteApi, managers: HubManagers, sent: HubSent, translation: TranslationSettings, triage: AgentTriage, knowledgeSelection: KnowledgeSelection, capsule: persona.android.capsule.CapsuleRuntime,
        digitalAssistantModel: persona.android.assist.AssistModelRuntime,
        attempts: PairingAttempts, application: Application, readiness: AssistantReadinessSource, feishuBot: FeishuBotSettings,
        standing: StandingAuthorizationsSource, extensionTrust: ExtensionTrustSource, stacks: GroupStacks,
        preferences: persona.core.contracts.api.HubPreferences,
    ) = SettingsServices(pairing, connection, sessions, updates, diagnostics, binding = devices.binding,
        // Explicit: the runtime cannot be a ConnectionEndpoints itself (its HubConnection.state has another type).
        disconnect = { pairing.unpair() }, endpoints = runtime.endpoints, machines = machines, models = models, execution = execution, extensions = extensions, providers = providers,
        channels = channels, feishuBot = feishuBot, hubUpdates = hubUpdates, sharingSite = sharingSite, managers = managers, sent = sent,
        hubs = runtime.hubGroups, tunnels = runtime.hubTunnels, addHub = platform.adding, connectors = connectors,
        translation = translation, triage = triage, knowledgeSelection = knowledgeSelection, capsule = capsule,
        digitalAssistantModel = digitalAssistantModel, pairingAttempts = attempts, readiness = readiness,
        standing = standing, extensionTrust = extensionTrust, developing = (application as PersonaApp).developingPersona,
        appUpdateStore = persona.feature.settings.AppUpdateStore(application, updates, devices.binding),
        desktops = (application as PersonaApp).desktops, clearCacheFiles = { files -> persona.core.data.CacheClearing.delete(files) },
        assistantManagement = SelectedGroupAssistantSettings(stacks),
        capabilitiesCatalog = SelectedGroupCapabilitiesCatalog(stacks),
        integrationsProjection = SelectedGroupIntegrationsProjection(stacks),
        assistantModules = SelectedGroupAssistantModules(stacks),
        readSettings = preferences)
}

/** Selected-group fallback [AssistantManagement] for standalone Settings entries outside [persona.android.ui.PersonaShell]. */
private class SelectedGroupAssistantSettings(
    private val stacks: GroupStacks,
    private val pinnedManager: String? = null,
) : AssistantManagement {
    private fun api(): AssistantManagement {
        val base = stacks.selected.value?.bindings?.assistantManagement
            ?: throw HubFailure(HubError.NoNetwork)
        return if (pinnedManager == null) base else base.forManager(pinnedManager)
    }
    override fun forManager(manager: String?): AssistantManagement =
        SelectedGroupAssistantSettings(stacks, manager.orEmpty())
    override suspend fun warm() = api().warm()
    override suspend fun config() = api().config()
    override suspend fun updateConfig(update: AssistantConfigUpdate) = api().updateConfig(update)
    override suspend fun modelRoles() = api().modelRoles()
    override suspend fun saveModelRole(id: String, input: ModelRoleSaveInput) = api().saveModelRole(id, input)
    override suspend fun deleteModelRole(id: String, revision: Long) = api().deleteModelRole(id, revision)
    override suspend fun taskLauncherList(machineId: String, refresh: Boolean) = api().taskLauncherList(machineId, refresh)
    override suspend fun launcherModels(machineId: String, launcher: String) = api().launcherModels(machineId, launcher)
    override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean) = api().launcherModels(machineId, launcher, refresh)
    override suspend fun endConversation(session: SessionKey) = api().endConversation(session)
    override suspend fun deliverQuietRelays(session: SessionKey) = api().deliverQuietRelays(session)
    override suspend fun makeDirection(session: SessionKey) = api().makeDirection(session)
    override suspend fun endDirection(session: SessionKey) = api().endDirection(session)
    override suspend fun pinConversation(session: SessionKey) = api().pinConversation(session)
    override suspend fun unpinConversation(session: SessionKey) = api().unpinConversation(session)
    override suspend fun endDirectionAndPin(session: SessionKey) = api().endDirectionAndPin(session)
    override suspend fun fileSessionToDirection(session: SessionKey, direction: String?) = api().fileSessionToDirection(session, direction)
    override suspend fun conversationProject(session: SessionKey) = api().conversationProject(session)
    override suspend fun setConversationProject(session: SessionKey, project: String) = api().setConversationProject(session, project)
    override suspend fun saveConversationGroups(
        groups: List<ConversationGroup>,
        expected: List<ConversationGroup>,
    ) = api().saveConversationGroups(groups, expected)
    override suspend fun setConversationGroup(
        session: SessionKey,
        group: String,
        color: String?,
        expected: List<ConversationGroup>?,
    ) = api().setConversationGroup(session, group, color, expected)
    override suspend fun renameConversationGroup(
        from: String,
        to: String,
        expected: List<ConversationGroup>?,
    ) = api().renameConversationGroup(from, to, expected)
    override suspend fun tasks() = api().tasks()
    override suspend fun saveTask(task: ScheduledTask) = api().saveTask(task)
    override suspend fun deleteTask(id: String) = api().deleteTask(id)
    override suspend fun runTask(id: String) = api().runTask(id)
    override suspend fun freshTask(id: String) = api().freshTask(id)
    override suspend fun skipNextTask(id: String, at: String) = api().skipNextTask(id, at)
    override suspend fun clearSkipNextTask(id: String, at: String, token: String) = api().clearSkipNextTask(id, at, token)
    override suspend fun runs() = api().runs()
    override suspend fun notes() = api().notes()
    override suspend fun setNotes(text: String) = api().setNotes(text)
    override suspend fun memory() = api().memory()
    override suspend fun memoryDreams() = api().memoryDreams()
    override suspend fun undoMemoryDream(id: String) = api().undoMemoryDream(id)
    override suspend fun saveMemory(name: String, content: String) = api().saveMemory(name, content)
    override suspend fun deleteMemory(name: String) = api().deleteMemory(name)
    override suspend fun watches() = api().watches()
    override suspend fun pauseWatch(id: String) = api().pauseWatch(id)
    override suspend fun resumeWatch(id: String) = api().resumeWatch(id)
    override suspend fun deleteWatch(id: String) = api().deleteWatch(id)
    override suspend fun standingAuthorizations() = api().standingAuthorizations()
    override suspend fun revokeStandingAuthorization(id: String) = api().revokeStandingAuthorization(id)
    override suspend fun outboundMessages() = api().outboundMessages()
    override suspend fun setAgentCommunication(enabled: Boolean) = api().setAgentCommunication(enabled)
    override suspend fun outboundApprovalStatus(approvalId: String) = api().outboundApprovalStatus(approvalId)
    override suspend fun skills() = api().skills()
    override suspend fun capabilityUsage(window: CapabilityWindow, scene: CapabilityScene) =
        api().capabilityUsage(window, scene)
    override suspend fun capabilityPinning() = api().capabilityPinning()
    override suspend fun updateCapabilityPinning(update: CapabilityPinUpdate) =
        api().updateCapabilityPinning(update)
    override suspend fun toolVisibility() = api().toolVisibility()
    override suspend fun updateToolVisibility(policies: ToolVisibilityPolicies) =
        api().updateToolVisibility(policies)
    override suspend fun toolSurface() = api().toolSurface()
    override suspend fun updateToolSurface(mode: ToolSurfaceMode, expectedMode: ToolSurfaceMode) =
        api().updateToolSurface(mode, expectedMode)
    override suspend fun managedMcpServers() = api().managedMcpServers()
    override suspend fun updateManagedMcpServer(update: McpServerUpdate) =
        api().updateManagedMcpServer(update)
}

/** Selected-group fallback [CapabilitiesCatalogApi] for standalone Settings entries outside [persona.android.ui.PersonaShell]. */
private class SelectedGroupCapabilitiesCatalog(private val stacks: GroupStacks) : CapabilitiesCatalogApi {
    private fun api(): CapabilitiesCatalogApi =
        stacks.selected.value?.capabilitiesCatalogApi ?: throw HubFailure(HubError.NoNetwork)

    override suspend fun catalog(manager: persona.core.contracts.generated.TaskManagerID, lang: String) =
        api().catalog(manager, lang)

    override suspend fun detail(manager: persona.core.contracts.generated.TaskManagerID, kind: String, id: String, lang: String) =
        api().detail(manager, kind, id, lang)
}

/** Selected-group fallback [IntegrationsProjectionApi] for standalone Settings entries outside [persona.android.ui.PersonaShell]. */
private class SelectedGroupIntegrationsProjection(private val stacks: GroupStacks) : IntegrationsProjectionApi {
    private fun api(): IntegrationsProjectionApi =
        stacks.selected.value?.integrationsProjectionApi ?: throw HubFailure(HubError.NoNetwork)

    override suspend fun catalog(manager: persona.core.contracts.generated.TaskManagerID) =
        api().catalog(manager)

    override suspend fun detail(
        manager: persona.core.contracts.generated.TaskManagerID,
        kind: persona.core.contracts.generated.IntegrationKind,
        id: String,
    ) = api().detail(manager, kind, id)
}

/** Selected-group fallback [AssistantModulesApi] for standalone Settings entries outside [persona.android.ui.PersonaShell]. */
private class SelectedGroupAssistantModules(private val stacks: GroupStacks) : AssistantModulesApi {
    private fun api(): AssistantModulesApi =
        stacks.selected.value?.assistantModulesApi ?: throw HubFailure(HubError.NoNetwork)

    override suspend fun modules(manager: persona.core.contracts.generated.TaskManagerID) = api().modules(manager)

    override suspend fun setModuleEnabled(manager: persona.core.contracts.generated.TaskManagerID, moduleId: String, enabled: Boolean) =
        api().setModuleEnabled(manager, moduleId, enabled)
}

/** Pairs with pinned probing and hands verified credentials to the connection runtime, which stores and connects. */
@Singleton
class WiredPairingService @Inject constructor(application: Application, private val runtime: ConnectionRuntime) :
    PairingService, SettingsDiagnostics, AppUpdates {
    private val app = application as PersonaApp
    private val lock = Mutex()
    override val isPaired = runtime.pairedState

    /** The runtime restores (and migrates the old plaintext pairing) at start; this only picks up the result. */
    override suspend fun restore() = lock.withLock {
        runtime.settled()
    }

    override suspend fun pair(request: PairingRequest) = pair(request) {}

    // The runtime replaces the pairing and carries over the same hub's saved routes.
    override suspend fun pair(request: PairingRequest, progress: (PairingProgress) -> Unit) =
        pair(request, progress) { credentials, access, hubName, mesh -> runtime.pair(credentials, access, hubName, mesh) }

    /** Pairs one more hub next to the existing ones (settings › hub › "Add hub"); the same checks as [pair]. */
    suspend fun addHub(request: PairingRequest, progress: (PairingProgress) -> Unit) =
        pair(request, progress) { credentials, access, hubName, mesh -> runtime.addHub(credentials, access, hubName, mesh) }

    private suspend fun pair(
        request: PairingRequest,
        progress: (PairingProgress) -> Unit,
        save: suspend (HubCredentials, HubAccess?, String?, List<persona.core.contracts.MeshHub>?) -> Unit,
    ) = lock.withLock {
        var networking: HubPairingClient? = null
        try {
            progress(PairingProgress(PairingStage.Parse))
            // The Access token is typed on the pairing screen, never part of a link: kept whichever way the link parses.
            val parsed = request.parsedPairingLink()?.copy(access = request.access)
                ?: request.copy(url = request.url.trim(), token = request.token.trim())
            val addresses = HubPairingClient.addresses(parsed)
            val viaCandidates = HubPairingClient.viaCandidates(parsed)
            // A link's `url` behind a proxy with a public CA's certificate (#2622): that origin alone is checked like any site.
            val proxied = setOfNotNull(HubPairingClient.systemTrustedOrigin(parsed))
            networking = HubPairingClient(
                parsed.hub,
                parsed.fp,
                addresses,
                app.clientVersion(),
                parsed.access,
                systemOrigins = proxied,
                appBuild = app.clientBuild(),
                viaCandidates = viaCandidates,
            )
            var replacedPrevious = false
            val result = networking.pair(
                parsed.token,
                app.deviceName,
                deviceId = parsed.deviceId,
                replaces = { hubId -> runtime.previousDeviceId(hubId)?.takeIf(String::isNotBlank)?.also { replacedPrevious = true } },
                progress = progress,
            )
            val saved = HubCredentials(result.address, result.hubId, result.fingerprint,
                result.candidates, result.token, result.deviceId, systemOrigins = result.systemOrigins.toList())
            withContext(NonCancellable) {
                save(saved, parsed.access, result.hubName, result.mesh)
                if (replacedPrevious && result.deviceId != null) {
                    runtime.forgetUnrevokedDeviceId(result.hubId)
                }
                progress(PairingProgress(PairingStage.Complete))
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { throw error.pairingException() }
        finally { networking?.close() }
    }

    override suspend fun unpair() = lock.withLock {
        // The navigation change cancels its screen's coroutine. Cleanup must still finish.
        withContext(NonCancellable) {
            runtime.unpair()
        }
    }

    override suspend fun read(): ConnectionDiagnostics = lock.withLock {
        runtime.readDiagnostics()
    }

    override suspend fun reprobe(): ConnectionDiagnostics = lock.withLock {
        runtime.reconnect()
        runtime.readDiagnostics()
    }

    override suspend fun scheduleLockScreenTest(delaySeconds: Int) {
        throw UnsupportedOperationException(AppText.get(R.string.app_error_lock_test_unsupported))
    }

    override suspend fun check(): AppUpdate? = lock.withLock {
        val saved = runtime.activeCredentials() ?: return@withLock null
        activeClient().checkUpdate(saved.deviceToken)
    }

    override suspend fun lookup(): AppUpdateLookup = lock.withLock {
        val saved = requireNotNull(runtime.activeCredentials()) { "Updates require a paired hub" }
        activeClient().lookupUpdate(saved.deviceToken)
    }

    override suspend fun download(update: AppUpdate, destination: OutputStream) = lock.withLock {
        activeClient().download(requireNotNull(runtime.activeCredentials()).deviceToken, update, destination)
    }

    private fun activeClient() = HubPairingClient(runtime.connectionFor(checkNotNull(runtime.scopedData.value)))

    private fun Exception.pairingException(): PairingException {
        if (this is PairingException) return this
        val failure = HubFailure.from(this)
        val reason = if (this is IllegalArgumentException) PairingFailure.InvalidCode
        else if (this is SecurityException) PairingFailure.LocalPermission
        else when (failure.kind) {
            HubError.AddressNotFound -> PairingFailure.Dns
            HubError.ConnectionRefused -> PairingFailure.Refused
            HubError.Unreachable, HubError.NoNetwork -> PairingFailure.Unreachable
            HubError.Timeout -> PairingFailure.Timeout
            HubError.CertificateMismatch -> if (failure.code == persona.core.hub.PROXY_CERTIFICATE) PairingFailure.ProxyCertificate else PairingFailure.Certificate
            HubError.HubMismatch -> PairingFailure.Certificate
            HubError.PairingExpired -> PairingFailure.Expired
            HubError.Incompatible -> PairingFailure.Incompatible
            HubError.TlsRequired -> PairingFailure.TlsRequired
            HubError.LocalNetworkPermission -> PairingFailure.LocalPermission
            HubError.AccessRequired -> PairingFailure.AccessRequired
            HubError.AccessRejected -> PairingFailure.AccessRejected
            else -> PairingFailure.Unknown
        }
        // The proxied address whose certificate was refused is named (#2622).
        val address = failure.detail.takeIf { reason == PairingFailure.ProxyCertificate }
        return PairingException(reason, address).also { it.initCause(this) }
    }
}

private fun Application.clientVersion() = packageManager.getPackageInfo(packageName, 0).versionName ?: "unknown"
private fun Application.clientBuild() = packageManager.getPackageInfo(packageName, 0).longVersionCode
