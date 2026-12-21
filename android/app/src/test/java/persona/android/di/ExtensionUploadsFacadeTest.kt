package persona.android.di

import java.io.File
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Ensures the production multi-hub [MachineManagementModule.extensions] delegator explicitly forwards
 * extension page upload methods and `uiAction(..., uploads)` to the selected hub connection instead of
 * inheriting interface defaults.
 */
class ExtensionUploadsFacadeTest {
    @Test fun productionFacadeForwardsUploadMethodsToCurrentConnection() {
        val module = generateSequence(File(".").canonicalFile) { it.parentFile }
            .map { File(it, "android/app/src/main/java/persona/android/di/MachineManagementModule.kt") }
            .first { it.isFile }.readText()
        val facade = module.substringAfter(
            "fun extensions(runtime: ConnectionRuntime, application: Application): ExtensionManagement = object : ExtensionManagement {",
        ).substringBefore("fun extensionNotificationEnvironment(")
        assertTrue(
            "The production facade must override uiAction with uploads",
            facade.contains("uploads: List<String>?") &&
                facade.contains("api().uiAction(extension, ui, action, context, state, values, uploads)"),
        )
        assertTrue(
            "The production facade must override uploadUiFiles and forward to the selected connection",
            facade.contains("override suspend fun uploadUiFiles(") &&
                facade.contains("api().uploadUiFiles(extension, ui, files, onProgress)"),
        )
    }
}
