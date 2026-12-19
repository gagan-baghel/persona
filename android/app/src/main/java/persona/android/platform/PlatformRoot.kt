package persona.android.platform

import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.platform.LocalContext
import kotlinx.coroutines.launch
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.android.MainActivity
import persona.android.data.Hub
import persona.android.ui.AppServices
import persona.android.ui.PersonaRoot
import persona.core.navigation.ResolvedRoute
import persona.core.navigation.Router
import persona.feature.settings.OnboardingScreen
import persona.feature.settings.SettingsServices

@EntryPoint
@InstallIn(SingletonComponent::class)
interface PlatformEntryDependencies {
    fun permission(): LocalNetworkPermission
    fun platformPairing(): PlatformPairing
}

@Composable
fun PlatformRoot(
    hub: Hub?,
    openNavigation: MutableState<((Router) -> ResolvedRoute?)?>,
    services: SettingsServices,
    shell: AppServices,
) {
    val application = LocalContext.current.applicationContext
    val dependencies = remember(application) { EntryPointAccessors.fromApplication(application, PlatformEntryDependencies::class.java) }
    val pairing = dependencies.platformPairing()
    var checklist by rememberSaveable { mutableStateOf(pairing.readinessPending()) }
    val openTest = MainActivity.pendingLockTest.value
    LocalNetworkPermissionDialog(dependencies.permission(), services.connection)
    val session by shell.session.collectAsState()
    val updateState = persona.feature.settings.rememberAppUpdateState(services)
    val updateScope = rememberCoroutineScope()
    val compat by services.connection.compatibility.collectAsState()
    val appTooOld = compat == persona.core.contracts.api.HubCompat.AppTooOld
    LaunchedEffect(updateState, appTooOld, hub, session?.demo) {
        if (hub != null && session?.demo == null && appTooOld) {
            updateState.check(manual = true)
        }
    }
    CompositionLocalProvider(
        persona.core.designsystem.LocalAppUpdateTrigger provides {
            if (hub != null && session?.demo == null) {
                updateScope.launch { updateState.check(manual = true) }
            }
        },
    ) {
        persona.feature.settings.AppUpdateHost(
            controller = updateState,
            updates = services.updates,
            enabled = appUpdateHostEnabled(
                hasHub = hub != null,
                isDemo = session?.demo != null,
                checklist = checklist,
                openTest = openTest,
                compat = compat,
            ),
            appTooOld = appTooOld,
        ) {
            PlatformRootContent(hub, openNavigation, services, shell, pairing, checklist, openTest) { checklist = false }
        }
    }
}

/** Keeps the in-app update card visible even during onboarding when the Hub rejects this APK as too old. */
internal fun appUpdateHostEnabled(
    hasHub: Boolean,
    isDemo: Boolean,
    checklist: Boolean,
    openTest: Boolean,
    compat: persona.core.contracts.api.HubCompat,
): Boolean = hasHub && !isDemo && !openTest && (!checklist || compat == persona.core.contracts.api.HubCompat.AppTooOld)

@Composable
private fun PlatformRootContent(
    hub: Hub?, openNavigation: MutableState<((Router) -> ResolvedRoute?)?>,
    services: SettingsServices, shell: AppServices, pairing: PlatformPairing,
    checklist: Boolean, openTest: Boolean, clearChecklist: () -> Unit,
) {
    // Automated launches capture pages directly; a pairing they made must not leave the checklist in front.
    if (hub != null && (checklist && !shell.automation || openTest)) {
        OnboardingScreen(services) {
            pairing.completeReadiness()
            clearChecklist()
            MainActivity.pendingLockTest.value = false
        }
    } else PersonaRoot(hub, openNavigation, services, shell, onPaired = {
        // The pairing flow ends with the same checklist; showing it again on arrival would ask twice.
        pairing.completeReadiness()
        clearChecklist()
    })
}
