package persona.spacepro.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.spacepro.R
import persona.spacepro.hooks.AppFunctionDispatcher
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.hooks.appFunctionsAvailable

/**
 * One line saying whether the system can call Persona's App Functions. The check reads system services, so it runs
 * once per screen on a background dispatcher; nothing is shown until it answers.
 */
@Composable
internal fun AppFunctionsStatusLine() {
    val context = LocalContext.current.applicationContext
    val available by produceState<Boolean?>(initialValue = null, context) {
        value = withContext(Dispatchers.Default) { appFunctionsAvailable(context) }
    }
    val known = available ?: return
    Text(
        text = stringResource(
            if (known) {
                R.string.spacepro_settings_hooks_appfunctions_available
            } else {
                R.string.spacepro_settings_hooks_appfunctions_unavailable
            },
        ),
        style = spatialMetaStyle(),
        color = PicoTheme.colorScheme.labelSecondary,
    )
}

/** The App Function identifier of [spec], for testers to paste into `adb shell cmd app_function`. */
internal fun appFunctionIdentifier(spec: PicoOsHooks.AppFunctionSpec): String =
    "${AppFunctionDispatcher.ENTRY_POINT_CLASS}#${spec.methodName}"
