package persona.core.designsystem

import androidx.compose.runtime.staticCompositionLocalOf

/** Triggers an immediate manual Android APK update check on the app-wide update host. */
val LocalAppUpdateTrigger = staticCompositionLocalOf<(() -> Unit)?> { null }
